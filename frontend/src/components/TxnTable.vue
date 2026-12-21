<script setup>
import { onMounted, reactive, ref, watch } from 'vue'
import { api, fmtAmt, fmtTime } from '../api'

const props = defineProps({
  caseId: String,
  fileIds: { type: Array, default: () => [] }, // 勾选的来源文件(多选)
  accountIds: { type: Array, default: () => [] }, // 勾选的本方卡号(卡维度过滤,优先于文件)
  preset: { type: Object, default: null }, // 外部筛选 {q,min,max,label}(聊天右键联动)
})
const state = reactive({ list: [], total: 0, loading: false })
const query = reactive({ q: '', direction: '', account: '', page: 1, pageSize: 50 })
const amtRange = reactive({ min: 0, max: 0 })
const scrollY = ref(600)

// 挂载/切换时应用外部筛选(组件以 :key 重建触发)
watch(() => props.preset, (p) => applyPreset(p), { immediate: true })
function applyPreset(p) {
  if (!p) return
  query.q = p.q || ''
  query.account = p.account || ''
  amtRange.min = p.min || 0
  amtRange.max = p.max || 0
  query.page = 1
  load()
}

async function load() {
  state.loading = true
  try {
    const d = await api.listTxns(props.caseId, {
      q: query.q, direction: query.direction,
      file_ids: (props.accountIds && props.accountIds.length) ? '' : (props.fileIds || []).join(','),
      accounts: (props.accountIds || []).join(','),
      account: query.account || '',
      min_amount: amtRange.min || '',
      max_amount: amtRange.max || '',
      page: query.page, page_size: query.pageSize,
    })
    state.list = d.list || []
    state.total = d.total
  } finally {
    state.loading = false
  }
}

function search() {
  query.page = 1
  load()
}

function clearAmt() {
  amtRange.min = 0
  amtRange.max = 0
  search()
}

function clearAccount() {
  query.account = ''
  search()
}

// 大额分档:5万以上标"大额",1万以上加粗
function amountClass(v) {
  const a = Math.abs(v)
  return { big: a >= 50000, mid: a >= 10000 && a < 50000 }
}

const columns = [
  { title: '#', key: 'idx', width: 56, align: 'center' },
  { title: '交易时间', dataIndex: 'trade_time', width: 128 },
  { title: '交易卡号', dataIndex: 'own_account', width: 158 },
  { title: '方向', dataIndex: 'direction', width: 72, align: 'center' },
  { title: '金额(元)', dataIndex: 'amount', width: 138, align: 'right' },
  { title: '余额(元)', dataIndex: 'balance', width: 122, align: 'right' },
  { title: '对方户名', dataIndex: 'counter_name', width: 112 },
  { title: '对方账号', dataIndex: 'counter_account', width: 158 },
  { title: '对方银行', dataIndex: 'counter_bank', width: 98, ellipsis: true },
  { title: '渠道', dataIndex: 'channel', width: 84, ellipsis: true },
  { title: '摘要', dataIndex: 'summary' }, // 末列不设宽,自动占满剩余空间
]

onMounted(() => {
  load()
  // 实测撑满:以宿主容器(.txn-main,由 flex 撑满抽屉)的底边界为锚,
  // 滚动区高度 = 容器底 - 表格顶 - 分页高 - 余量,杜绝底部溢出
  // (抽屉有打开动画,延迟一拍再测)
  const rootEl = root.value
  const measure = () => {
    const body = rootEl?.querySelector('.ant-table-body')
    const host = rootEl?.parentElement
    if (!body || !host) return
    const top = body.getBoundingClientRect().top
    const hostBottom = host.getBoundingClientRect().bottom
    const pager = rootEl.querySelector('.ant-table-pagination')
    const pagerH = pager ? pager.getBoundingClientRect().height + 8 : 56
    scrollY.value = Math.max(240, Math.round(hostBottom - top - pagerH - 6))
  }
  setTimeout(measure, 380)
  window.addEventListener('resize', measure)
})
const root = ref(null)
</script>

