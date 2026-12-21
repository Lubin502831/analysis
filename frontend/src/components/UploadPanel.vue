<script setup>
import { reactive, ref } from 'vue'
import { message } from 'ant-design-vue'
import { InboxOutlined, LoadingOutlined } from '@ant-design/icons-vue'
import { api, watchTask } from '../api'
import FileCard from './FileCard.vue'
import { settings } from '../store'
import { computed } from 'vue'

// 文件按卡住分组(开启开关时使用)
const groupedByOwner = computed(() => {
  const m = new Map()
  for (const f of props.files) {
    const g = f.owner || '未识别卡主'
    if (!m.has(g)) m.set(g, [])
    m.get(g).push(f)
  }
  return Object.fromEntries(m)
})

const props = defineProps({ caseId: String, files: { type: Array, default: () => [] } })
const emit = defineEmits(['uploaded'])

const uploading = ref(false)
const fileRefs = ref([])

// 实时进度状态(WebSocket)
const progress = reactive({
  running: false,
  percent: 0,
  currentFile: '',
  aiBatch: '',   // 如 "AI 批次 3/12"
  logs: [],      // 阶段日志 [{stage, text}]
})
let stopWatch = null

function beforeUpload() {
  return false // 阻止自动上传,手动控制
}

function onChange(info) {
  fileRefs.value = info.fileList.map((f) => f.originFileObj || f)
}

function log(stage, text) {
  progress.logs.push({ stage, text })
  if (progress.logs.length > 50) progress.logs.shift()
}

async function doUpload() {
  const files = fileRefs.value
  if (!files || !files.length) return message.warning('请先选择文件')
  uploading.value = true
  try {
    // 上传立即返回任务 ID,进度走 WebSocket
    const d = await api.upload(props.caseId, files)
    fileRefs.value = []
    startWatch(d.task_id, d.files)
  } catch (e) {
    message.error(e.message)
    uploading.value = false
  }
}

function startWatch(taskId, fileCount) {
  progress.running = true
  progress.percent = 0
  progress.currentFile = ''
  progress.aiBatch = ''
  progress.logs = []
  log('upload', `已接收 ${fileCount} 个文件,开始解析…`)
  uploading.value = false

  stopWatch = watchTask(taskId, (ev) => {
    progress.percent = ev.percent || progress.percent
    if (ev.filename) progress.currentFile = ev.filename
    switch (ev.stage) {
      case 'rule':
        progress.aiBatch = ''
        log('rule', ev.message)
        break
      case 'ai':
        progress.aiBatch = ev.total ? `AI 批次 ${ev.done}/${ev.total}` : ''
        log('ai', ev.message)
        break
      case 'file_done':
        progress.aiBatch = ''
        log('ok', ev.message)
        break
      case 'error':
        progress.aiBatch = ''
        log('err', ev.message)
        message.warning(ev.message)
        break
      case 'done':
        log('ok', ev.message)
        finish(true)
        break
    }
  })
}

function finish(success) {
  progress.running = false
  progress.percent = 100
  stopWatch?.()
  stopWatch = null
  if (success) {
    message.success('解析任务完成')
    emit('uploaded')
  }
}

const stageColor = { upload: '#b0bdc9', rule: '#1668dc', ai: '#d48806', ok: '#389e0d', err: '#cf1322' }
const stageText = { upload: '接收', rule: '规则', ai: 'AI', ok: '完成', err: '失败' }

const methodColor = { rule: 'green', ai: 'orange' }
const methodText = { rule: '规则解析', ai: 'AI 兜底' }
</script>

<template>
  <div style="margin-bottom: 14px">
    <a-upload-dragger
      multiple
      :before-upload="beforeUpload"
      :file-list="[]"
      :disabled="progress.running"
      @change="onChange"
      accept=".csv,.txt,.xlsx,.xls,.pdf,.zip,.rar,.7z"
    >
      <p class="ant-upload-drag-icon">
        <loading-outlined v-if="progress.running" />
        <inbox-outlined v-else />
      </p>
      <p class="ant-upload-text">
        {{ progress.running ? '正在解析,可实时查看下方进度' : '点击或拖拽上传流水文件' }}
      </p>
      <p class="ant-upload-hint" style="color: #b0bdc9">
        支持 CSV / Excel(xlsx/xls) / PDF / TXT,GBK 与 UTF-8 自动识别;支持压缩包(zip/rar/7z)自动解压批量提取,人员信息表自动分流
      </p>
    </a-upload-dragger>
    <div v-if="fileRefs && fileRefs.length && !progress.running" style="margin-top: 10px; text-align: right">
      <a-button type="primary" :loading="uploading" @click="doUpload">
        {{ uploading ? '上传中…' : `开始解析(${fileRefs.length} 个文件)` }}
      </a-button>
    </div>

    <!-- WebSocket 实时进度 -->
    <a-card v-if="progress.running || progress.logs.length" size="small" style="margin-top: 12px"
      title="解析进度(实时)">
      <template #extra>
        <span style="color: #d48806; font-size: 12px">{{ progress.aiBatch }}</span>
      </template>
      <a-progress
        :percent="progress.percent"
        :status="progress.running ? 'active' : 'success'"
        :stroke-color="{ from: '#1668dc', to: '#389e0d' }"
      />
      <div v-if="progress.currentFile" style="color: #a4b1bf; font-size: 12px; margin: -4px 0 8px">
        当前文件:{{ progress.currentFile }}
      </div>
      <div class="progress-logs">
        <div v-for="(l, i) in progress.logs.slice().reverse()" :key="i" style="display: flex; gap: 8px; font-size: 12px; line-height: 1.9">
          <a-tag :color="stageColor[l.stage]" style="min-width: 44px; text-align: center;margin: 4px 0 0;">
            {{ stageText[l.stage] }}
          </a-tag>
          <span :style="{ color: l.stage === 'err' ? '#cf1322' : '#a4b1bf' }">{{ l.text }}</span>
        </div>
      </div>
    </a-card>

    <template v-if="files.length">
      <!-- 按户主分组开关:开启时显示分组标题 -->
      <template v-if="settings.groupFilesByOwner">
        <div v-for="[owner, group] in Object.entries(groupedByOwner)" :key="owner" style="width: 100%">
          <div class="owner-group-title">{{ owner }}<span class="owner-group-count">{{ group.length }} 个文件</span></div>
          <div class="file-grid">
            <file-card v-for="f in group" :key="f.id" :file="f" @parsed="$emit('uploaded')" />
          </div>
        </div>
      </template>
      <div v-else class="file-grid">
        <file-card v-for="f in files" :key="f.id" :file="f" @parsed="$emit('uploaded')" />
      </div>
    </template>
  </div>
</template>

<style scoped>
.progress-logs {
  max-height: 180px;
  overflow-y: auto;
}
.owner-group-title {
  font-weight: 600;
  color: #243141;
  font-size: 13.5px;
  margin: 12px 0 8px;
}
.owner-group-count {
  font-weight: 400;
  color: #a4b1bf;
  font-size: 12px;
  margin-left: 8px;
}
</style>
