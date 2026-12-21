<script setup>
import { onMounted, reactive, ref, watch, nextTick } from 'vue'
import { message } from 'ant-design-vue'
import * as echarts from 'echarts'
import { api, fmtAmt, fmtTime, noTxnHint } from '../api'

const props = defineProps({ caseId: String, version: Number })
// 剔除明细分页视图:kind -> {list,total,page,loading}
const rmViews = reactive({})
function toggleDetail(kind) {
  if (!rmViews[kind]) rmViews[kind] = { list: [], page: 1, loading: false, open: false }
  const v = rmViews[kind]
  v.open = !v.open
  if (v.open && !v.list.length && !v.loading) {
    loadRemovals(kind, 1)
  }
}

async function loadRemovals(kind, page) {
  if (!rmViews[kind]) rmViews[kind] = { list: [], page: 1, loading: false }
  const v = rmViews[kind]
  v.loading = true
  v.page = page
  try {
    const d = await api.cleanRemovals(props.caseId, kind, page, 50)
    v.list = d.list || []
  } catch (e) {
    message.error(e.message)
  } finally {
    v.loading = false
  }
}
const stats = ref(null)
const loading = ref(false)
const chartEls = reactive({})

async function load() {
  loading.value = true
  try {
    stats.value = await api.stats(props.caseId)
    await nextTick()
    renderCharts()
  } catch (e) {
    message.error(e.message)
  } finally {
    loading.value = false
  }
}

const chartAxis = {
  axisLine: { lineStyle: { color: '#d9dfe8' } },
  axisLabel: { color: '#b0bdc9' },
  splitLine: { lineStyle: { color: '#eef1f6' } },
}

// initChart 安全初始化:容器未挂载(空案件 v-if 隐藏)时返回 null,重复进入时先释放旧实例
function initChart(el) {
  if (!el) return null
  echarts.getInstanceByDom(el)?.dispose()
  return echarts.init(el)
}

function renderCharts() {
  const s = stats.value
  if (!s || s.total_count === 0) return
  // 容器不存在说明当前不在总览视图或暂无数据,跳过绘制
  if (!chartEls.monthly || !chartEls.hourly || !chartEls.counter) return
  // 月度收支
  const monthly = initChart(chartEls.monthly)
  monthly.setOption({
    backgroundColor: 'transparent',
    tooltip: { trigger: 'axis' },
    legend: { data: ['收入', '支出'], textStyle: { color: '#b0bdc9' } },
    grid: { left: 70, right: 20, top: 34, bottom: 28 },
    xAxis: { type: 'category', data: s.monthly.map((m) => m.month), ...chartAxis },
    yAxis: { type: 'value', ...chartAxis },
    series: [
      { name: '收入', type: 'bar', itemStyle: { color: '#d47706' }, data: s.monthly.map((m) => m.in_amt) },
      { name: '支出', type: 'bar', itemStyle: { color: '#389e0d' }, data: s.monthly.map((m) => m.out_amt) },
    ],
  })
  // 24 小时分布
  const hourly = initChart(chartEls.hourly)
  hourly.setOption({
    backgroundColor: 'transparent',
    tooltip: { trigger: 'axis' },
    grid: { left: 50, right: 20, top: 20, bottom: 28 },
    xAxis: { type: 'category', data: [...Array(24).keys()].map((h) => `${h}时`), ...chartAxis },
    yAxis: { type: 'value', ...chartAxis },
    series: [{
      name: '笔数', type: 'bar',
      data: s.hourly.map((h) => (h.hour >= 22 || h.hour < 6 ? { value: h.count, itemStyle: { color: '#cf1322' } } : { value: h.count, itemStyle: { color: '#1677ff' } })),
    }],
    visualMap: { show: false },
  })
  // 对手方 TOP10
  const top = [...s.counterparts].slice(0, 10).reverse()
  const counter = initChart(chartEls.counter)
  counter.setOption({
    backgroundColor: 'transparent',
    tooltip: { trigger: 'axis', axisPointer: { type: 'shadow' } },
    legend: { data: ['转入', '转出'], textStyle: { color: '#b0bdc9' } },
    grid: { left: 120, right: 30, top: 34, bottom: 28 },
    xAxis: { type: 'value', ...chartAxis },
    yAxis: {
      type: 'category',
      data: top.map((c) => (c.name || '(未提供户名)').slice(0, 10)),
      axisLabel: { color: '#a4b1bf' },
    },
    series: [
      { name: '转入', type: 'bar', stack: 'x', itemStyle: { color: '#d47706' }, data: top.map((c) => c.in_amt) },
      { name: '转出', type: 'bar', stack: 'x', itemStyle: { color: '#389e0d' }, data: top.map((c) => c.out_amt) },
    ],
  })
}

onMounted(load)
watch(() => props.version, load)
</script>