<template>
  <div ref="root" class="txn-light">
    <div class="txn-toolbar">
      <a-input-search v-model:value="query.q" placeholder="搜索交易卡号/对方户名/账号/摘要" style="width: 300px" allow-clear @search="search" />
      <a-select v-model:value="query.direction" style="width: 116px" allowClear placeholder="全部方向"
        :options="[{ value: 'in', label: '收入' }, { value: 'out', label: '支出' }]" @change="search" />
      <a-tag v-if="query.account" color="geekblue" closable style="margin: 0" @close="clearAccount">卡号 {{ query.account }}</a-tag>
      <a-tag v-if="amtRange.min || amtRange.max" color="orange" closable style="margin: 0"
        @close="clearAmt">金额 {{ fmtAmt(amtRange.min) }} ~ {{ fmtAmt(amtRange.max) }}</a-tag>
      <span style="flex: 1"></span>
      <span class="txn-total">共 <b>{{ state.total.toLocaleString() }}</b> 笔</span>
    </div>

    <a-table :columns="columns" :data-source="state.list" :loading="state.loading" row-key="id"
      size="middle" table-layout="fixed" :pagination="{
        current: query.page,
        pageSize: query.pageSize,
        total: state.total,
        showSizeChanger: false,
        showQuickJumper: state.total > 500,
        onChange: (p) => { query.page = p; load() },
      }" :scroll="{ y: scrollY }">
      <template #bodyCell="{ column, text, index, record }">
        <template v-if="column.key === 'idx'">
          <span class="cell-idx">{{ (query.page - 1) * query.pageSize + index + 1 }}</span>
        </template>

        <template v-else-if="column.dataIndex === 'trade_time'">
          <div class="cell-time">
            <div class="t-date">{{ fmtTime(text).slice(0, 10) }}</div>
            <div class="t-hms">{{ fmtTime(text).slice(11, 19) }}</div>
          </div>
        </template>

        <template v-else-if="column.dataIndex === 'own_account'">
          <span class="cell-mono">{{ text || '—' }}</span>
        </template>

        <template v-else-if="column.dataIndex === 'direction'">
          <span :class="['dir-badge', record.direction === 'in' ? 'dir-in' : 'dir-out']">
            {{ record.direction === 'in' ? '收入' : '支出' }}
          </span>
        </template>

        <template v-else-if="column.dataIndex === 'amount'">
          <span :class="['amt', record.direction === 'in' ? 'amt-in' : 'amt-out', amountClass(record.amount)]">
            {{ (record.direction === 'in' ? '+' : '−') + fmtAmt(record.amount) }}
          </span>
          <span v-if="Math.abs(record.amount) >= 50000" class="tag-huge">大额</span>
        </template>

        <template v-else-if="column.dataIndex === 'balance'">
          <span class="cell-balance">{{ fmtAmt(record.balance) }}</span>
        </template>

        <template v-else-if="column.dataIndex === 'counter_name'">
          <span class="cell-strong">{{ text || '—' }}</span>
        </template>

        <template v-else-if="column.dataIndex === 'counter_account'">
          <span class="cell-mono">{{ text || '—' }}</span>
        </template>

        <template v-else-if="column.dataIndex === 'counter_bank'">
          <span class="cell-plain">{{ text || '—' }}</span>
        </template>

        <template v-else-if="column.dataIndex === 'channel'">
          <span class="cell-plain">{{ text || '—' }}</span>
        </template>
      </template>
    </a-table>
  </div>
</template>

<style scoped>
.txn-toolbar {
  display: flex;
  gap: 10px;
  margin-bottom: 12px;
  flex-wrap: wrap;
  align-items: center;
}
.txn-total { color: #b0bdc9; font-size: 13px; }
.txn-total b { color: #e6edf3; font-variant-numeric: tabular-nums; }

/* ===== 浅色常规表格(白表头/深字),宽度和容器撑满 ===== */
.txn-light {
  width: 100%;
  display: flex;
  flex-direction: column;
  min-height: 0;
}
.txn-light :deep(.ant-spin-nested-loading),
.txn-light :deep(.ant-table-wrapper) { flex: 1; min-height: 0; }
.txn-light :deep(.ant-table) {
  background: #ffffff;
  border: 1px solid #dfe4eb;
  border-radius: 6px;
}
.txn-light :deep(.ant-table-container), .txn-light :deep(.ant-table-content) {
  border-radius: 6px;
}
.txn-light :deep(.ant-table table) { width: 100% !important; }

/* 表头:白底深字 */
.txn-light :deep(.ant-table-thead > tr > th) {
  background: #ffffff;
  color: #243141;
  font-weight: 600;
  font-size: 13px;
  border-bottom: 2px solid #d9e0e8 !important;
}
.txn-light :deep(.ant-table-thead > tr > th::before) { display: none; }

/* 表体:白底深字,浅斑马纹 */
.txn-light :deep(.ant-table-tbody > tr > td) {
  background: #ffffff;
  color: #2c3644;
  font-size: 13px;
  border-bottom: 1px solid #eef1f5;
  padding-top: 6px;
  padding-bottom: 6px;
}
.txn-light :deep(.ant-table-tbody > tr:nth-child(even)) > td {
  background: #f8fafc;
}
.txn-light :deep(.ant-table-tbody > tr:hover) > td {
  background: #e8f1fd !important;
}

/* 单元格内容 */
.cell-idx { color: #8a97a5; font-variant-numeric: tabular-nums; font-size: 12px; }
.cell-time { line-height: 1.45; font-variant-numeric: tabular-nums; }
.t-date { color: #243141; font-size: 12.5px; }
.t-hms { color: #7a8694; font-size: 11px; }
.cell-mono {
  font-family: Consolas, 'Courier New', monospace;
  font-size: 11.5px;
  color: #3d4a59;
  font-variant-numeric: tabular-nums;
}
.cell-strong { color: #1f2a38; font-weight: 500; }
.cell-plain { color: #4a5665; font-size: 12.5px; }
.cell-balance { color: #5d6a78; font-variant-numeric: tabular-nums; }

/* 方向徽标(浅色底) */
.dir-badge {
  display: inline-block;
  padding: 1px 8px;
  border-radius: 10px;
  font-size: 12px;
  line-height: 18px;
}
.dir-in { background: #fdf3e0; color: #b26a00; }
.dir-out { background: #e9f7ec; color: #1e7e32; }

/* 金额 */
.amt { font-variant-numeric: tabular-nums; letter-spacing: 0.2px; }
.amt-in { color: #d46b08; }
.amt-out { color: #1e7e32; }
.amt.mid { font-weight: 600; }
.amt.big { font-weight: 700; }
.tag-huge {
  display: inline-block;
  margin-left: 6px;
  padding: 0 5px;
  border: 1px solid #e5484d;
  color: #e5484d;
  border-radius: 3px;
  font-size: 10.5px;
  line-height: 15px;
  vertical-align: 1.5px;
  background: #fff1f0;
}

/* 滚动条与空态 */
.txn-light :deep(.ant-table-body) { scrollbar-width: thin; }
.txn-light :deep(.ant-table-placeholder) { background: #fff; color: #7a8694; }
</style>
