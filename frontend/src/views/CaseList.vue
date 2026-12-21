<script setup>
import { onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { message, Modal } from 'ant-design-vue'
import { api, fmtTime } from '../api'

const router = useRouter()
const cases = ref([])
const loading = ref(false)
const modalOpen = ref(false)
const form = reactive({ name: '', caseNo: '', note: '' })
const creating = ref(false)

async function load() {
  loading.value = true
  try {
    cases.value = (await api.listCases()) || []
  } catch (e) {
    message.error(e.message)
  } finally {
    loading.value = false
  }
}

async function create() {
  if (!form.name.trim()) return message.warning('请输入案件名称')
  creating.value = true
  try {
    const d = await api.createCase(form.name, form.caseNo, form.note)
    modalOpen.value = false
    form.name = form.caseNo = form.note = ''
    router.push(`/case/${d.id}`)
  } catch (e) {
    message.error(e.message)
  } finally {
    creating.value = false
  }
}

function remove(rec) {
  Modal.confirm({
    title: '删除案件',
    content: `确定删除案件「${rec.name}」?其下流水、报告、问答记录将一并删除。`,
    okType: 'danger',
    okText: '删除',
    cancelText: '取消',
    async onOk() {
      await api.deleteCase(rec.id)
      message.success('已删除')
      load()
    },
  })
}

onMounted(load)

const cols = [
  { title: '案件编号', dataIndex: 'case_no', width: 140 },
  { title: '案件名称', dataIndex: 'name' },
  { title: '流水笔数', dataIndex: 'txn_count', width: 150, sorter: (a, b) => a.txn_count - b.txn_count },
  { title: '研判报告', dataIndex: 'report_md', width: 100 },
  { title: '创建时间', dataIndex: 'created_at', width: 170 },
  { title: '操作', key: 'op', width: 300 },
]
</script>

<template>
  <div>
    <div style="display: flex; align-items: center; margin-bottom: 14px">
      <h3 style="margin: 0">案件管理</h3>
      <span style="flex: 1"></span>
      <a-button type="primary" @click="modalOpen = true">＋ 新建案件</a-button>
    </div>

    <a-table
      :columns="cols"
      :data-source="cases"
      :loading="loading"
      row-key="id"
      :pagination="false"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'op'">
          <a-button type="link" size="small" @click="router.push(`/case/${record.id}`)">进入工作台</a-button>
          <a-button type="link" size="small" danger @click="remove(record)">删除</a-button>
        </template>
        <template v-else-if="column.dataIndex === 'report_md'">
          <a-tag :color="record.report_md ? 'green' : 'default'">
            {{ record.report_md ? '已生成' : '未生成' }}
          </a-tag>
        </template>
        <template v-else-if="column.dataIndex === 'txn_count'">
          <span style="font-weight: 600">{{ record.txn_count }}</span>
        </template>
        <template v-else-if="column.dataIndex === 'created_at'">
          <span>{{ fmtTime(record.created_at) }}</span>
        </template>
      </template>
      <template #emptyText>
        <a-empty description="暂无案件,点击右上角「新建案件」开始" />
      </template>
    </a-table>

    <a-modal v-model:open="modalOpen" title="新建案件" @ok="create" :confirm-loading="creating" ok-text="创建" cancel-text="取消">
      <a-form layout="vertical" style="margin-top: 12px">
        <a-form-item label="案件名称" required>
          <a-input v-model:value="form.name" placeholder="如:2024-0311 涉赌资金专案" @pressEnter="create" />
        </a-form-item>
        <a-form-item label="案件编号">
          <a-input v-model:value="form.caseNo" placeholder="选填" />
        </a-form-item>
        <a-form-item label="备注">
          <a-textarea v-model:value="form.note" :rows="2" placeholder="选填" />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>
