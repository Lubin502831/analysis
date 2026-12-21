<script setup>
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { message } from 'ant-design-vue'
import { api, fmtTime } from '../api'
import { settings } from '../store'
import UploadPanel from '../components/UploadPanel.vue'
import HostSources from '../components/HostSources.vue'
import OverviewTab from '../components/OverviewTab.vue'
import ReportTab from '../components/ReportTab.vue'
import ChatTab from '../components/ChatTab.vue'
import TxnTable from '../components/TxnTable.vue'
import FileCard from '../components/FileCard.vue'
import PeopleTab from '../components/PeopleTab.vue'
import { EditOutlined } from '@ant-design/icons-vue'

// id:案件 ID;embedded:嵌入桌面插件(案件和流水由主程序提供:没有可返回的案件列表,也不上传文件)
const props = defineProps({ id: String, embedded: Boolean })
const router = useRouter()

const info = reactive({ case: null, files: [], txnCount: 0 })
const statsVersion = ref(0) // 流水变更后通知总览刷新

// 右侧项目区:横向导航切换详情;流水明细走抽屉
const detailKey = ref('overview')
const txnDrawer = ref(false)
// 嵌入模式:流水由主程序经插件交给研判服务,「数据文件」换成只读的流水来源,没有上传入口
const detailViews = { overview: OverviewTab, people: PeopleTab, files: props.embedded ? HostSources : UploadPanel, report: ReportTab }
const sourceWord = computed(() => (props.embedded ? '流水来源' : '文件'))

const navItems = [
  { key: 'overview', label: '案件总览' },
  { key: 'people', label: '人员档案' },
  { key: 'txns', label: '流水明细' },
  { key: 'files', label: props.embedded ? '流水来源' : '📁 数据文件' },
  { key: 'report', label: '研判报告' },
]

function onNav(item) {
  if (item.key === 'txns') {
    txnDrawer.value = true
    return
  }
  detailKey.value = item.key
}

const activeView = computed(() => detailViews[detailKey.value])
const viewProps = computed(() => ({
  overview: { caseId: props.id, version: statsVersion.value },
  people: { caseId: props.id },
  files: { caseId: props.id, files: info.files },
  report: { caseId: props.id, reportMd: info.case?.report_md, txnCount: info.txnCount },
}[detailKey.value]))

// 抽屉内流水导航:开启"按户主分组"时为卡(账户)维度,否则文件维度
const txnTreeKey = ref('')   // select:ext 联动筛选用
const txnExt = ref(null)     // 聊天右键联动的外部筛选 {q,min,max,label}
const checkedFiles = ref([]) // 文件维度:勾选的文件 key ['f-1','f-3']
const accounts = ref([])     // 卡维度:案件内全部本方账户
const checkedAccounts = ref([]) // 卡维度:勾选的本方卡号
const accName = reactive({ open: false, account: '', value: '', saving: false })

const txnTreeData = computed(() => {
  const nodes = []
  if (txnExt.value) nodes.push({ key: 'ext', title: `🔍 ${txnExt.value.label}`, disableCheckbox: true })
  for (const f of info.files) nodes.push({ key: `f-${f.id}`, title: f.filename })
  return nodes
})
const selectedFiles = computed(() => info.files.filter((f) => checkedFiles.value.includes(`f-${f.id}`)))
const accView = computed(() => settings.groupFilesByOwner && accounts.value.length > 0)

// 卡显示名:命名 > 卡号
function accLabel(a) {
  const tail = a.account.length > 4 ? a.account.slice(-4) : a.account
  return a.name ? `${a.name}(尾号${tail})` : `卡 ${a.account}`
}

function toggleAccount(acc) {
  const i = checkedAccounts.value.indexOf(acc)
  if (i >= 0) checkedAccounts.value.splice(i, 1)
  else checkedAccounts.value.push(acc)
  txnTreeKey.value = ''
}

function openAccName(a) {
  accName.account = a.account
  accName.value = a.name || ''
  accName.open = true
}

async function saveAccName() {
  const v = accName.value.trim()
  if (!v) return message.warning('请输入卡主姓名')
  accName.saving = true
  try {
    await api.setCardOwner(props.id, accName.account, v)
    message.success('卡主已命名')
    accName.open = false
    accounts.value = await api.caseAccounts(props.id)
  } catch (e) {
    message.error(e.message)
  } finally {
    accName.saving = false
  }
}

