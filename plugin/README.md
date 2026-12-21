# 桌面插件(SWT + JxBrowser)

把「资金流水智能研判系统」整体(Go 后端 + Vue 前端)做成 **SWT 桌面宿主可加载的插件**:
在宿主窗口里只占一个可拖动的**悬浮圆**,点击后功能页面**嵌在宿主窗口内部**展开,收起后页面状态保留。

插件只负责 AI 研判,**凡是数据都由主程序(宿主)提供**:主程序打开案件后把案件
(`setCase` / `openCase`)和这个案件的流水(`setTransactions`)、人员(`setPersons`)交给插件,单击悬浮圆直接进入该案件的研判工作台。
插件里没有案件列表,不能新建、删除案件,也没有任何上传或录入数据的入口。

主程序接入的完整步骤、接口详解和排查见 **[主程序接口文档.md](主程序接口文档.md)**。

宿主只需要两样东西:SWT 和 JxBrowser(8.x)。插件不依赖宿主的其他任何类。

```
宿主 SWT 窗口
 ├─ 宿主自己的内容(布局与控件位置不受插件影响)
 └─ 悬浮圆(FloatingBall)          ← 插件在宿主里的全部占位,是宿主窗口内部的子窗口
      单击 / 拖动 / 右键菜单
      └─ 功能面板(FunctionPanel)  ← 点击悬浮圆后在宿主窗口内部展开,贴着悬浮球,没有标题栏
           └─ BrowserView(JxBrowser) ← 加载 http://127.0.0.1:<随机端口>
                                         ↑
                                Go 后端(随插件启停的本地进程)
```

## 快速体验

构建需要:JDK 21、Go ≥ 1.22、Node ≥ 18(与主项目相同),不需要 Maven。

```powershell
# 1. 构建:--lib 指向 JxBrowser 与 SWT 的 jar 所在目录(可直接用宿主安装目录的 lib,只读取不复制)
cd plugin
.\build.ps1 -Lib D:\<主程序目录>\lib

# 2. 运行演示宿主(一个普通 SWT 窗口 + 插件),不依赖 JxBrowser 许可
.\demo.ps1 -Lib D:\<主程序目录>\lib -Engine swt

# 3. 自动验证(可选):-Check 不动鼠标键盘;-Auto 用真实的鼠标键盘走完整流程,约两分钟
.\demo.ps1 -Lib D:\<主程序目录>\lib -Engine swt -Check -Shots "$env:TEMP\fund-shots"
.\demo.ps1 -Lib D:\<主程序目录>\lib -Engine swt -Auto
```

Git Bash 下用 `bash build.sh --lib <目录>` 和 `bash demo.sh --lib <目录> --engine=swt [--check|--auto|--drag]`。

演示窗口右下角就是悬浮圆(墨色圆面、白色外环和「AI」字标):单击展开,拖动移动,悬停时亮起一圈薄荷色细环,右键有菜单。
功能页面在**宿主窗口内部**、贴着悬浮圆展开,
没有标题栏,不是另开一个窗口。展开期间悬浮圆仍然显示:再点一次悬浮圆,或点页面右上角的「收起」,
就收回悬浮圆,页面状态保留。宿主窗口移动、缩放、最小化时,悬浮圆和页面都跟着走。

演示启动时已经把第一个案件和它的样例流水、样例人员交给了插件(模拟主程序里打开着案件),所以**单击悬浮圆直接进入的就是这个案件的研判页面**,
页面顶部的「流水 N 笔」就是交过去的笔数,没有案件管理和上传文件这两步。窗口底部的「主程序的案件」下拉框和两个按钮
模拟主程序交案件、交流水和人员的调用:
「交给插件 (setCase)」只设置当前案件,「交给插件并展开 (openCase)」设置并展开;选「未打开案件」等于收回案件,
此时页面提示先在主程序里打开案件。

