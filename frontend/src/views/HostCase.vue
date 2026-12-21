<script setup>
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { api, hostCase, notifyAppReady } from '../api'
import Workbench from './Workbench.vue'

// 嵌入桌面插件时的入口:案件由主程序提供(插件 API setCase / openCase),页面只负责研判,
// 不提供案件列表和新建案件。主程序切换案件时插件会重新加载页面,所以这里只在进入时取一次
const state = ref('loading') // loading | ready | empty | error
const caseId = ref('')
const error = ref('')
let busy = false

async function open() {
  if (busy || state.value === 'ready') return
  busy = true
  try {
    const info = hostCase()
    if (!info) {
      state.value = 'empty'
    } else {
      state.value = 'loading'
      try {
        const d = await api.openCase(info)
        caseId.value = String(d.id)
        state.value = 'ready'
      } catch (e) {
        error.value = e.message
        state.value = 'error'
      }
    }
    notifyAppReady() // 案件就位(或确认没有案件)后再撤掉插件的加载遮罩
  } finally {
    busy = false
  }
}

onMounted(open)
// 桥接对象可能晚于页面注入:注入时再取一次案件
window.addEventListener('fund:bridge', open)
onBeforeUnmount(() => window.removeEventListener('fund:bridge', open))
</script>

<template>
  <workbench v-if="state === 'ready'" :id="caseId" embedded />

  <div v-else class="host-case">
    <template v-if="state === 'loading'">
      <a-spin size="large" />
      <span class="hint">正在打开案件…</span>
    </template>
    <template v-else-if="state === 'empty'">
      <a-empty description="尚未打开案件" />
      <span class="hint">请先在主程序中打开案件,这里直接显示该案件的资金流水研判</span>
    </template>
    <a-result v-else status="error" title="案件打开失败" :sub-title="error">
      <template #extra>
        <a-button type="primary" @click="open">重试</a-button>
      </template>
    </a-result>
  </div>
</template>

<style scoped>
.host-case {
  height: calc(100vh - 64px - 32px); /* 页头 64 + 内容区上下内边距 32 */
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 10px;
}
.hint { color: #a4b1bf; font-size: 13px; }
</style>