// 默认勾选第一项:抽屉打开或列表变化时,若一项都没勾则补选第一个
watch([() => txnDrawer.value, () => info.files.length], () => {
  if (!txnDrawer.value) return
  if (accView.value) {
    if (!checkedAccounts.value.length && accounts.value.length) {
      checkedAccounts.value = [accounts.value[0].account]
    }
  } else if (info.files.length && !checkedFiles.value.length) {
    checkedFiles.value = [`f-${info.files[0].id}`]
  }
})

// 维度切换时清另一维勾选
watch(accView, () => {
  checkedAccounts.value = []
  checkedFiles.value = []
})

function onTreeCheck(keys) {
  checkedFiles.value = keys.filter((k) => k !== 'ext')
  txnTreeKey.value = '' // 勾选变化时退出联动筛选态
}

// 聊天右键联动:按人名/金额打开流水抽屉筛选
function onSearchTxn(f) {
  txnExt.value = f
  txnTreeKey.value = 'ext'
  txnDrawer.value = true
}

async function load() {
  try {
    const d = await api.getCase(props.id)
    info.case = d.case
    info.files = d.files || []
    info.txnCount = d.txn_count
    if (settings.groupFilesByOwner) {
      accounts.value = (await api.caseAccounts(props.id)) || []
    }
  } catch (e) {
    message.error(e.message)
  }
}

function onUploaded() {
  // 解析任务完成(进度经 WS 已展示),刷新案件数据与统计
  message.success('流水已更新')
  statsVersion.value++
  load()
}

// 分组开关切换时拉取/清空账户列表
watch(() => settings.groupFilesByOwner, async (on) => {
  if (on) accounts.value = (await api.caseAccounts(props.id).catch(() => [])) || []
  else { accounts.value = []; checkedAccounts.value = [] }
})

onMounted(load)
</script>

