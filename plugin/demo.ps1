# 运行演示宿主:一个普通的 SWT 窗口 + 插件。
#
# 用法:
#   .\demo.ps1 [-Lib <jar目录>] [-DataDir <数据目录>] [-Engine jxbrowser|swt] [-Auto | -Check | -Drag] [-Floating] [-Shots <截图目录>] [-HeavyHost] [-PlainBall]
#
#   -Lib      JxBrowser 与 SWT 的 jar 所在目录,默认 plugin\lib(必须是宿主同版本的 jar)
#   -DataDir  插件数据目录,默认 ~/.fund-analysis-plugin
#   -Engine   jxbrowser = 真实插件(自建引擎,需要许可密钥:环境变量 FUND_JXBROWSER_LICENSE)
#             swt       = 用 SWT 自带的 WebView2 承载页面,没有 JxBrowser 许可也能体验完整流程
#   -Check    自动验证一遍并把每步结果打印出来:只调用插件接口,不动鼠标键盘
#   -Auto     在 -Check 的基础上用真实的鼠标键盘事件操作(拖动、右键菜单、单击、打字、弹出对话框),
#             最后按 Alt+F4 关闭演示窗口;期间接管鼠标键盘约两分钟,请勿操作
#   -Drag     只测拖动悬浮圆的流畅度(合成拖动,不动鼠标键盘):打印窗口位置更新频率、挪动请求最长等待、
#             停手后的追平时间和屏幕上的拖影,测完退出;可与 -HeavyHost、-PlainBall 组合对比
#   -HeavyHost 模拟界面很重的主程序(内容区每画一遍要 20ms,像大画布、图谱那样):用来对比拖动是否流畅
#   -PlainBall 关掉悬浮圆的分层窗口(对应 PluginOptions 的 layeredBall(false)),用来对比或排查
#   -Floating 不嵌入宿主窗口,改用贴着宿主移动的无边框独立窗口(对应 PluginOptions 的 embedInHost(false))
#   -Shots    自动验证各步骤的截图目录(配合 -Check / -Auto)
param(
    [string]$Lib = "$PSScriptRoot\lib",
    [string]$DataDir,
    [ValidateSet("jxbrowser", "swt")]
    [string]$Engine = "jxbrowser",
    [switch]$Auto,
    [switch]$Check,
    [switch]$Drag,
    [switch]$Floating,
    [string]$Shots,
    [switch]$HeavyHost,
    [switch]$PlainBall
)
$ErrorActionPreference = "Stop"
if ((@($Auto, $Check, $Drag) | Where-Object { $_ }).Count -gt 1) { throw "-Auto、-Check、-Drag 只能选一个(-Auto 已包含 -Check 的全部步骤)" }

. (Join-Path $PSScriptRoot "jars.ps1")

$Jar = Join-Path $PSScriptRoot "dist\fund-analysis-plugin.jar"
$PendingJar = Join-Path $PSScriptRoot "dist\fund-analysis-plugin.new.jar"
if (-not (Test-Path $Jar)) { throw "找不到 $Jar,请先运行 .\build.ps1 -Lib <主程序lib目录>" }
if ((Test-Path $PendingJar) -and (Get-Item $PendingJar).LastWriteTime -gt (Get-Item $Jar).LastWriteTime) {
    # 上次构建时正式包被占用,更新的包写到了旁边
    Write-Host "提示: 正式包 $Jar 被占用、没能替换,本次运行更新的 $PendingJar" -ForegroundColor Yellow
    Write-Host "      关闭占用它的程序后重新运行 .\build.ps1,即可写回原文件名" -ForegroundColor Yellow
    $Jar = $PendingJar
}

$Dependencies = @(Find-Jars $Lib -Pattern '^(jxbrowser|jxbrowser-swt|jxbrowser-win64|org\.eclipse\.swt\.win32\.win32\.x86_64)-\d+[\d.]*\.jar$')
if (-not ($Dependencies | Where-Object { $_ -match 'org\.eclipse\.swt\.' })) {
    throw "在 $Lib 下没有找到 SWT 的 jar,请用 -Lib 指定主程序安装目录的 lib"
}

# 从 jar 的临时副本启动:运行中的演示不会占用 dist 里的包,演示开着也能重新构建
$RunRoot = Join-Path ([System.IO.Path]::GetTempPath()) "fund-analysis-demo"
$RunDir = Join-Path $RunRoot "$PID"
New-Item -ItemType Directory -Force -Path $RunDir | Out-Null
# 清理以前留下的副本;仍被运行中的演示占用着的删不掉,留到下次
Get-ChildItem -LiteralPath $RunRoot -Directory | Where-Object { $_.Name -ne "$PID" } | ForEach-Object {
    if (-not (Test-FileLocked (Join-Path $_.FullName "fund-analysis-plugin.jar"))) {
        Remove-Item -LiteralPath $_.FullName -Recurse -Force -ErrorAction SilentlyContinue
    }
}
$RunJar = Join-Path $RunDir "fund-analysis-plugin.jar"
Copy-Item -LiteralPath $Jar -Destination $RunJar -Force

$ClassPath = $RunJar + ";" + ($Dependencies -join ";")
Write-Host "classpath: $ClassPath"

$DemoArgs = @("--engine=$Engine")
if ($DataDir) { $DemoArgs += "--home=$DataDir" }
if ($Auto) { $DemoArgs += "--auto" }
if ($Check) { $DemoArgs += "--check" }
if ($Floating) { $DemoArgs += "--floating" }
if ($Shots) { $DemoArgs += "--shots=$Shots" }
if ($Drag) { $DemoArgs += "--drag" }
if ($HeavyHost) { $DemoArgs += "--heavy-host" }
if ($PlainBall) { $DemoArgs += "--plain-ball" }

# -D 参数必须加引号:PowerShell 会把 -Dfile.encoding=UTF-8 从 . 处拆成两个参数
java "-Dfile.encoding=UTF-8" "-Dstdout.encoding=UTF-8" -cp $ClassPath com.fundanalysis.plugin.demo.FundAnalysisDemo $DemoArgs
