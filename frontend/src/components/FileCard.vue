<script setup>
import { computed, reactive, ref } from 'vue'
import { message } from 'ant-design-vue'
import { FileTextOutlined, CopyOutlined, EyeOutlined, DownloadOutlined, RedoOutlined } from '@ant-design/icons-vue'
import { api, fmtTime, openDownload } from '../api'
import { UserOutlined, RobotOutlined } from '@ant-design/icons-vue'

const props = defineProps({ file: Object })
const emit = defineEmits(['parsed'])
// 主程序直接提供的流水:没有原件,也没有解析这一步,卡片只读(不预览、不下载、不重解析)
const readonly = computed(() => props.file.method === 'host')

const preview = reactive({ open: false, loading: false, binary: false, content: '', type: '', error: '' })
const reparsing = ref(false)
const ownerEdit = reactive({ open: false, value: '', saving: false })

function openOwnerEdit() {
  ownerEdit.value = props.file.owner && !props.file.owner.startsWith('卡主(') ? props.file.owner : ''
  ownerEdit.open = true
}

async function saveOwner() {
  const v = ownerEdit.value.trim()
  if (!v) return message.warning('请输入卡主姓名')
  ownerEdit.saving = true
  try {
    await api.setFileOwner(props.file.id, v)
    message.success(`卡主已设为「${v}」`)
    ownerEdit.open = false
    emit('parsed')
  } catch (e) {
    message.error(e.message)
  } finally {
    ownerEdit.saving = false
  }
}

async function guessOwner() {
  ownerEdit.saving = true
  try {
    const d = await api.guessFileOwner(props.file.id)
    message.success(`已自动识别:${d.owner}(主卡 ${d.account})`)
    ownerEdit.open = false
    emit('parsed')
  } catch (e) {
    message.error(e.message)
  } finally {
    ownerEdit.saving = false
  }
}

async function openPreview() {
  preview.open = true
  preview.loading = true
  preview.error = ''
  preview.content = ''
  try {
    const d = await api.filePreview(props.file.case_id, props.file.id)
    preview.binary = !!d.binary
    preview.content = d.content || ''
    preview.type = d.file_type || ''
  } catch (e) {
    preview.error = e.message
  } finally {
    preview.loading = false
  }
}

function copyMd5() {
  if (!props.file.md5) return
  navigator.clipboard?.writeText(props.file.md5)
  message.success('MD5 已复制')
}

function download() {
  openDownload(`/api/cases/${props.file.case_id}/files/${props.file.id}/download`)
}

async function doReparse() {
  reparsing.value = true
  try {
    const d = await api.reparse(props.file.case_id, props.file.id)
    message.success(`重解析完成:${d.count} 笔`)
    emit('parsed')
  } catch (e) {
    message.error(e.message)
  } finally {
    reparsing.value = false
  }
}

const typeColor = { csv: 'green', txt: 'blue', xlsx: 'geekblue', xls: 'geekblue', pdf: 'red' }
</script>

