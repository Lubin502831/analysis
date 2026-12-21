// 后端 API 封装:普通 JSON 请求 + SSE 流式请求
async function req(method, url, body, isForm) {
  const opts = { method }
  if (body && !isForm) {
    opts.headers = { 'Content-Type': 'application/json' }
    opts.body = JSON.stringify(body)
  } else if (body) {
    opts.body = body
  }
  const resp = await fetch(url, opts)
  const data = await resp.json().catch(() => ({}))
  if (!resp.ok || data.ok === false) {
    throw new Error(data.message || `请求失败(${resp.status})`)
  }
  return data.data
}

export const api = {
  // 案件
  createCase: (name, caseNo, note) => req('POST', '/api/cases', { name, case_no: caseNo, note }),
  // 宿主提供的案件:按宿主案件标识找到本案数据,没有则建立
  openCase: (info) => req('POST', '/api/cases/open', info),
  listCases: () => req('GET', '/api/cases'),
  getCase: (id) => req('GET', `/api/cases/${id}`),
  deleteCase: (id) => req('DELETE', `/api/cases/${id}`),
  upload: (caseId, files) => {
    const fd = new FormData()
    for (const f of files) fd.append('files', f)
    return req('POST', `/api/cases/${caseId}/upload`, fd, true)
  },
  listTxns: (id, params) =>
    req('GET', `/api/cases/${id}/transactions?${new URLSearchParams(params)}`),
  stats: (id) => req('GET', `/api/cases/${id}/stats`),
  filePreview: (caseId, fid) => req('GET', `/api/cases/${caseId}/files/${fid}/preview`),
  reparse: (caseId, fid) => req('POST', `/api/cases/${caseId}/files/${fid}/reparse`),
  txnContext: (caseId, tid) => req('GET', `/api/cases/${caseId}/txns/${tid}/context`),
  listChats: (id) => req('GET', `/api/cases/${id}/chats`),

  // 模型与设置
  models: () => req('GET', '/api/models'),
  settings: () => req('GET', '/api/settings'),
  saveSettings: (payload) => req('PUT', '/api/settings', payload),
  setFileOwner: (fileId, owner) => req('PUT', `/api/files/${fileId}`, { owner }),
  guessFileOwner: (fileId) => req('POST', `/api/files/${fileId}/guess-owner`),
  caseAccounts: (caseId) => req('GET', `/api/cases/${caseId}/accounts`),
  casePersons: (caseId) => req('GET', `/api/cases/${caseId}/persons`),
  entityNames: (caseId) => req('GET', `/api/cases/${caseId}/entity-names`),
  cleanRemovals: (caseId, kind, page, pageSize) =>
    req('GET', `/api/cases/${caseId}/clean-removals?${new URLSearchParams({ kind: String(kind), page: String(page), page_size: String(pageSize) })}`),
  setCardOwner: (caseId, account, owner) => req('POST', `/api/cases/${caseId}/card-owner`, { account, owner }),
}

/**
 * SSE 流式请求(POST),逐事件回调;signal 用于中止生成
 * handler: (event) => event = {type:'meta'|'delta'|'done'|'error', ...}
 */
export async function ssePost(url, body, handler, signal) {
  const resp = await fetch(url, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
    signal,
  })
  if (!resp.ok) {
    const data = await resp.json().catch(() => ({}))
    throw new Error(data.message || `请求失败(${resp.status})`)
  }
  await readSSE(resp, handler)
}

/** SSE 流式请求(GET) */
export async function sseGet(url, handler) {
  const resp = await fetch(url)
  if (!resp.ok) {
    const data = await resp.json().catch(() => ({}))
    throw new Error(data.message || `请求失败(${resp.status})`)
  }
  await readSSE(resp, handler)
}