<template>
  <a-spin :spinning="loading">
    <div v-if="stats && stats.total_count > 0">
      <!-- 统计卡片 -->
      <a-row :gutter="[12, 12]">
        <a-col :span="6"><a-card class="stat-card" size="small">
          <div class="stat-value in-text">￥{{ fmtAmt(stats.total_in) }}</div>
          <div class="stat-label">总收入 / {{ stats.in_count }} 笔</div>
        </a-card></a-col>
        <a-col :span="6"><a-card class="stat-card" size="small">
          <div class="stat-value out-text">￥{{ fmtAmt(stats.total_out) }}</div>
          <div class="stat-label">总支出 / {{ stats.out_count }} 笔</div>
        </a-card></a-col>
        <a-col :span="6"><a-card class="stat-card" size="small">
          <div class="stat-value" :style="{ color: stats.net >= 0 ? '#d47706' : '#cf1322' }">￥{{ fmtAmt(stats.net) }}</div>
          <div class="stat-label">净流入</div>
        </a-card></a-col>
        <a-col :span="6"><a-card class="stat-card" size="small">
          <div class="stat-value">{{ stats.total_count }}</div>
          <div class="stat-label">交易笔数 / {{ stats.days }} 天</div>
        </a-card></a-col>

        <a-col :span="6"><a-card class="stat-card" size="small">
          <div class="stat-value" :style="{ color: stats.night_count_ratio > 0.15 ? '#cf1322' : '#a4b1bf' }">
            {{ (stats.night_count_ratio * 100).toFixed(1) }}%
          </div>
          <div class="stat-label">夜间交易占比({{ stats.night_count }} 笔)</div>
        </a-card></a-col>
        <a-col :span="6"><a-card class="stat-card" size="small">
          <div class="stat-value" :style="{ color: stats.fast_flows.length ? '#cf1322' : '#a4b1bf' }">
            {{ stats.fast_flows.length }} 组
          </div>
          <div class="stat-label">快进快出 / 涉及 ￥{{ fmtAmt(stats.fast_flow_sum) }}</div>
        </a-card></a-col>
        <a-col :span="6"><a-card class="stat-card" size="small">
          <div class="stat-value">{{ stats.in_counter_n }} / {{ stats.out_counter_n }}</div>
          <div class="stat-label">收入/支出对手数</div>
        </a-card></a-col>
        <a-col :span="6"><a-card class="stat-card" size="small">
          <div class="stat-value" :style="{ color: stats.evade_txns.length ? '#cf1322' : '#a4b1bf' }">
            {{ stats.evade_txns.length }} 笔
          </div>
          <div class="stat-label">规避大额阈值金额</div>
        </a-card></a-col>
      </a-row>

      <!-- 数据清洗说明:展示剔除了哪些、原因 -->
      <a-card v-if="stats.clean_removals && stats.clean_removals.length" size="small" style="margin-top: 12px"
        title="数据清洗说明(已按配置剔除,未计入上述统计)">
        <div v-for="rm in stats.clean_removals" :key="rm.kind" style="margin-bottom: 10px">
          <div style="display: flex; align-items: center; gap: 10px; flex-wrap: wrap">
            <a-tag :color="{ref_dup:'purple', internal:'geekblue', hedge:'volcano', daily:'cyan'}[rm.kind] || 'default'">
              {{ {ref_dup:'换卡重复', internal:'内部互转', hedge:'对冲交易', daily:'生活消费'}[rm.kind] || rm.kind }}
            </a-tag>
            <span style="color: #243141; font-size: 13px">{{ rm.reason }}</span>
            <b style="color: #cf1322">剔除 {{ rm.count }} 笔 / ￥{{ Number(rm.amount.toFixed ? rm.amount.toFixed(2) : rm.amount).toLocaleString() }}</b>
          </div>
          <div style="margin-top: 6px">
            <a-button type="link" size="small" style="padding: 0" @click="toggleDetail(rm.kind)">
              {{ rmViews[rm.kind]?.open ? '▲ 收起明细' : `▼ 查看被剔除的全部交易(共 ${rm.count} 笔,分页)` }}
            </a-button>
            <div v-show="rmViews[rm.kind]?.open" style="margin-top: 8px">
              <a-table
                size="small" :loading="rmViews[rm.kind]?.loading"
                :data-source="rmViews[rm.kind]?.list || []" row-key="id"
                :pagination="{
                  current: rmViews[rm.kind]?.page || 1,
                  pageSize: 50,
                  total: rm.count,
                  showQuickJumper: rm.count > 500,
                  onChange: (p) => loadRemovals(rm.kind, p),
                }"
                :columns="[
                  { title: '交易时间', dataIndex: 'trade_time', width: 150, customRender: ({ text }) => fmtTime(text) },
                  { title: '方向', dataIndex: 'direction', width: 70 },
                  { title: '金额', dataIndex: 'amount', width: 120, align: 'right' },
                  { title: '本方卡号', dataIndex: 'own_account', width: 150 },
                  { title: '对方', dataIndex: 'counter_name', width: 110 },
                  { title: '摘要', dataIndex: 'summary' },
                ]"
              >
                <template #bodyCell="{ column, record }">
                  <template v-if="column.dataIndex === 'direction'">
                    <a-tag :color="record.direction === 'in' ? 'gold' : 'green'">
                      {{ record.direction === 'in' ? '收入' : '支出' }}
                    </a-tag>
                  </template>
                  <template v-else-if="column.dataIndex === 'amount'">
                    <span :style="{ color: record.direction === 'in' ? '#d46b08' : '#1e7e32', fontWeight: 600 }">
                      {{ fmtAmt(record.amount) }}
                    </span>
                  </template>
                </template>
              </a-table>
            </div>
          </div>
        </div>
      </a-card>

      <!-- 可疑特征标记 -->
      <a-card size="small" style="margin-top: 12px" title="可疑特征命中">
        <template #extra>
          <span style="color: #b0bdc9; font-size: 12px">账户主体:{{ stats.owner || '未识别' }}</span>
        </template>
        <div style="display: flex; flex-wrap: wrap; gap: 8px">
          <a-tag v-if="stats.scatter_in" color="red">⚠ 分散转入集中转出</a-tag>
          <a-tag v-if="stats.concentrate_out" color="red">⚠ 集中转入分散转出</a-tag>
          <a-tag v-if="stats.fast_flows.length" color="red">⚠ 快进快出 {{ stats.fast_flows.length }} 组</a-tag>
          <a-tag v-if="stats.night_count_ratio > 0.15" color="orange">⚠ 夜间交易占比 {{ (stats.night_count_ratio * 100).toFixed(1) }}%</a-tag>
          <a-tag v-if="stats.evade_txns.length" color="orange">⚠ 规避大额阈值 {{ stats.evade_txns.length }} 笔</a-tag>
          <a-tag v-if="stats.round_ratio > 0.7" color="orange">⚠ 整数金额占比 {{ (stats.round_ratio * 100).toFixed(1) }}%</a-tag>
          <a-tag v-if="stats.same_name_txns && stats.same_name_txns.length" color="purple">同名互转 {{ stats.same_name_txns.length }} 笔</a-tag>
          <a-tag v-for="h in stats.keyword_hits.slice(0, 12)" :key="h.keyword" color="volcano">
            {{ h.keyword }} ×{{ h.count }}
          </a-tag>
          <a-tag v-if="!stats.scatter_in && !stats.concentrate_out && !stats.fast_flows.length && !stats.keyword_hits.length" color="default">
            未命中典型可疑特征
          </a-tag>
        </div>
      </a-card>

      <!-- 图表 -->
      <a-row :gutter="12" style="margin-top: 12px">
        <a-col :span="12">
          <a-card size="small" title="月度收支">
            <div :ref="(el) => (chartEls.monthly = el)" :style="{ width: '100%', height: '300px' }"></div>
          </a-card>
        </a-col>
        <a-col :span="12">
          <a-card size="small" title="24 小时交易分布(红色为夜间时段)">
            <div :ref="(el) => (chartEls.hourly = el)" :style="{ width: '100%', height: '300px' }"></div>
          </a-card>
        </a-col>
      </a-row>
      <a-card size="small" title="交易对手 TOP10(按总金额)" style="margin-top: 12px">
        <div :ref="(el) => (chartEls.counter = el)" :style="{ width: '100%', height: Math.max(220, stats.counterparts.length * 30) + 'px' }"></div>
      </a-card>

      <!-- 快进快出明细 -->
      <a-card v-if="stats.fast_flows.length" size="small" style="margin-top: 12px" title="快进快出配对明细">
        <a-table :data-source="stats.fast_flows" row-key="index" size="small" :pagination="{ pageSize: 8 }"
          :columns="[
            { title: '入账时间', dataIndex: ['in', 'time'], width: 170 },
            { title: '入账金额', dataIndex: ['in', 'amount'], customRender: ({ text }) => '￥' + fmtAmt(text) },
            { title: '转出时间', dataIndex: ['out', 'time'], width: 170 },
            { title: '转出金额', dataIndex: ['out', 'amount'], customRender: ({ text }) => '￥' + fmtAmt(text) },
            { title: '间隔(分)', dataIndex: 'gap_minutes', customRender: ({ text }) => Math.round(text) },
            { title: '对手', dataIndex: ['out', 'counter'] },
          ]" />
      </a-card>
    </div>
    <a-empty v-else :description="noTxnHint()" style="padding: 60px 0" />
  </a-spin>
</template>
