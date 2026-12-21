<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { message } from 'ant-design-vue'
import { SendOutlined, StopOutlined } from '@ant-design/icons-vue'
import { marked } from 'marked'
import { api, fmtAmt, fmtTime, noTxnHint, ssePost } from '../api'

const props = defineProps({ caseId: String, txnCount: Number })
const emit = defineEmits(['search-txn'])

const messages = ref([]) // {role, content, streaming}
const input = ref('')
const sending = ref(false)
const listEl = ref(null)
let aborter = null

const suggestions = [
  '该账户有哪些可疑交易特征?',
  '快进快出的具体配对是哪些?',
  '最大的几笔支出分别给了谁?',
  '对手方里哪些最可疑,如何扩线?',
  '夜间交易集中在什么时间、什么对象?',
]

/* ============ 实体高亮:基于库中真实对手户名 + 格式识别 ============ */
const entityNames = ref([]) // 案件高频对手户名(后端)
const nameRe = computed(() => {
  if (!entityNames.value.length) return null
  // 长名优先,避免"吕建"吃掉"吕建鹏";正则特殊字符转义
  const esc = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  const names = [...entityNames.value].sort((a, b) => b.length - a.length).slice(0, 300)
  return new RegExp('(' + names.map(esc).join('|') + ')', 'g')
})
const RE_TIME = /\d{4}-\d{2}-\d{2}( \d{2}:\d{2}(:\d{2})?)?/g
const RE_CARD = /\d{12,25}/g
const RE_MONEY = /\d{1,3}(,\d{3})+(\.\d{1,2})?(?=元|[^0-9]|$)|\d+(\.\d{1,2})?元/g

// 将 AI 回答中的 卡号/人名/金额/时间 包成可点击高亮 span
function highlight(md) {
  if (!md) return ''
  const names = nameRe.value
  // 单遍组合:时间 | 卡号 | 人名 | 金额
  const parts = [RE_TIME.source, RE_CARD.source]
  if (names) parts.push(names.source)
  parts.push(RE_MONEY.source)
  const re = new RegExp(parts.join('|'), 'g')
  return md.replace(re, (m) => {
    let type = null
    if (/^\d{4}-\d{2}-\d{2}/.test(m)) type = 'time'
    else if (/^\d{12,25}$/.test(m)) type = 'card'
    else if (/^[\u4e00-\u9fa5·]{2,6}$/.test(m)) type = 'name'
    else type = 'amt'
    return `<span class="hl hl-${type}" data-t="${type}" data-v="${m}">${m}</span>`
  })
}

function render(content, streaming) {
  // 流式期间纯 markdown 渲染;完成后对源文本做实体高亮再渲染(span 作为行内 HTML 透传)
  if (streaming || !content) return marked.parse(content || '', { async: false, breaks: true })
  return marked.parse(highlight(content), { async: false, breaks: true })
}

// 点击高亮实体 → 联动流水明细
function onAnswerClick(ev) {
  const el = ev.target.closest?.('.hl')
  if (!el) return
  const t = el.dataset.t, v = el.dataset.v || ''
  if (t === 'name') {
    emitSearch({ q: v, label: `对手含「${v}」` })
  } else if (t === 'card') {
    emitSearch({ account: v, label: `卡号 ${v.slice(0, 6)}…${v.slice(-4)}` })
  } else if (t === 'amt') {
    locateAmount(parseFloat(v.replace(/[,，]/g, '').replace('元', '')))
  } else if (t === 'time') {
    emitSearch({ q: v.slice(0, 10), label: `日期 ${v.slice(0, 10)}` })
  }
}

async function loadHistory() {
  try {
    messages.value = ((await api.listChats(props.caseId)) || []).map((m) => ({ role: m.role, content: m.content }))
    scrollBottom()
  } catch { /* 忽略 */ }
}

