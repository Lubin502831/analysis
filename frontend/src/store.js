import { reactive } from 'vue'
import { api } from './api'

// 全局设置(轻量单例,App/Workbench 共享)
export const settings = reactive({
  ollamaUrl: '',
  model: '',
  fastFlowMinutes: 60,
  directQueryMode: true,
  groupFilesByOwner: false,
  dedupeByRef: false,
  mergeInternal: false,
  excludeHedge: false,
  excludeDaily: false,
})

export async function loadSettings() {
  try {
    const d = await api.settings()
    settings.ollamaUrl = d.ollama_url
    settings.model = d.model
    settings.fastFlowMinutes = d.fast_flow_minutes || 60
    settings.directQueryMode = !!d.direct_query_mode
    settings.groupFilesByOwner = !!d.group_files_by_owner
    settings.dedupeByRef = !!d.dedupe_by_ref
    settings.mergeInternal = !!d.merge_internal
    settings.excludeHedge = !!d.exclude_hedge
    settings.excludeDaily = !!d.exclude_daily
  } catch { /* 后端未就绪时用默认值 */ }
}