`-Check` / `--check` 会自动验证一遍并把每步结果打印出来(只调用插件接口,不动鼠标键盘);
`-Auto` / `--auto` 在此基础上用真实的鼠标键盘事件操作(拖动悬浮圆、右键菜单、单击展开、点击页面里的按钮、
在输入框里打字并按 Esc、弹出文件对话框和消息框),宿主切换案件、追加和清空流水与人员的操作两者都会验证;
最后在焦点位于页面时按 Alt+F4
(嵌入模式下关闭演示窗口,验证宿主关闭时插件和后端随之退出;独立窗口模式下只收起面板)。
**`-Auto` 运行期间会接管鼠标键盘约两分钟,期间请不要操作电脑。**
`-Floating` / `--floating` 改用下文的「独立窗口模式」。

`-Drag` / `--drag` 只测拖动悬浮圆的流畅度,不动鼠标键盘:打印窗口位置更新频率、挪动请求最长等待、停手后的追平时间
和屏幕上的拖影,测完退出。加上 `-HeavyHost` / `--heavy-host` 模拟界面很重的主程序(内容区每画一遍要 20ms),
再加 `-PlainBall` / `--plain-ball` 关掉悬浮圆的分层窗口,就能看出分层窗口前后的差别(见下文「悬浮圆」)。

构建产物在 `plugin/dist/`:

| 文件 | 说明 |
|---|---|
| `fund-analysis-plugin.jar` | 插件本体,内置后端程序和默认配置 |
| `config.yaml` | 配置模板,与 jar 内置的一致 |
| `fund-analysis-plugin.new.jar` | 只在正式包被占用、没能替换时出现(见下) |

`demo.ps1` / `demo.sh` 运行的是 jar 的**临时副本**,所以演示开着也能随时重新构建,重启演示就是新版本。
只有主程序(或旧方式启动的演示)打开着 `dist\fund-analysis-plugin.jar` 时才替换不了它,这时构建会把新包写到
`fund-analysis-plugin.new.jar`,演示脚本自动运行更新的那一个;关闭占用它的程序后重新构建,即写回原文件名。

编译的中间产物在 `plugin/build/`,可以随时删除。

## 宿主接入

接入主程序的完整步骤、接口详解和排查见 **[主程序接口文档.md](主程序接口文档.md)**,下面是摘要。

### 方式一:复用宿主已授权的 JxBrowser 引擎(推荐)

与宿主共用 Chromium 进程和许可,插件不需要自己的密钥:

```java
import com.fundanalysis.plugin.FundAnalysisPlugin;
import com.fundanalysis.plugin.PluginOptions;

// 在宿主 SWT Display 存活期间调用
FundAnalysisPlugin plugin = FundAnalysisPlugin.attach(
        shell,                                                   // 宿主主窗口
        PluginOptions.builder()
                .engine(engine)                                  // 宿主已有的 JxBrowser Engine
                .build());

// 宿主退出时
plugin.dispose();
```

### 方式二:自建引擎

```java
FundAnalysisPlugin plugin = FundAnalysisPlugin.attach(shell);
```

自建引擎需要 JxBrowser 许可密钥:`PluginOptions.builder().licenseKey(...)`,
或环境变量 `FUND_JXBROWSER_LICENSE` / 系统属性 `fundanalysis.license`。
没有许可时功能面板会显示错误和「重试」按钮。

### 把案件、流水和人员交给插件

案件、流水、人员这些数据都由主程序(宿主)管理,插件只负责研判。主程序打开(或切换)案件时把它和这个案件的流水、人员交给插件——
每个调用时机对应的插件表现见接口文档第 5 节:

