<script setup>
import { computed, onActivated, ref } from 'vue'
import { message } from 'ant-design-vue'
import { UserOutlined, PhoneOutlined, EnvironmentOutlined, BankOutlined, IdcardOutlined, SearchOutlined } from '@ant-design/icons-vue'
import { api, fmtAmt, isEmbedded } from '../api'

const props = defineProps({ caseId: String })
const emit = defineEmits(['search-txn'])
// 嵌入桌面插件时没有上传入口,空状态里的说明也不一样
const embedded = isEmbedded()

const loading = ref(false)
const persons = ref([])
const kw = ref('')

// keep-alive 激活即刷新(上传人员文件后切回本页自动生效)
onActivated(load)

async function load() {
  loading.value = true
  try {
    persons.value = await api.casePersons(props.caseId)
  } catch (e) {
    message.error(e.message)
  } finally {
    loading.value = false
  }
}

// 按属性类型分组(后端已按值去重)
function group(p) {
  const g = { phone: [], address: [], employer: [], email: [], other: [], id_type: [], birth: [] }
  for (const a of p.attrs || []) (g[a.kind] || (g[a.kind] = [])).push(a)
  return g
}

// 身份证提取出生日期与性别(18 位)
function idInfo(idNo) {
  if (!idNo || idNo.length !== 18) return ''
  const b = `${idNo.slice(6, 10)}-${idNo.slice(10, 12)}-${idNo.slice(12, 14)}`
  const male = Number(idNo[16]) % 2 === 1
  return `${b} · ${male ? '男' : '女'}`
}

const filtered = computed(() => {
  const q = kw.value.trim()
  if (!q) return persons.value
  return persons.value.filter((p) => {
    if (p.name.includes(q) || (p.id_no || '').includes(q)) return true
    return (p.attrs || []).some((a) => (a.value || '').includes(q))
  })
})

// 展示排序:与本案关联度(名下卡+对手交易)优先,其次信息量
const linkScore = (p) => (p.cards?.length ? 1 : 0) + (p.as_counter ? 1 : 0)
const sorted = computed(() => {
  return [...filtered.value].sort((a, b) =>
    linkScore(b) - linkScore(a) || (b.attr_count || 0) - (a.attr_count || 0))
})

function locateCard(card) {
  const tail = card.account.length > 4 ? card.account.slice(-4) : card.account
  emit('search-txn', { q: card.account, label: `卡 ${card.account}(尾号${tail})` })
}

function locateCounter(p) {
  emit('search-txn', { q: p.name, label: `与「${p.name}」的交易` })
}

const phoneColor = { mobile: 'blue', tel: 'green', other: 'default' }
</script>