async function send(q) {
  const question = (q || input.value).trim()
  if (!question || sending.value) return
  if (props.txnCount === 0) return message.warning(noTxnHint())
  input.value = ''
  sending.value = true
  messages.value.push({ role: 'user', content: question })
  const ai = { role: 'assistant', content: '', streaming: true }
  messages.value.push(ai)
  scrollBottom()
  aborter = new AbortController()
  try {
    await ssePost(`/api/cases/${props.caseId}/chat`, { question }, (ev) => {
      if (ev.type === 'delta') {
        ai.tool = ''
        ai.content += ev.content
        scrollBottom()
      }
      if (ev.type === 'tool') {
        ai.tool = { query_transactions: '正在查询流水数据库…', account_stats: '正在统计该账号…', counterparty_stats: '正在统计该对手…', case_overview: '正在调取案件总览…' }[ev.name] || '正在查询数据…'
        scrollBottom()
      }
      if (ev.type === 'error') {
        ai.content += `\n\n> ⚠ ${ev.message}`
      }
    }, aborter.signal)
  } catch (e) {
    if (e.name === 'AbortError') {
      ai.content += '\n\n> ⏹ 已停止生成(本条未入历史)'
    } else {
      ai.content += `\n\n> ⚠ ${e.message}`
    }
  } finally {
    ai.streaming = false
    sending.value = false
    aborter = null
    scrollBottom()
  }
}

function stop() {
  aborter?.abort()
}

function scrollBottom() {
  nextTick(() => {
    if (listEl.value) listEl.value.scrollTop = listEl.value.scrollHeight
  })
}

function emitSearch(f) {
  emit('search-txn', f)
}

/* 金额定位:±0.5% 容差,唯一命中→上下文弹窗,多条→流水抽屉金额筛选 */
const ctx = reactive({ open: false, loading: false, rows: [], targetId: 0, amount: 0 })

async function locateAmount(v) {
  if (!isFinite(v) || v <= 0) return
  const tol = Math.max(1, v * 0.005)
  try {
    const d = await api.listTxns(props.caseId, { min_amount: v - tol, max_amount: v + tol, page: 1, page_size: 20 })
    if (d.total === 1) {
      openContext(d.list[0].id, v)
    } else if (d.total === 0) {
      message.info('流水单笔中没有该金额(可能是合计数),请改点人名或具体单笔金额')
    } else {
      emitSearch({ min: v - tol, max: v + tol, label: `金额≈${fmtAmt(v)}` })
    }
  } catch (e) {
    message.error(e.message)
  }
}

async function openContext(tid, v) {
  ctx.open = true
  ctx.loading = true
  ctx.targetId = tid
  ctx.amount = v
  try {
    const d = await api.txnContext(props.caseId, tid)
    ctx.rows = [...(d.before || []).reverse(), d.txn, ...(d.after || [])]
  } catch (e) {
    message.error(e.message)
    ctx.open = false
  } finally {
    ctx.loading = false
  }
}

const ctxColumns = [
  { title: '交易时间', dataIndex: 'trade_time', width: 160, customRender: ({ text }) => fmtTime(text) },
  { title: '方向', dataIndex: 'direction', width: 60, customRender: ({ text }) => (text === 'in' ? '收' : '支') },
  { title: '金额', dataIndex: 'amount', width: 120, align: 'right', customRender: ({ text }) => fmtAmt(text) },
  { title: '余额', dataIndex: 'balance', width: 110, align: 'right', customRender: ({ text }) => (text ? fmtAmt(text) : '—') },
  { title: '对方户名', dataIndex: 'counter_name', width: 100, customRender: ({ text }) => text || '(现金/无对手)' },
  { title: '摘要', dataIndex: 'summary', customRender: ({ text }) => text || '—' },
]

function ctxRowClass(record) {
  return record.id === ctx.targetId ? 'ctx-target-row' : ''
}

onMounted(async () => {
  loadHistory()
  api.entityNames(props.caseId).then((d) => { entityNames.value = d.names || [] }).catch(() => {})
})
onBeforeUnmount(() => {})
</script>