```java
import com.fundanalysis.plugin.FundAnalysisPlugin;
import com.fundanalysis.plugin.FundAnalysisPlugin.PersonInfo;
import com.fundanalysis.plugin.FundAnalysisPlugin.TransactionInfo;
import java.math.BigDecimal;
import java.time.LocalDateTime;

// id 是案件在主程序里的唯一标识(必填);名称、编号、备注可选
FundAnalysisPlugin.CaseInfo caseInfo = new FundAnalysisPlugin.CaseInfo(
        "AJ-2024-0311",            // 主程序里的案件标识
        "2024-0311 涉赌资金专案",   // 名称
        "A440100031100000001",    // 编号
        "");                      // 备注

// 这个案件的流水:从主程序自己的数据库里查出来,逐笔转成 TransactionInfo(时间、方向、金额必填)
Iterable<TransactionInfo> rows = loadTransactions("AJ-2024-0311");
// 这个案件的人员:逐人转成 PersonInfo(姓名必填,证照号码和各项属性按有的交)
Iterable<PersonInfo> persons = loadPersons("AJ-2024-0311");

plugin.setPersons(caseInfo.id(), persons);       // 交出这个案件的全部人员(异步)
plugin.setTransactions(caseInfo.id(), rows);     // 交出这个案件的全部流水(异步):数据先交完,页面打开时就是完整的
plugin.setCase(caseInfo);   // 设为当前案件:已展开时页面换成这个案件,收起时下次展开生效
plugin.openCase(caseInfo);  // 设为当前案件并展开功能页面
plugin.setCase(null);       // 主程序关闭了案件:页面显示「尚未打开案件」
```

- 挂载插件后就调用一次 `setPersons`、`setTransactions` + `setCase`:之后用户单击悬浮圆,直接进入的就是这个案件。
- 流水和人员都可以追加(`addTransactions` / `addPersons`)和清空(`clearTransactions` / `clearPersons`);
  案件里的数据有增删时调用对应的那个,展开中的页面会自动刷新。
  主程序还没交数据时,页面分别提示「主程序还没有提供这个案件的流水数据」「主程序还没有提供这个案件的人员信息」。
- 同一户名的流水在页面上归成同一个「流水来源」(只读)。人员的姓名和流水里的户名相同时,
  页面自动关联出“名下卡”和“对手交易”。页面里没有任何上传或录入数据的入口。
- 功能页面就是交来的那个案件的研判工作台(总览、人员档案、流水明细、流水来源、智能问答、报告),页面里**没有案件列表,
  也不能新建、删除案件**;主程序没交案件时页面提示「尚未打开案件,请先在主程序中打开案件」。
- 每个主程序案件标识对应插件数据里的一条案件记录:第一次交来时自动建立,以后再交来同一个标识就是同一个案件,
  之前交来的流水、人员和问答记录都还在。名称、编号、备注每次打开时按主程序给的同步。
- 这几个方法都可以从任意线程调用。当前案件用 `getCase()` 读取。

### 接入要点

- 把 `fund-analysis-plugin.jar` 加入宿主 classpath,宿主自身需有
  `jxbrowser`、`jxbrowser-swt`、`jxbrowser-win64`、`org.eclipse.swt.win32.win32.x86_64` 这几个 jar
  (插件按 **JxBrowser 8.18.3 + SWT 3.128.0 + JDK 21** 编译)。
- 悬浮圆和功能面板是宿主窗口**内部**的子窗口:不占用宿主的布局,宿主的布局器也找不到它们,
  所以挂载插件前后宿主自己的控件位置不会变;宿主用 `getChildren()` 遍历控件时不会碰到它们。
- 插件只关闭自己创建的 Browser,不会关闭宿主共享的 Engine。
- 公开方法可从任意线程调用,内部自动切到 SWT UI 线程;`dispose()` 从非 UI 线程调用会阻塞到 UI 线程处理完。
- 宿主主窗口关闭时插件自动释放;也可以右键悬浮圆选「退出插件」。
- 键盘焦点在页面里时按 Alt+F4,关闭的是宿主窗口(嵌入模式下面板不是独立的顶层窗口),和宿主其他控件获得焦点时一样。
- 嵌入依赖 SWT 的内部接口(`org.eclipse.swt.internal.win32.OS`,仅 Windows)。宿主升级 SWT 后请重新编译并跑一遍
  `-Auto`;万一接口不可用,插件会自动退回下文的「独立窗口模式」,并在 `logs/plugin.log` 里说明。