<template>
  <div class="people-tab">
    <div class="people-bar">
      <a-input-search v-model:value="kw" placeholder="搜索姓名 / 身份证 / 电话 / 住址 / 单位" allow-clear style="max-width: 360px">
        <template #prefix><search-outlined style="color: #a4b1bf" /></template>
      </a-input-search>
      <span class="people-count" v-if="persons.length">共 <b>{{ persons.length }}</b> 人
        <template v-if="kw">,命中 {{ filtered.length }} 人</template>
      </span>
      <span style="flex: 1"></span>
      <a-button size="small" @click="load">刷新</a-button>
    </div>

    <a-spin :spinning="loading">
      <a-empty v-if="!loading && !persons.length" description="暂无人员档案">
        <template #image><user-outlined style="font-size: 48px; color: #c6d0dc" /></template>
        <div style="color: #8a97a6; font-size: 13px; max-width: 420px; margin: 0 auto">
          <template v-if="embedded">
            主程序还没有提供这个案件的人员信息
            <div style="margin-top: 4px; color: #b0bdc9; font-size: 12px">交易对手可以在「案件总览」和「流水明细」里查看</div>
          </template>
          <template v-else>
            在「📁 数据文件」中上传人员信息表(联系方式 / 住址 / 客户信息,CSV / Excel),
            系统按表头自动识别为人员档案(不进流水库),并在此处按人聚合成卡片。
          </template>
        </div>
      </a-empty>

      <a-empty v-else-if="!loading && !sorted.length" description="没有匹配的人员" />

      <div v-else class="people-grid">
        <div v-for="p in sorted" :key="p.id" class="person-card">
          <div class="pc-head">
            <div class="pc-avatar">{{ p.name.slice(0, 1) }}</div>
            <div class="pc-title">
              <div class="pc-name">
                {{ p.name }}
                <a-tag v-if="p.cards && p.cards.length" color="purple" style="margin-left: 6px">卡主</a-tag>
                <a-tag v-else-if="p.as_counter" color="orange" style="margin-left: 6px">交易对手</a-tag>
              </div>
              <div class="pc-id" :title="p.id_no"><idcard-outlined /> {{ p.id_no || '证照号缺失' }}</div>
              <div v-if="idInfo(p.id_no)" class="pc-id">{{ idInfo(p.id_no) }}</div>
            </div>
          </div>

          <div class="pc-body">
            <div v-if="group(p).phone.length" class="pc-row">
              <span class="pc-k"><phone-outlined /> 电话</span>
              <div class="pc-tags">
                <a-tag v-for="ph in group(p).phone" :key="ph.value" :color="phoneColor[ph.vtype] || 'default'"
                  style="margin: 2px 4px 2px 0; font-family: Consolas, monospace">{{ ph.value }}</a-tag>
              </div>
            </div>
            <div v-if="group(p).address.length" class="pc-row">
              <span class="pc-k"><environment-outlined /> 住址</span>
              <div class="pc-list">
                <div v-for="a in group(p).address" :key="a.value" class="pc-li" :title="a.value">{{ a.value }}</div>
              </div>
            </div>
            <div v-if="group(p).employer.length" class="pc-row">
              <span class="pc-k"><bank-outlined /> 单位</span>
              <div class="pc-list">
                <div v-for="e in group(p).employer" :key="e.value" class="pc-li">{{ e.value }}</div>
              </div>
            </div>
            <div v-if="group(p).email.length" class="pc-row">
              <span class="pc-k">邮箱</span>
              <div class="pc-tags">
                <a-tag v-for="e in group(p).email" :key="e.value" style="margin: 2px 4px 2px 0">{{ e.value }}</a-tag>
              </div>
            </div>
            <div v-if="group(p).other.length" class="pc-row">
              <span class="pc-k">其他</span>
              <div class="pc-list">
                <div v-for="o in group(p).other.slice(0, 4)" :key="o.value" class="pc-li" style="color: #8a97a6">{{ o.value }}</div>
              </div>
            </div>
          </div>

          <div class="pc-link" v-if="p.cards && p.cards.length || p.as_counter">
            <div v-if="p.cards && p.cards.length" class="pc-row">
              <span class="pc-k">名下卡</span>
              <div class="pc-tags">
                <a-tag v-for="cd in p.cards" :key="cd.account" color="purple" class="pc-card-tag"
                  style="cursor: pointer" :title="`${cd.account} · 点击查看流水`"
                  @click="locateCard(cd)">尾号{{ cd.account.slice(-4) }} · {{ cd.count.toLocaleString() }}笔</a-tag>
              </div>
            </div>
            <div v-if="p.as_counter" class="pc-row">
              <span class="pc-k">对手交易</span>
              <a class="pc-counter" @click="locateCounter(p)">
                {{ p.as_counter.count.toLocaleString() }} 笔(收 {{ fmtAmt(p.as_counter.in_amt) }} / 付 {{ fmtAmt(p.as_counter.out_amt) }})→ 查看明细
              </a>
            </div>
          </div>
          <div v-else class="pc-link pc-none">本案流水中未发现关联(非卡主、非交易对手)</div>
        </div>
      </div>
    </a-spin>
  </div>
</template>

<style scoped>
.people-tab { height: 100%; overflow: auto; padding: 14px 16px; }
.people-bar { display: flex; align-items: center; gap: 12px; margin-bottom: 14px; }
.people-count { color: #8a97a6; font-size: 13px; }
.people-grid {
  display: grid; grid-template-columns: repeat(auto-fill, minmax(360px, 1fr));
  gap: 12px; align-items: start;
}
.person-card {
  background: #fff; border: 1px solid #e5e9f0; border-radius: 8px;
  padding: 14px; display: flex; flex-direction: column; gap: 10px;
}
.person-card:hover { border-color: #b8d4f5; box-shadow: 0 2px 8px rgba(22, 104, 220, 0.08); }
.pc-head { display: flex; gap: 10px; align-items: center; border-bottom: 1px dashed #e5e9f0; padding-bottom: 10px; }
.pc-avatar {
  width: 44px; height: 44px; border-radius: 50%; flex: none;
  background: linear-gradient(135deg, #1668dc, #6fa8f0);
  color: #fff; font-size: 19px; font-weight: 600;
  display: flex; align-items: center; justify-content: center;
}
.pc-title { min-width: 0; }
.pc-name { font-size: 15px; font-weight: 600; color: #242b3a; }
.pc-id { font-size: 12px; color: #8a97a6; font-family: Consolas, monospace; }
.pc-body { display: flex; flex-direction: column; gap: 6px; }
.pc-row { display: flex; gap: 8px; font-size: 12.5px; }
.pc-k { color: #8a97a6; flex: none; width: 52px; }
.pc-tags { flex: 1; min-width: 0; }
.pc-list { flex: 1; min-width: 0; }
.pc-li {
  color: #3d4757; line-height: 1.6;
  overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
.pc-link { border-top: 1px dashed #e5e9f0; padding-top: 8px; }
.pc-none { color: #b0bdc9; font-size: 12px; }
.pc-counter { color: #1668dc; cursor: pointer; font-size: 12.5px; }
.pc-counter:hover { text-decoration: underline; }
.pc-card-tag { font-family: Consolas, monospace; }
</style>
