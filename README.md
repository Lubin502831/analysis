# 资金流水智能研判系统(Fund Analysis)

面向公安实战的流水解析与 AI 研判工具:**传入任意格式的账户流水文档 → 本地规则引擎解析 → Ollama 大模型(qwen3:8b)生成研判报告/智能问答**,全部数据本地处理,适合内网环境。

## 核心特性

- **任意流水可解析**:CSV / Excel(xlsx)/ PDF / TXT;UTF-8、GBK 自动识别;内置工农中建交等国有行、股份行、支付宝、微信常见表头关键词库;表头不规则时自动切换 **AI 兜底解析**(原文喂给本地大模型输出结构化 JSON)。
- **WebSocket 实时解析进度**:上传立即返回任务 ID,解析转入后台;规则解析、AI 兜底每一个批次、入库结果全程经 `/api/ws/progress/:taskId` 推送,前端进度条 + 阶段日志实时显示;断线重连自动回放历史进度。
- **公安实战指标引擎(Go 精确计算,AI 只做研判)**:
  - 快进快出(入账后 1 小时内约等额转出自动配对)
  - 分散转入集中转出 / 集中转入分散转出(涉诈归集、跑分特征)
  - 夜间交易(22:00–06:00)笔数与金额占比
  - 整数金额占比、贴近大额报告阈值的规避性金额(4.9 万+/9.9 万+ 等)
  - 交易对手 TOP 画像、集中度、同名互转
  - 涉赌/涉诈/虚拟币黑话词库命中(赌博、下分、USDT、跑分、码商…)
- **两种分析模式**:
  - **自主分析**:一键流式生成《资金交易研判报告》(六章节:概况/行为特征/可疑模式研判/对手分析/综合研判意见/下一步工作建议),自动落档,可导出 Markdown / HTML。
  - **智能问答**:多轮对话,基于统计指标 + 按问题检索的相关交易明细流式回答,不编造数字。
- **案件化管理**:SQLite 落库留痕,一个案件可传多份流水(多账户),原件留存。
- **可视化工作台**:统计卡片、月度收支、24 小时分布(夜间标红)、对手方排行(ECharts)。

## 技术栈

| 层 | 技术 |
|---|---|
| 后端 | Go 1.25 + Gin + SQLite(modernc.org/sqlite 纯 Go,无 CGO) |
| 解析 | excelize(Excel)/ ledongthuc/pdf(PDF 文本)/ x/text(GBK) |
| 前端 | Vue 3 + Vite + Ant Design Vue(深色)+ ECharts + marked |
| AI | Ollama `/api/chat` 流式,自动剥离 qwen3 思考过程;或 OpenAI 兼容 / Anthropic 兼容的云端接口 |

**构建产物为单二进制**(前端 go embed),双击即用,无任何外部依赖(除 Ollama)。

## 快速开始

### 1. 准备 Ollama 与模型

```bash
ollama serve                       # 默认 11434;本机若在其他端口,在 config.yaml 里改 ollama_url
ollama pull qwen3:8b               # 约 5.2GB(Q4_K_M)
```

### 2. 构建

```powershell
# Windows
.\build.ps1
```

```bash
# Linux / macOS / Git Bash
bash build.sh
```

构建要求:Go ≥ 1.22、Node ≥ 18。

### 3. 运行

```bash
./fund-analysis          # 或 Windows 双击 fund-analysis.exe
```

浏览器打开 `http://localhost:18080`(实际端口见 config.yaml)。

> 若 8080 等端口被 Windows 保留端口段拦截,修改 config.yaml 的 `listen`(默认已设 `:18080`)。

### 4. 使用流程

1. 首页「新建案件」→ 进入工作台;
2. 拖拽上传流水文件(支持多文件),查看解析结果(笔数/置信度/识别出的户主);
3. 「总览」看统计与图表 →「研判报告」一键自主分析 →「智能问答」追问细节 →「流水明细」核查;
4. 报告页导出 Markdown / HTML 入卷。

## 配置(config.yaml,与 exe 同目录)

```yaml
listen: ":18080"                      # HTTP 监听地址
db_path: "data/fund.db"               # SQLite 数据库
upload_dir: "data/uploads"            # 原件留存
ollama_url: "http://localhost:11434"  # Ollama 地址(页面右上角"模型设置"也可改)
model: "qwen3:8b"                     # 默认模型,页面可切换为本机已有模型
```