### API

| 方法 | 说明 |
|---|---|
| `attach(Shell[, PluginOptions])` | 挂载插件并显示悬浮圆 |
| `expand()` / `collapse()` / `toggle()` | 展开、收起、切换 |
| `isExpanded()` | 功能页面是否展开 |
| `isBallVisible()` / `setBallVisible(boolean)` | 悬浮圆的可见性。展开期间悬浮圆同样显示(再点一次即收起);隐藏后只能通过页面里的「收起」按钮或 `collapse()` 收起 |
| `setCase(CaseInfo)` | 把宿主里的案件设为当前案件;传 `null` 表示宿主当前没有打开的案件 |
| `openCase(CaseInfo)` | 设为当前案件并展开功能页面 |
| `getCase()` | 宿主当前交来的案件,没有则返回 `null` |
| `setTransactions(String caseId, Iterable<TransactionInfo>)` | 交出某个案件的全部流水,**替换**宿主先前交给这个案件的流水;异步,完成时得到案件里的流水总笔数 |
| `addTransactions(String caseId, Iterable<TransactionInfo>)` | 往某个案件里**追加**流水(不去重) |
| `clearTransactions(String caseId)` | 清掉宿主交给某个案件的全部流水 |
| `setPersons(String caseId, Iterable<PersonInfo>)` | 交出某个案件的全部人员档案,**替换**宿主先前交给这个案件的人员;异步,完成时得到案件里的人员总数 |
| `addPersons(String caseId, Iterable<PersonInfo>)` | 往某个案件里**追加**人员(同一个人分几次交的并到一起) |
| `clearPersons(String caseId)` | 清掉宿主交给某个案件的全部人员 |
| `getBaseUrl()` | 当前后端地址(如 `http://127.0.0.1:52341`),未运行返回 null |
| `addListener(Listener)` | 状态回调:就绪 / 收起 / 出错 |
| `dispose()` | 释放插件:关闭窗口、停止后端 |

## 工作方式

### 悬浮圆与功能面板

悬浮圆和功能面板都**嵌在宿主窗口内部**:它们是宿主窗口的子窗口,盖在宿主内容之上,
随宿主移动、被宿主的边界裁剪、和宿主一起最小化与截屏;不会跑到别的窗口前面,任务栏里也不会多出窗口。

实现上不改动宿主的窗口结构:插件先在宿主客户区里创建一个 SWT 不认识的「垫片」窗口,
再把悬浮圆、功能面板分别挂到各自的垫片下。SWT 的布局器靠枚举子窗口来查找子控件,
查不到的窗口不会碰,所以宿主的布局和控件位置不受任何影响。

- **悬浮圆**:限制在宿主客户区内,可拖动。单击展开 / 收起,右键菜单可以打开或退出插件。
  展开期间仍然显示,并且始终压在面板之上,所以随时可以再点一次收起。
  外观是墨色圆面、白色外环和「AI」字标(A 白、I 薄荷绿),悬停亮起一圈薄荷色细环,按下时圆面变暗、字标微微下沉;
  图形按 4×4 超采样逐像素画成,不依赖字体,任何缩放比例下都是干净的边缘。
- **拖动不卡宿主**:悬浮圆的窗口是分层窗口(`WS_EX_LAYERED`),由系统单独合成。普通子窗口每挪一步都会让
  底下的宿主内容露出来一块,宿主必须在界面线程上重绘这一块——宿主内容越重(大画布、图谱),悬浮圆就跟得越慢;
  分层窗口挪动时不露出底下的内容,宿主不用为它重绘,宿主再重也与拖动无关。
  用 `--heavy-host`(界面每画一遍 20ms 的模拟宿主)实测:普通窗口每秒只挪 41 次、停手后要 0.6 秒才追上鼠标;
  分层窗口每秒 90 次左右、停手即到位、屏幕上看不到拖影。
  个别宿主环境与分层子窗口冲突时用 `layeredBall(false)` 关掉(悬浮圆退回普通子窗口)。