<template>
  <div v-if="info.case" class="wb-root">
    <!-- 案件头 -->
    <div style="display: flex; align-items: center; gap: 12px; margin-bottom: 10px; flex: none">
      <a-button v-if="!embedded" size="small" @click="router.push('/')">← 返回</a-button>
      <h3 style="margin: 0">{{ info.case.name }}</h3>
      <a-tag v-if="info.case.case_no" color="blue">{{ info.case.case_no }}</a-tag>
      <a-tag :color="info.txnCount ? 'geekblue' : 'default'" style="cursor: pointer" @click="txnDrawer = true">
        流水 {{ info.txnCount }} 笔
      </a-tag>
      <span style="flex: 1"></span>
      <span v-if="!embedded" style="color: #b0bdc9; font-size: 12px">创建于 {{ fmtTime(info.case.created_at) }}</span>
    </div>

    <!-- 左 AI 问答 / 右 项目 -->
    <div class="wb-split">
      <div class="panel ai-panel">
        <div class="panel-head">智能问答<span style="font-weight: 400; color: #b0bdc9; font-size: 12px">基于本案流水数据</span></div>
        <div class="panel-body" style="display: flex; flex-direction: column">
          <chat-tab :case-id="props.id" :txn-count="info.txnCount" @search-txn="onSearchTxn" />
        </div>
      </div>

      <div class="panel proj-panel">
        <!-- 横向导航 -->
        <div class="panel-head" style="gap: 4px">
          <div class="hnav">
            <div
              v-for="item in navItems"
              :key="item.key"
              class="hnav-item"
              :class="{ active: detailKey === item.key }"
              @click="onNav(item)"
            >{{ item.label }}</div>
          </div>
        </div>
        <!-- 详情 -->
        <div class="panel-body detail-area">
          <keep-alive>
            <component
              :is="activeView"
              v-bind="viewProps"
              @uploaded="onUploaded"
              @regenerated="load"
              @search-txn="onSearchTxn"
            />
          </keep-alive>
        </div>
      </div>
    </div>

    <!-- 流水明细抽屉:左侧 流水来源(卡/文件维度) + 右侧明细 -->
    <a-drawer v-model:open="txnDrawer" title="流水明细" width="88%" :body-style="{ padding: '14px 16px' }">
      <div class="txn-drawer-body">
        <div class="txn-tree">
          <!-- 卡(账户)维度:按户主分组开启时,多卡批量文件自动拆出每张卡 -->
          <template v-if="accView">
            <div class="tree-cap">账户(卡) · {{ accounts.length }} 张</div>
            <div v-if="txnExt" class="acc-item active" style="cursor: default">
              <span style="flex: 1; font-size: 12.5px; color: #1668dc">🔍 {{ txnExt.label }}</span>
              <a-button type="text" size="small" @click="txnExt = null; txnTreeKey = ''">✕</a-button>
            </div>
            <div v-for="a in accounts" :key="a.account" class="acc-item" :class="{ active: checkedAccounts.includes(a.account) }">
              <a-checkbox :checked="checkedAccounts.includes(a.account)" @change="toggleAccount(a.account)" />
              <div class="acc-main" @click="toggleAccount(a.account)">
                <div class="acc-name" :title="a.account">{{ accLabel(a) }}</div>
                <div class="acc-sub">{{ a.count.toLocaleString() }} 笔 · {{ a.file_count }} 个文件</div>
              </div>
              <a-button type="text" size="small" title="命名卡主" @click.stop="openAccName(a)">
                <edit-outlined style="color: #a4b1bf" />
              </a-button>
            </div>
          </template>
          <!-- 文件维度 -->
          <template v-else>
            <div class="tree-cap">{{ sourceWord }} · {{ info.files.length }} 个</div>
            <a-tree
              checkable
              block-node
              :tree-data="txnTreeData"
              :checked-keys="checkedFiles"
              :selected-keys="txnTreeKey ? [txnTreeKey] : []"
              :default-expand-all="true"
              @check="onTreeCheck"
              @select="(keys) => { if (keys.length && keys[0] === 'ext') txnTreeKey = 'ext' }"
            />
          </template>
        </div>
        <div class="txn-main">
          <!-- 聊天联动筛选:临时视图,不受勾选影响 -->
          <txn-table v-if="txnTreeKey === 'ext'" key="ext" :case-id="props.id" :preset="txnExt" />
          <!-- 卡维度:勾选多张卡合并展示 -->
          <template v-else-if="accView">
            <template v-if="checkedAccounts.length">
              <a-alert v-if="checkedAccounts.length > 1" type="info" show-icon style="margin-bottom: 12px"
                :message="`已合并 ${checkedAccounts.length} 张卡流水(按本方卡号过滤)`" />
              <txn-table :key="'acc:' + checkedAccounts.join(',')" :case-id="props.id"
                :account-ids="checkedAccounts" />
            </template>
            <a-empty v-else description="请在左侧勾选要查看的账户(卡)" style="padding: 100px 0" />
          </template>
          <!-- 文件维度:单个显示文件卡片,多个合并展示 -->
          <template v-else-if="selectedFiles.length">
            <file-card v-if="selectedFiles.length === 1" :file="selectedFiles[0]" style="margin-bottom: 12px" @parsed="load" />
            <a-alert v-else type="info" show-icon style="margin-bottom: 12px"
              :message="`已合并 ${selectedFiles.length} 个${sourceWord}流水:${selectedFiles.map((f) => f.filename).join('、')}`" />
            <txn-table :key="selectedFiles.map((f) => f.id).join(',')" :case-id="props.id"
              :file-ids="selectedFiles.map((f) => f.id)" />
          </template>
          <!-- 未勾选任何文件:占位 -->
          <a-empty v-else :description="`请在左侧勾选要查看的${sourceWord}`" style="padding: 100px 0" />
        </div>
      </div>
    </a-drawer>

    <!-- 卡主命名弹窗 -->
    <a-modal v-model:open="accName.open" title="命名卡主" ok-text="保存" cancel-text="取消" :confirm-loading="accName.saving" @ok="saveAccName">
      <p style="color: #a4b1bf; font-size: 12px">卡号:{{ accName.account }}</p>
      <a-input v-model:value="accName.value" placeholder="输入持卡人姓名,如:郭XX" @pressEnter="saveAccName" />
    </a-modal>
  </div>
</template>

<style scoped>
.tree-cap { font-size: 12px; color: #a4b1bf; padding: 2px 8px 8px; letter-spacing: 1px; }
.acc-item {
  display: flex; align-items: center; gap: 8px;
  padding: 7px 8px; border-radius: 8px; cursor: pointer; margin-bottom: 2px;
}
.acc-item:hover { background: rgba(22, 104, 220, 0.08); }
.acc-item.active { background: rgba(22, 104, 220, 0.14); }
.acc-main { flex: 1; min-width: 0; }
.acc-name { font-size: 13px; color: #242b3a; font-weight: 500; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.acc-sub { font-size: 11px; color: #a4b1bf; font-variant-numeric: tabular-nums; }
</style>