<template>
  <a-card size="small" class="file-card">
    <template #title>
      <span class="file-name" :title="file.filename">
        <file-text-outlined style="color: #1668dc" /> {{ file.filename }}
      </span>
    </template>
    <template #extra>
      <a-tag v-if="readonly" color="geekblue" style="margin: 0">主程序提供</a-tag>
      <template v-else>
        <a-tag v-if="file.kind === 'person'" color="purple" style="margin: 0">人员信息</a-tag>
        <a-tag :color="typeColor[file.file_type] || 'default'" style="margin: 0">{{ (file.file_type || 'file').toUpperCase() }}</a-tag>
        <a-tag v-if="file.kind === 'person'" color="cyan" style="margin: 0 0 0 4px">表头自动识别</a-tag>
        <a-tag v-else :color="file.method === 'ai' ? 'orange' : 'cyan'" style="margin: 0 0 0 4px">
          {{ file.method === 'ai' ? 'AI兜底' : '规则解析' }}
        </a-tag>
      </template>
    </template>

    <div v-if="file.kind !== 'person'" class="file-row">
      <span class="file-k">{{ readonly ? '户主' : '卡主' }}</span>
      <span v-if="readonly" class="owner-chip" :class="{ unknown: !file.owner }">
        <user-outlined /> {{ file.owner || '未提供户名' }}
      </span>
      <a-popover v-else v-model:open="ownerEdit.open" trigger="click" placement="right">
        <template #content>
          <div style="width: 230px">
            <a-input v-model:value="ownerEdit.value" placeholder="输入卡主姓名" @pressEnter="saveOwner" />
            <div style="display: flex; gap: 8px; margin-top: 8px">
              <a-button size="small" type="primary" :loading="ownerEdit.saving" @click="saveOwner">保存姓名</a-button>
              <a-button size="small" :loading="ownerEdit.saving" @click="guessOwner">
                <robot-outlined /> 按主卡号自动识别
              </a-button>
            </div>
          </div>
        </template>
        <span class="owner-chip" :class="{ unknown: !file.owner }" title="点击设置卡主">
          <user-outlined /> {{ file.owner || '未识别,点击设置' }}
        </span>
      </a-popover>
    </div>
    <div class="file-row">
      <span class="file-k">{{ file.kind === 'person' ? '识别人员' : readonly ? '笔数' : '解析笔数' }}</span>
      <b :style="{ color: file.count > 0 ? '#1668dc' : '#cf1322' }">{{ file.count }} {{ file.kind === 'person' ? '人' : '笔' }}</b>
      <span v-if="file.kind !== 'person'" class="file-k" style="margin-left: 18px">覆盖时间</span>
      <span v-if="file.kind !== 'person'" class="file-v">{{ file.time_range || '—' }}</span>
    </div>
    <div v-if="!readonly" class="file-row">
      <span class="file-k">MD5</span>
      <span class="file-v md5" :title="file.md5" @click="copyMd5">
        <template v-if="file.md5">{{ file.md5.slice(0, 16) }}… <copy-outlined /></template>
        <template v-else>—(旧文件未记录)</template>
      </span>
    </div>
    <div v-if="!readonly && file.message && file.count === 0" class="file-row">
      <span class="file-k">备注</span>
      <span class="file-v" style="color: #cf1322">{{ file.message }}</span>
    </div>

    <div v-if="readonly" class="file-actions">
      <span style="flex: 1"></span>
      <span style="color: #b0bdc9; font-size: 12px">主程序于 {{ fmtTime(file.created_at).slice(0, 16) }} 提供</span>
    </div>
    <div v-else class="file-actions">
      <a-button size="small" @click="openPreview"><eye-outlined /> 原始预览</a-button>
      <a-button size="small" @click="download"><download-outlined /> 下载原件</a-button>
      <a-button size="small" :loading="reparsing" title="解析器升级后重新入库(如回填交易卡号)"><redo-outlined /> 重新解析</a-button>
      <span style="flex: 1"></span>
      <span style="color: #b0bdc9; font-size: 12px">{{ fmtTime(file.created_at).slice(0, 16) }}</span>
    </div>

    <a-modal v-model:open="preview.open" :title="`原始预览 · ${file.filename}`" width="760px" footer=null>
      <a-spin :spinning="preview.loading">
        <div v-if="preview.error" style="color: #cf1322">{{ preview.error }}</div>
        <div v-else-if="preview.binary" style="padding: 20px; text-align: center; color: #a4b1bf">
          <p>该格式({{ preview.type }})为二进制文件,不支持文本预览</p>
          <a-button type="primary" @click="download">下载原件查看</a-button>
        </div>
        <pre v-else class="raw-preview">{{ preview.content || '…' }}</pre>
      </a-spin>
    </a-modal>
  </a-card>
</template>

<style scoped>
.file-card .ant-card-head { min-height: 40px; }
.file-name { font-size: 13px; max-width: 320px; display: inline-block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; vertical-align: bottom; }
.file-row { display: flex; align-items: center; gap: 8px; font-size: 13px; line-height: 2; }
.file-k { color: #b0bdc9; flex: none; }
.file-v { color: #242b3a; min-width: 0; }
.md5 { font-family: Consolas, monospace; cursor: pointer; }
.owner-chip {
  display: inline-flex; align-items: center; gap: 5px;
  padding: 1px 10px; border-radius: 12px; cursor: pointer;
  background: #e8f1fd; color: #1668dc; font-size: 12.5px; line-height: 20px;
}
.owner-chip.unknown { background: #fdf3e0; color: #b26a00; }
.owner-chip:hover { opacity: 0.8; }
.md5:hover { color: #1668dc; }
.file-actions { display: flex; gap: 8px; align-items: center; margin-top: 6px; padding-top: 8px; border-top: 1px dashed #e5e9f0; }
.raw-preview {
  max-height: 60vh; overflow: auto; background: #f7f9fc; border: 1px solid #e5e9f0;
  border-radius: 6px; padding: 12px; font-size: 12px; line-height: 1.7; white-space: pre-wrap; word-break: break-all;
}
</style>