- **功能面板**:没有标题栏和窗口边框。首选大小 1280×860(按显示缩放换算),放不进宿主客户区时缩小;
  贴着悬浮圆排布——悬浮圆在右半边就靠右、在左半边就靠左,在下半边就排在它上方、在上半边就排在它下方,
  悬浮圆旁边腾不出空间时由悬浮圆压在面板上。拖动悬浮圆、缩放宿主窗口时面板跟着重新排布。
- **收起只是隐藏**:面板窗口不销毁,再次展开时当前案件、问答上下文都还在,不会重新加载页面。
- **层级**:嵌入的窗口与宿主自己的控件是同级窗口,宿主后来创建或抬升的控件会插到它们上面。
  插件每 200ms 检查一次并纠正,保证悬浮圆和面板始终盖在宿主内容之上。
- **键盘**:点击悬浮圆展开时,键盘焦点进入页面。页面里的 Esc、Tab、方向键等都交给网页自己处理
  (例如 Esc 关闭页面里弹出的对话框),不会被当成关闭面板的指令;面板窗口本身拒绝一切关闭请求,
  外部发来的关闭请求只会让面板收起。
- **跨显示器**:宿主被拖到另一台显示器上后,插件会补发一次窗口移动,让 JxBrowser 得以感知显示器切换、
  按新的缩放比例渲染(宿主整体移动时,嵌入的窗口相对宿主没动,收不到这类事件)。

### 独立窗口模式(备用)

设置 `embedInHost(false)`(或系统属性 `fundanalysis.embedInHost=false`、环境变量 `FUND_ANALYSIS_EMBED_IN_HOST=0`)
后,悬浮圆和功能面板改为贴着宿主移动的无边框独立窗口;非 Windows 系统,或 SWT 内部接口不可用时,
插件也会自动退回这种模式(日志里会说明)。排布、拖动、收起 / 展开与嵌入模式一致,区别在于窗口不属于宿主:

- 宿主最小化时,悬浮圆和面板被系统隐藏;宿主移动、还原时由插件让它们跟过去(最小化期间收起或展开同样有效)。
- 键盘焦点进入页面时面板窗口会被系统提到最前,插件随即把悬浮圆重新压回面板之上。
- 面板是独立的顶层窗口:焦点在页面里按 Alt+F4 落在面板上,只收起面板,不关闭宿主。

### 案件、流水和人员由宿主提供

插件不提供案件管理,也没有任何上传或录入数据的入口:宿主交来哪个案件、哪些流水和人员,功能页面就显示哪些。

- 插件加载的页面地址带 `?embed=1`,页面据此知道自己是嵌在插件里的:入口直接是「当前案件的研判工作台」,
  没有案件列表、新建案件、返回按钮和上传面板。
- 页面加载后通过 `window.fundBridge.hostCase()` 取宿主交来的案件(没有则显示提示),
  再调用后端的 `POST /api/cases/open`:按宿主案件标识找到对应的案件数据,第一次见到这个标识时自动建立。
- 宿主调用 `setCase` / `openCase` 切换案件时,页面重新加载并显示「正在打开案件…」;
  切到别的案件再切回来,各自的流水、人员和问答记录都还在。后端意外退出重启后仍是同一个案件。
  交来一模一样的案件不会让页面重新加载。
- 宿主调用 `setTransactions` / `addTransactions` / `clearTransactions` 时,插件在后台线程里把流水分批
  (每批 2000 笔)交给后端的 `POST /api/host/transactions`、`POST /api/host/transactions/clear`,
  不经过页面,也不占用宿主的界面线程。流水按本方户名归到各自的来源下,在页面的「流水来源」里只读展示;
  入库的就是当前案件且页面正展开时,面板显示「正在接收主程序提供的流水… 已接收 N 笔」,入库完成后页面自动刷新。