环境变量覆盖:`FUND_LISTEN` / `FUND_OLLAMA_URL` / `FUND_MODEL`。其中 `FUND_LISTEN` 只影响本次运行,在页面保存设置时不会写回 config.yaml。
用 `-H windowsgui` 编译的无控制台版本(桌面插件内置的就是这种)被直接双击时,会自动打开浏览器并弹出提示窗口,点「确定」即停止服务;设置环境变量 `FUND_OPEN_BROWSER=0` 可不自动打开浏览器。

也可以用云端模型:在页面「模型设置」里把「AI 服务商」切换为 **OpenAI 兼容接口**或 **Anthropic 兼容接口**,
填写接口地址、API Key 和模型名(保存在 config.yaml 的 `provider` / `api_base` / `api_key`)。
程序不预置任何云端接口的地址和模型;取不到模型列表时,模型名可以手动填写。

## 桌面插件(SWT + JxBrowser)

整个系统可以作为一个插件挂到 SWT 桌面宿主上:在宿主窗口里只占一个可拖动的**悬浮圆**,点击后功能页面**嵌在宿主窗口内部**、贴着悬浮圆展开(不是另开一个窗口),收起后页面状态保留。后端随插件启停,只监听本机。

插件只负责 AI 研判,**凡是数据都由主程序(宿主)提供**:主程序挂载插件后调用 `plugin.setTransactions(...)`
交出当前案件的流水、`plugin.setPersons(...)` 交出人员档案、`plugin.setCase(...)` 交出当前案件,
单击悬浮圆直接进入该案件的研判工作台;插件里没有案件列表,不能新建案件,也没有任何上传或录入数据的入口。

```powershell
cd plugin
.\build.ps1 -Lib <主程序的 lib 目录>             # 构建插件,不需要 Maven
.\demo.ps1 -Lib <主程序的 lib 目录> -Engine swt  # 运行演示宿主,无需 JxBrowser 许可
```

主程序接入的步骤、接口详解和排查见 [plugin/主程序接口文档.md](plugin/主程序接口文档.md);
插件的工作方式、数据目录、许可说明见 [plugin/README.md](plugin/README.md)。

## 目录结构

```
├── backend/                 # Go 后端
│   ├── main.go              # 入口(embed 前端)
│   ├── config.yaml
│   └── internal/
│       ├── api/             # Gin 路由:案件/上传/主程序提供流水与人员(host)/SSE分析/问答/导出/模型
│       ├── parser/          # 两级解析:表头关键词库规则解析 → AI 兜底
│       ├── analyzer/        # 实战统计引擎 + 三套 prompt
│       ├── llm/             # Ollama 客户端(SSE 透传、think 剥离)
│       └── store/           # SQLite(cases/files/transactions/chat_history)
├── frontend/                # Vue3 + antdv + ECharts
│   └── src/
│       ├── views/           # CaseList 案件管理 / Workbench 工作台 / HostCase 插件入口(宿主交来的案件)
│       ├── components/      # 上传/总览/报告/问答/明细
│       └── api/             # fetch + SSE 封装
├── build.ps1 / build.sh     # 一键构建
├── plugin/                  # 桌面插件(SWT + JxBrowser):悬浮圆 + 功能面板,见 plugin/README.md
├── Huiyicc/                 # 后端依赖的 SDK 代码副本(claudecode 模块里用到的 19 个包),见 Huiyicc/README.md
└── data/                    # 运行数据(git 忽略);data/test/ 有示例流水
```

## 开发模式

```bash
cd backend && go run .          # 后端 :18080(开发时不依赖前端 dist)
cd frontend && npm run dev      # 前端 :5173,/api 代理到 18080
```

## 注意事项

- 旧版 `.xls` 请先在 Excel 中另存为 `.xlsx`;扫描图片型 PDF 无法提取文本(无 OCR);
- AI 兜底解析大文件较慢(分批调用本地模型),且结果需人工核验;
- 研判报告所有数字均来自程序统计指标,模型被明确禁止自行计算,但最终结论仍需办案人员审核;
- 本系统输出仅供侦查参考,不作为定案依据。