<template>
  <div style="display: flex; flex-direction: column; height: 100%; min-height: 0">
    <div ref="listEl" style="flex: 1; min-height: 0; overflow-y: auto; padding: 10px 12px" @click="onAnswerClick">
      <div style="text-align: center; margin-bottom: 6px">
        <span style="font-size: 12px; color: #b0bccb">
          💡 回答中的 <span class="hl hl-card">卡号</span> <span class="hl hl-name">人名</span>
          <span class="hl hl-amt">金额</span> <span class="hl hl-time">时间</span> 基于原始数据高亮,点击可联动流水明细
        </span>
      </div>
      <a-empty v-if="!messages.length" description="基于本案流水数据问答,数字均来自程序统计" style="padding-top: 80px">
        <template #image></template>
        <div style="display: flex; flex-direction: column; gap: 8px; max-width: 420px; margin: 0 auto">
          <a-button v-for="s in suggestions" :key="s" @click="send(s)" size="small">{{ s }}</a-button>
        </div>
      </a-empty>

      <div v-for="(m, i) in messages" :key="i" style="margin-bottom: 14px">
        <div v-if="m.role === 'user'" class="chat-question" style="margin-left: 15%">
          <b style="color: #1668dc">办案人员</b>
          <div style="margin-top: 4px">{{ m.content }}</div>
        </div>
        <template v-else>
          <div v-if="m.streaming && m.tool" class="chat-tool-hint">🔎 {{ m.tool }}</div>
          <div class="chat-answer md-report" :class="{ 'streaming-cursor': m.streaming }"
            style="margin-right: 8%" v-html="render(m.content, m.streaming)"></div>
        </template>
      </div>
    </div>

    <!-- 交易上下文弹窗 -->
    <a-modal v-model:open="ctx.open" :title="`交易上下文 · ¥${fmtAmt(ctx.amount)}(前后各5笔)`" width="860px" footer=null>
      <a-spin :spinning="ctx.loading">
        <a-table :columns="ctxColumns" :data-source="ctx.rows" row-key="id" size="small"
          :pagination="false" :row-class-name="ctxRowClass">
          <template #bodyCell="{ column, record }">
            <template v-if="column.dataIndex === 'direction'">
              <a-tag :color="record.direction === 'in' ? 'gold' : 'green'" style="margin: 0">
                {{ record.direction === 'in' ? '收入' : '支出' }}
              </a-tag>
            </template>
          </template>
        </a-table>
        <div style="color: #b0bdc9; font-size: 12px; margin-top: 8px">高亮行为目标交易;上下文按交易时间排列</div>
      </a-spin>
    </a-modal>

    <div style="display: flex; gap: 10px; padding: 10px 12px; border-top: 1px solid #e5e9f0; flex: none">
      <a-input v-model:value="input" placeholder="输入问题,如:3月份最大的一笔支出是谁转的?"
        :disabled="sending" @pressEnter="send()" />
      <a-button v-if="sending" danger size="large" style="flex: none" @click="stop">
        <stop-outlined /> 停止
      </a-button>
      <a-button v-else type="primary" @click="send()" style="flex: none">
        <send-outlined /> 发送
      </a-button>
    </div>
  </div>
</template>

<style scoped>
:deep(.ctx-target-row) td { background: #fff7e6 !important; font-weight: 600; }

/* agent 工具调用状态提示 */
.chat-tool-hint {
  color: #888;
  font-size: 12px;
  margin: 0 0 4px;
}

/* 实体高亮 tag(v-html 内容,需全局样式) */
:deep(.hl) {
  display: inline;
  padding: 0 5px;
  margin: 0 1px;
  border-radius: 3px;
  border: 1px solid;
  font-weight: 600;
  cursor: pointer;
  line-height: 18px;
}
:deep(.hl:hover) { opacity: 0.72; }
:deep(.hl-card) {
  color: #1668dc; background: #e8f1fd; border-color: #a8c8f0;
  font-family: Consolas, monospace; font-size: 0.92em;
}
:deep(.hl-name) { color: #b26a00; background: #fdf3e0; border-color: #f0d19c; }
:deep(.hl-amt) { color: #1e7e32; background: #e9f7ec; border-color: #b7e2c2; font-variant-numeric: tabular-nums; }
:deep(.hl-time) { color: #0e7490; background: #e0f5f7; border-color: #a5dfe4; font-variant-numeric: tabular-nums; }
</style>