- 人员同理:`setPersons` / `addPersons` / `clearPersons` 交给后端的 `POST /api/host/persons`、`POST /api/host/persons/clear`,
  在页面的「人员档案」里按人展示,并自动和流水关联(名下卡、对手交易);智能问答里也能查人员。
  主程序提供的人员单独存放,替换、清空只动这一部分,不会动到独立运行版上传人员信息表得来的档案。
- 用浏览器直接访问后端(`http://127.0.0.1:<端口>/`,不带 `embed=1`)时还是原来的独立运行版界面
  (案件管理 + 上传文件);插件里只会出现宿主交来的案件、流水和人员。

### 后端

Go 后端作为本地进程随插件启停,原有代码几乎不变:

- **按需启动**:第一次展开或宿主第一次交数据时才启动;只监听 `127.0.0.1` 的随机端口,不对外暴露。
- **跟随宿主退出**:插件通过环境变量 `FUND_EXIT_ON_STDIN_CLOSE=1` 启动后端,关闭写端(stdin)后端即优雅退出。
  宿主进程异常退出时管道被系统回收,同样触发,不会留下孤儿进程。
- **自愈**:后端意外退出时自动重启并恢复页面;连续秒退 3 次后停止自动重试,改为显示错误等用户点「重试」。
- **临时端口不落盘**:随机端口通过 `FUND_LISTEN` 传入,保存设置时不会写进 `config.yaml`,
  不影响独立运行版。
- **无控制台构建**:内置的后端程序按 `-H windowsgui` 编译,被插件拉起时不会闪出控制台窗口。
  把这个程序单独双击运行时,它会打开默认浏览器并弹出提示窗口,点「确定」即停止服务
  (`FUND_OPEN_BROWSER=0` 可禁止自动打开浏览器)。

### 数据目录

后端程序、配置、数据都在插件的数据目录下:

```
<数据目录>/
├── fund-analysis.exe     后端程序(首次启动时从 jar 释放)
├── .bundled-backend      标记:上面的程序是插件释放的(记着它的内容摘要),升级插件时据此替换
├── config.yaml           后端配置,首次启动生成;模型、API Key 等在这里改
├── data/                 SQLite 库与上传的原件(按 config.yaml 的相对路径)
├── chromium-profile/     自建 JxBrowser 引擎的用户数据
└── logs/plugin.log       插件与后端日志,排查启动/退出问题先看这里
```

默认是 `~/.fund-analysis-plugin`。指定方式(优先级从高到低):

1. `PluginOptions.builder().home(path)`
2. 系统属性 `fundanalysis.home` / 环境变量 `FUND_ANALYSIS_HOME`

想沿用已有的案件数据:把数据目录指到独立运行版的目录(即 `fund-analysis.exe`、`config.yaml`、`data/` 所在的目录),
插件会直接使用那里的程序、配置和数据库;已有的程序和配置不会被 jar 内置的版本覆盖
(那里的后端程序需要是和插件同一份代码编译出来的,否则没有接收流水和人员的接口)。

插件自己释放过的后端,升级插件后会在下次启动时换成新包里配套的版本:是不是同一个程序按**内容摘要**判断,
不是按文件大小——两次编译出来的后端常常一样大、内容却不同。

### 页面与插件的桥接

插件在**页面脚本执行之前**把 `window.fundBridge` 注入页面(与宿主用 `InjectJsCallback` 挂 Java 对象的做法一致):

| 调用 | 方向 | 作用 |
|---|---|---|
| `window.fundBridge.collapse()` | 页面 → 插件 | 收起为悬浮球(功能页右上角的「收起」按钮) |
| `window.fundBridge.appReady()` | 页面 → 插件 | 页面已就绪(案件已打开,或确认宿主没交案件),撤掉加载遮罩 |
| `window.fundBridge.hostCase()` | 插件 → 页面 | 宿主交来的案件,JSON 字符串 `{id, name, number, note}`;没有则返回 `null` |

