<script setup>
// 嵌入桌面插件时的「流水来源」:流水由主程序经插件交给研判服务,页面上只读展示,没有上传入口。
// 非嵌入模式仍使用 UploadPanel(上传文件 → 解析入库)
import { computed } from 'vue'
import { DatabaseOutlined } from '@ant-design/icons-vue'
import { fmtTime } from '../api'

const props = defineProps({ caseId: String, files: { type: Array, default: () => [] } })

// 主程序提供的流水:同一户名归成一个来源,相当于非嵌入模式下的一个文件
const rows = computed(() => props.files.map((f) => ({
  id: f.id,
  name: f.filename,
  owner: f.owner,
  count: f.count || 0,
  range: f.time_range || '—',
  providedAt: fmtTime(f.created_at).slice(0, 16),
  fromHost: f.method === 'host',
  method: f.method === 'ai' ? 'AI兜底' : '规则解析',
  kind: f.kind,
})))
const total = computed(() => rows.value.reduce((sum, r) => sum + r.count, 0))
</script>

<template>
  <div>
    <div class="hs-head">
      <span>{{ rows.length }} 个来源 · {{ total.toLocaleString() }} 笔</span>
      <span class="hs-tip">流水由主程序提供,主程序更新后这里自动跟着更新</span>
    </div>

    <a-empty v-if="!rows.length" description="主程序还没有提供这个案件的流水数据" style="padding: 60px 0">
      <template #image><database-outlined style="font-size: 48px; color: #c6d0dc" /></template>
    </a-empty>

    <div v-else class="hs-list">
      <div v-for="r in rows" :key="r.id" class="hs-row">
        <a-tag v-if="r.fromHost" color="geekblue" style="margin: 0">主程序提供</a-tag>
        <a-tag v-else :color="r.kind === 'person' ? 'purple' : r.method === 'AI兜底' ? 'orange' : 'cyan'" style="margin: 0">
          {{ r.kind === 'person' ? '人员信息' : r.method }}
        </a-tag>
        <span class="hs-name" :title="r.name">{{ r.name }}</span>
        <span class="hs-count">{{ r.count.toLocaleString() }} 笔</span>
        <span class="hs-k">覆盖时间</span>
        <span class="hs-range">{{ r.range }}</span>
        <span style="flex: 1"></span>
        <span class="hs-time">{{ r.providedAt }}</span>
      </div>
    </div>
  </div>
</template>

<style scoped>
.hs-head { display: flex; align-items: baseline; gap: 12px; font-size: 13px; color: #242b3a; margin-bottom: 10px; }
.hs-tip { color: #b0bdc9; font-size: 12px; }
.hs-row {
  display: flex; align-items: center; gap: 10px;
  padding: 9px 12px; border: 1px solid #e5e9f0; border-radius: 8px; margin-bottom: 8px;
  font-size: 13px; background: #fff;
}
.hs-name { color: #242b3a; font-weight: 500; max-width: 260px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.hs-count { color: #1668dc; font-weight: 600; font-variant-numeric: tabular-nums; }
.hs-k { color: #b0bdc9; }
.hs-range, .hs-time { color: #5b6878; font-variant-numeric: tabular-nums; }
.hs-time { color: #a4b1bf; font-size: 12px; }
</style>