async function readSSE(resp, handler) {
  const reader = resp.body.getReader()
  const decoder = new TextDecoder()
  let buf = ''
  for (;;) {
    const { done, value } = await reader.read()
    if (done) break
    buf += decoder.decode(value, { stream: true })
    let idx
    while ((idx = buf.indexOf('\n\n')) >= 0) {
      const chunk = buf.slice(0, idx)
      buf = buf.slice(idx + 2)
      for (const line of chunk.split('\n')) {
        if (line.startsWith('data: ')) {
          try {
            handler(JSON.parse(line.slice(6)))
          } catch { /* 忽略残缺帧 */ }
        }
      }
    }
  }
}

export const fmtAmt = (v) =>
  v == null ? '-' : Number(v).toLocaleString('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 2 })

export const fmtTime = (t) => (t ? String(t).replace('T', ' ').replace(/\+08:00$/, '').slice(0, 19) : '-')

/** 同源 WebSocket 地址 */
export const wsURL = (path) => {
  const proto = location.protocol === 'https:' ? 'wss:' : 'ws:'
  return proto + '//' + location.host + path
}

/**
 * 订阅解析任务进度(WebSocket,断线自动重连一次,历史事件回放)
 * onEvent: (ev) => ev = {stage, filename, done, total, percent, message}
 * 返回 close 函数
 */
export function watchTask(taskId, onEvent) {
  let closed = false
  let retried = false
  let ws
  const connect = () => {
    ws = new WebSocket(wsURL(`/api/ws/progress/${taskId}`))
    ws.onmessage = (m) => {
      try {
        const ev = JSON.parse(m.data)
        if (ev.stage === 'closed') {
          closed = true
          ws.close()
          return
        }
        onEvent(ev)
      } catch { /* 忽略残缺帧 */ }
    }
    ws.onclose = () => {
      if (!closed && !retried) {
        retried = true
        setTimeout(connect, 1000) // 重连后服务端会回放历史事件补齐进度
      }
    }
  }
  connect()
  return () => {
    closed = true
    ws?.close()
  }
}

/**
 * 嵌入桌面插件(SWT + JxBrowser)时,主程序在页面脚本执行前注入 window.fundBridge:
 *   fundBridge.collapse()   收起为悬浮球
 *   fundBridge.appReady()   页面已就绪,主程序据此撤掉加载遮罩
 *   fundBridge.hostCase()   主程序交给插件的案件(JSON 字符串 { id, name, number, note }),没有则返回 null
 * 普通浏览器访问时没有该对象,行为与原来一致。
 * 插件加载页面的地址带 ?embed=1,页面一加载就能确定是嵌入模式(桥接对象可能稍后才注入)。
 */
export const isEmbedded = () =>
  typeof window !== 'undefined' &&
  (new URLSearchParams(location.search).get('embed') === '1' || !!window.fundBridge)

/** 还没有流水数据时的提示:嵌入模式下流水由主程序经插件提供,页面上没有上传入口 */
export const noTxnHint = () => (isEmbedded() ? '主程序还没有提供这个案件的流水数据' : '请先上传流水数据')

/** 通知主程序页面已就绪;非嵌入环境无操作 */
export const notifyAppReady = () => {
  try { window.fundBridge?.appReady?.() } catch { /* 忽略 */ }
}

/**
 * 主程序通过插件交给页面的案件,形如 { id, name, number, note },id 是案件在主程序里的唯一标识。
 * 非嵌入环境、或主程序还没有交来案件时返回 null。
 */
export function hostCase() {
  try {
    const raw = window.fundBridge?.hostCase?.()
    if (!raw) return null
    const info = JSON.parse(raw)
    return info && info.id ? info : null
  } catch { /* 桥接不可用 */ return null }
}

/**
 * 下载类接口(导出报告 / 下载原件)。嵌入模式下 window.open 会弹出空白窗口,
 * 改用页内 <a download> 触发,由宿主弹出"另存为";浏览器模式保持 window.open。
 */
export function openDownload(url) {
  if (isEmbedded()) {
    const a = document.createElement('a')
    a.href = url
    a.download = ''
    a.style.display = 'none'
    document.body.appendChild(a)
    a.click()
    a.remove()
  } else {
    window.open(url, '_blank')
  }
}
