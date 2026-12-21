<script setup>
import { computed, onMounted, ref, watch } from 'vue'
import { message } from 'ant-design-vue'
import { marked } from 'marked'
import { sseGet, api, noTxnHint, openDownload } from '../api'

const props = defineProps({ caseId: String, reportMd: String, txnCount: Number })
const emit = defineEmits(['regenerated'])

const generating = ref(false)
const streamText = ref('')
const model = ref('')
let controller = null

const rendered = computed(() => {
  const md = generating.value ? streamText.value : props.reportMd || ''
  return marked.parse(md, { async: false, breaks: true })
})

async function generate() {
  if (props.txnCount === 0) return message.warning(noTxnHint())
  if (generating.value) return
  // 模型下拉数据
  let modelName = ''
  try {
    const d = await api.models()
    modelName = d.current
  } catch { /* 模型列表失败不阻塞 */ }

  generating.value = true
  streamText.value = ''
  try {
    await sseGet(`/api/cases/${props.caseId}/analyze`, (ev) => {
      if (ev.type === 'delta') streamText.value += ev.content
      if (ev.type === 'error') message.error(ev.message)
      if (ev.type === 'done') {
        message.success('研判报告已生成并保存')
        emit('regenerated')
      }
    })
  } catch (e) {
    message.error(e.message)
  } finally {
    generating.value = false
  }
}

function stop() {
  controller?.abort()
  generating.value = false
}

function exportReport(format) {
  openDownload(`/api/cases/${props.caseId}/export?format=${format}`)
}

onMounted(() => { if (!props.reportMd && props.txnCount > 0) generate() })
watch(() => props.reportMd, () => { if (!props.reportMd && props.txnCount > 0) generate() })
</script>

<template>
  <div>
    <div style="display: flex; gap: 10px; margin-bottom: 12px; align-items: center">
      <a-button type="primary" :loading="generating" @click="generate">
        {{ generating ? 'AI 研判生成中…' : (reportMd ? '重新生成研判报告' : '一键自主分析') }}
      </a-button>
      <a-button v-if="reportMd && !generating" @click="exportReport('md')">导出 Markdown</a-button>
      <a-button v-if="reportMd && !generating" @click="exportReport('html')">导出 HTML</a-button>
      <span style="flex: 1"></span>
      <span v-if="generating" style="color: #aab6c2; font-size: 12px">
        基于统计指标生成,约需 1-3 分钟
      </span>
    </div>

    <a-card v-if="reportMd || streamText">
      <div class="md-report" :class="{ 'streaming-cursor': generating }" v-html="rendered"></div>
    </a-card>
    <a-empty v-else description="尚未生成研判报告" style="padding: 60px 0" />
  </div>
</template>