普通浏览器访问时没有这个对象,页面按原来的方式运行(案件管理页面 + 工作台)。
嵌入模式下「导出报告 / 下载原件」改用页内下载,避免 `window.open` 弹出空白窗口;
另存为、右键菜单等对话框由 `jxbrowser-swt` 自带的 SWT 默认实现提供,
以面板所在窗口为父窗口弹出,实际归属于宿主窗口(演示里用等价的 SWT 文件对话框、消息框验证过:
弹出后位于最前,关闭后焦点回到宿主)。

## 配置项

`PluginOptions.builder()` 的全部选项:

| 选项 | 说明 | 默认 |
|---|---|---|
| `home(Path)` | 数据目录 | `~/.fund-analysis-plugin` |
| `engine(Engine)` | 复用宿主的 JxBrowser 引擎 | 不传则自建 |
| `licenseKey(String)` | 自建引擎的许可密钥 | 无 |
| `chromiumDir(Path)` | 自建引擎的 Chromium 目录(离线部署用) | JxBrowser 默认交付方式 |
| `userDataDir(Path)` | 自建引擎的用户数据目录 | `<数据目录>/chromium-profile` |
| `backendExecutable(Path)` | 后端程序位置 | jar 内置 → 数据目录下查找 |
| `backendStartTimeout(Duration)` | 等待后端就绪的最长时间 | 30 秒 |
| `embedInHost(boolean)` | 悬浮圆和功能面板嵌在宿主窗口内部;`false` 为贴着宿主移动的独立窗口 | `true` |
| `layeredBall(boolean)` | 嵌入时把悬浮圆的窗口设成分层窗口:拖动悬浮圆不迫使宿主内容重绘;`false` 为普通子窗口 | `true` |
| `pageFactory(PageFactory)` | 替换页面实现(测试用) | JxBrowser |

不写代码也能切换窗口模式:系统属性 `fundanalysis.embedInHost=false` 或环境变量 `FUND_ANALYSIS_EMBED_IN_HOST=0`;
悬浮圆的分层窗口同理,用 `fundanalysis.layeredBall=false` 或 `FUND_ANALYSIS_LAYERED_BALL=0`
(代码里显式调用对应的方法时以代码为准)。

## 目录

```
plugin/
├── build.ps1 / build.sh      一键构建:前端 → Go 后端 → 插件 jar
├── demo.ps1 / demo.sh        运行演示宿主(含自动验证 -Check / -Auto,拖动流畅度 -Drag)
├── 主程序接口文档.md           给主程序开发人员的接入文档(步骤、接口详解、排查)
├── jars.ps1                  PowerShell 脚本共用:按正则查找依赖 jar
├── src/main/java/com/fundanalysis/plugin/
│   ├── FundAnalysisPlugin.java   对外入口(门面)与状态机
│   ├── PluginOptions.java        配置
│   ├── OverlayLayer.java         宿主窗口上的叠放层:窗口登记、层级维持、宿主移动/缩放的联动
│   ├── OverlayWindow.java        叠放窗口:嵌入宿主内部的通用窗口(悬浮圆、功能面板都用它)
│   ├── Win32.java                嵌入所需的少量系统调用(垫片窗口、改挂父窗口、裁剪、调层级)
│   ├── FloatingBall.java         悬浮圆
│   ├── FunctionPanel.java        功能面板(排布、描边、加载/出错遮罩)
│   ├── JxBrowserPage.java        JxBrowser 页面与桥接注入
│   ├── FundJsBridge.java         注入页面的 Java 对象(window.fundBridge)
│   ├── CaseJson.java             宿主交来的案件 → 页面脚本读取的 JSON
│   ├── TransactionJson.java      宿主交来的流水 → 发给后端的 JSON
│   ├── PersonJson.java           宿主交来的人员 → 发给后端的 JSON
│   ├── HostDataClient.java       流水、人员入库用的 HTTP 客户端(插件 → 本机后端)
│   ├── JsonText.java             JSON 读写工具
│   ├── BackendService.java       后端进程托管
│   ├── WebPage.java              页面实现接口
│   ├── PluginLog.java / Ui.java  日志 / DPI 与线程工具
├── src/demo/java/               演示宿主(SWT 自带浏览器承载页面的替身实现 + 自动验证,含模拟宿主交案件、交流水和人员的按钮)
├── lib/                         可选:把依赖 jar 放这里,构建时免传 --lib
└── dist/                        构建产物
```

