<script setup>
import { nextTick, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { theme, message } from 'ant-design-vue'
import { VerticalRightOutlined } from '@ant-design/icons-vue'
import { api, isEmbedded, notifyAppReady } from './api'
import { settings, loadSettings } from './store'
import HostCase from './views/HostCase.vue'

const router = useRouter()

const themeCfg = {
  algorithm: theme.defaultAlgorithm,
  token: { colorPrimary: '#1668dc', borderRadius: 6, colorBgLayout: '#eef1f6' },
}

const settingsOpen = ref(false)
const state = reactive({
  provider: 'ollama', ollamaUrl: '', apiBase: '', apiKey: '', hasApiKey: false,
  model: '', models: [], current: '',
  fastFlowMinutes: 60, directQueryMode: true, groupFilesByOwner: false,
  dedupeByRef: false, mergeInternal: false, excludeHedge: false, excludeDaily: false,
  saving: false,
})

async function openSettings() {
  settingsOpen.value = true
  try {
    // 模型列表取不到(服务没启动、地址或 Key 还没填)不影响其余设置的显示和保存
    const [d, s] = await Promise.all([api.models().catch(() => null), api.settings()])
    state.provider = s.provider || 'ollama'
    state.apiBase = s.api_base || ''
    state.hasApiKey = !!s.has_api_key
    state.ollamaUrl = s.ollama_url || d?.ollama_url || ''
    state.current = s.model || d?.current || ''
    state.models = d?.models || []
    if (!state.models.find((m) => m.name === state.current) && state.models.length) {
      state.current = state.models[0].name
    }
    state.fastFlowMinutes = s.fast_flow_minutes || 60
    state.directQueryMode = !!s.direct_query_mode
    state.groupFilesByOwner = !!s.group_files_by_owner
    state.dedupeByRef = !!s.dedupe_by_ref
    state.mergeInternal = !!s.merge_internal
    state.excludeHedge = !!s.exclude_hedge
    state.excludeDaily = !!s.exclude_daily
  } catch (e) {
    state.models = []
  }
}

// 切换服务商后,新服务商的模型列表要保存后才取得到,先清空;模型名可以直接填写
function onProviderChange() {
  state.models = []
}

async function save() {
  state.saving = true
  try {
    await api.saveSettings({
      provider: state.provider,
      ollama_url: state.ollamaUrl,
      api_base: state.apiBase,
      api_key: state.apiKey,
      model: state.current,
      fast_flow_minutes: state.fastFlowMinutes,
      direct_query_mode: state.directQueryMode,
      group_files_by_owner: state.groupFilesByOwner,
      dedupe_by_ref: state.dedupeByRef,
      merge_internal: state.mergeInternal,
      exclude_hedge: state.excludeHedge,
      exclude_daily: state.excludeDaily,
    })
    await loadSettings() // 同步全局状态(工作台分组等立即生效)
    message.success('设置已保存')
    settingsOpen.value = false
  } catch (e) {
    message.error(e.message)
  } finally {
    state.saving = false
  }
}

onMounted(async () => {
  loadSettings()
  window.addEventListener('fund:bridge', syncEmbedded)
  // 嵌入模式由 HostCase 在案件就位后通知宿主;独立运行时,首个路由页面渲染完成后再撤掉加载遮罩
  if (!isEmbedded()) {
    try { await router.isReady() } catch { /* 路由异常不阻塞 */ }
    await nextTick()
    notifyAppReady()
  }
})
onBeforeUnmount(() => window.removeEventListener('fund:bridge', syncEmbedded))

// 嵌入桌面插件:显示"收起"按钮。桥接对象可能晚于页面注入,监听事件同步,
// 出现时补发就绪通知(宿主据此撤掉加载遮罩)
const embedded = ref(isEmbedded())
function syncEmbedded() {
  const now = isEmbedded()
  if (now && !embedded.value) notifyAppReady()
  embedded.value = now
}
function collapseToBall() {
  window.fundBridge?.collapse?.()
}
</script>

<template>
  <a-config-provider :theme="themeCfg" :locale="{ locale: 'zh_CN' }">
    <a-layout style="min-height: 100vh">
      <a-layout-header style="
        background: #ffffff;
        border-bottom: 1px solid #e5e9f0;
        display: flex;
        align-items: center;
        padding: 0 24px;
        gap: 14px;
      ">
        <!-- 产品名与图标:图标就是浏览器标签用的那个文件(frontend/public/favicon.svg),定制时只换那一个文件 -->
        <span class="brand">
          <img class="brand-icon" src="/favicon.svg" alt="" />
          资金流水智能研判系统
        </span>
        <a-tag color="blue">公安实战版</a-tag>
        <span style="flex: 1"></span>
        <a-button type="text" style="color: #a4b1bf" @click="openSettings">⚙ 模型设置</a-button>
        <a-button v-if="embedded" type="text" style="color: #a4b1bf" title="收起为悬浮球" @click="collapseToBall">
          <template #icon><vertical-right-outlined /></template>
          收起
        </a-button>
      </a-layout-header>
      <a-layout-content style="padding: 16px 24px">
        <!-- 嵌入桌面插件:案件由宿主提供,入口直接是本案的研判工作台,没有案件列表和新建案件 -->
        <host-case v-if="embedded" />
        <router-view v-else />
      </a-layout-content>
    </a-layout>

    <a-drawer v-model:open="settingsOpen" title="模型与分析设置" width="440">
      <a-form layout="vertical">
        <a-divider orientation="left" plain>模型</a-divider>
        <a-form-item label="AI 服务商">
          <a-radio-group v-model:value="state.provider" button-style="solid" @change="onProviderChange">
            <a-radio-button value="ollama">本地 Ollama</a-radio-button>
            <a-radio-button value="openai">OpenAI 兼容接口</a-radio-button>
            <a-radio-button value="anthropic">Anthropic 兼容接口</a-radio-button>
          </a-radio-group>
        </a-form-item>
        <a-form-item v-if="state.provider === 'ollama'" label="Ollama 服务地址">
          <a-input v-model:value="state.ollamaUrl" placeholder="http://localhost:11434" />
        </a-form-item>
        <template v-else>
          <a-form-item :label="state.provider === 'anthropic' ? 'API 地址(Anthropic 协议)' : 'API 地址(OpenAI 兼容)'"
            :extra="state.provider === 'anthropic' ? '填接口的根地址,程序会在后面拼接 /v1/messages' : '一般以 /v1 结尾,程序会在后面拼接 /chat/completions'">
            <a-input v-model:value="state.apiBase"
              :placeholder="state.provider === 'anthropic' ? 'https://api.example.com' : 'https://api.example.com/v1'" />
          </a-form-item>
          <a-form-item label="API Key" :extra="state.hasApiKey ? '已配置(留空则沿用已保存的 Key)' : '在对应平台控制台获取'">
            <a-input-password v-model:value="state.apiKey" placeholder="粘贴 API Key" />
          </a-form-item>
        </template>
        <a-form-item label="默认模型"
          :extra="state.models.length ? '' : '没取到模型列表,请直接填写模型名称;填好地址和 Key 并保存后,这里会列出可选模型'">
          <a-auto-complete v-model:value="state.current" style="width: 100%" placeholder="选择或填写模型名称" :options="
            state.models.map((m) => ({
              value: m.name,
              label: m.size ? `${m.name} (${(m.size / 1e9).toFixed(1)}GB)` : m.name,
            }))
          " />
        </a-form-item>

        <a-divider orientation="left" plain>实战分析</a-divider>
        <a-form-item label="快进快出时间阈值(分钟)" extra="入账后该时间窗内出现约等额(±10%)转出即配为一组快进快出,影响统计与研判报告">
          <a-input-number v-model:value="state.fastFlowMinutes" :min="5" :max="1440" :step="5"
            style="width: 160px" addon-after="分钟" />
        </a-form-item>
        <a-form-item extra="开启后:明确查询流水数据(如「6217xxx 的账目」「对方笔数最多的10个账户」)时,AI 直接全量输出结果,不省略、不加分析建议">
          <template #label>直接查询模式<a-switch v-model:checked="state.directQueryMode" style="margin-left: 10px" /></template>
        </a-form-item>
        <a-form-item extra="开启后:流水文件列表与明细抽屉按账户主体(户主)分组显示,便于多人多账户案件管理">
          <template #label>流水文件按户主分组<a-switch v-model:checked="state.groupFilesByOwner" style="margin-left: 10px" /></template>
        </a-form-item>

        <a-divider orientation="left" plain>数据清洗(影响统计口径)</a-divider>
        <a-form-item extra="挂失换卡前后两份流水中,同一笔交易流水号相同:开启后只保留一条。需重新解析旧文件以回填流水号">
          <template #label>换卡重复去重(按流水号)<a-switch v-model:checked="state.dedupeByRef" style="margin-left: 10px" /></template>
        </a-form-item>
        <a-form-item extra="同案内 A卡→B卡 的转出与到账各有一条:开启后成对剔除,总账不虚增;被剔除的交易在总览中列明">
          <template #label>内部互转只计一次<a-switch v-model:checked="state.mergeInternal" style="margin-left: 10px" /></template>
        </a-form-item>
        <a-form-item extra="同卡同对手同金额一进一出(对倒/测试类):开启后不纳入统计">
          <template #label>对冲交易排除<a-switch v-model:checked="state.excludeHedge" style="margin-left: 10px" /></template>
        </a-form-item>
        <a-form-item extra="生活消费(餐饮/电商/缴费)及银行杂项(手续费/短信服务费/利息/冲正):开启后不纳入资金分析">
          <template #label>生活消费排除<a-switch v-model:checked="state.excludeDaily" style="margin-left: 10px" /></template>
        </a-form-item>

        <a-button type="primary" :loading="state.saving" @click="save">保存</a-button>
      </a-form>
    </a-drawer>
  </a-config-provider>
</template>