## 已知限制与注意事项

- 目前只面向 Windows(SWT win32、JxBrowser win64、`fund-analysis.exe`)。
- JxBrowser 是商业组件:请通过宿主共享引擎,或提供自己的许可密钥。插件不包含也不会提取任何许可。
- **真实 JxBrowser 页面尚未实测**:本机没有 JxBrowser 许可,这条路径只做到了编译通过;
  自动验证(`-Check` / `-Auto` / `-Drag`)跑的是演示里用 SWT 自带 WebView2 承载页面的替身实现,窗口、排布、
  层级、对话框、后端托管这些插件逻辑两边完全相同,但页面控件本身不同。接入宿主后请用宿主的引擎实际跑一遍,
  重点看:JxBrowser 自带对话框(另存为等)的弹出位置、拖动宿主跨显示器后的缩放、悬浮圆在真实宿主内容上拖动是否流畅。
- 嵌入依赖 SWT 的内部接口 `org.eclipse.swt.internal.win32.OS`(非公开 API)。宿主更换 SWT 版本后请重新编译;
  接口不可用时插件会退回独立窗口模式,不会影响宿主运行。
- 悬浮圆的外形靠窗口区域裁剪,区域边缘是硬边;外观上用贴着边缘的白色外环把它盖住,所以看上去是圆滑的。
- 键盘焦点在页面里时按 Alt+F4 会关闭宿主窗口(与焦点在宿主其他控件里时相同)。
- 独立运行版与插件可以同时使用同一个数据目录,但两边共用一份 `config.yaml`。
  插件里的案件都带有宿主案件标识;在浏览器里新建的案件没有标识,宿主不交过来插件里就不会出现。
- 正在运行的主程序打开着 `dist\fund-analysis-plugin.jar`,这期间构建替换不了它(Windows 不允许改写被打开的文件),
  新包会写到 `fund-analysis-plugin.new.jar`。升级主程序里的插件前先关闭主程序。
- 演示里承载页面的是 SWT 自带的 WebView2,同一用户下的 SWT WebView2 共用一个浏览器进程。本机若另有一个
  **以管理员权限运行**的程序正在使用它(例如从管理员 PowerShell 里启动的演示),普通权限运行的 `-Auto`
  在页面上的鼠标键盘步骤会被 Windows 拦掉(UIPI),`-Check` 不受影响。给演示的 JVM 加
  `-Dorg.eclipse.swt.browser.EdgeDataDir=<独立目录>` 可让它改用独立的浏览器进程。
- **Git Bash**:带分号和盘符的 classpath 会被 MSYS 改写,所以脚本通过参数文件把 classpath 传给 Java,
  自己写命令时也要注意。
- **Windows PowerShell**:`-Dfile.encoding=...` 会被从 `.` 处拆开,调用 Java 时要加引号;
  含中文的 `.ps1` 必须带 UTF-8 BOM,否则 5.1 按 GBK 读成乱码。
- **显示缩放**:SWT 在 Windows 上用物理像素坐标,而 `Device.getDPI()` 恒为 96,
  缩放比例要用 `Monitor.getZoom()` 取。插件已按此处理。运行期间把宿主拖到缩放比例不同的显示器上时,
  功能面板会在下一次排布时按新比例换算;悬浮圆的大小和外观仍按挂载时所在显示器的比例。
