# 构建桌面插件:前端 → Go 后端(无控制台窗口)→ 插件 jar。无需 Maven,只用 javac 和 jar。
#
# 用法:
#   .\build.ps1 [-Lib <jar目录>] [-NoBundle] [-SkipFrontend] [-SkipBackend]
#
#   -Lib            JxBrowser 与 SWT 的 jar 所在目录。默认 plugin\lib;也可以直接指向宿主
#                   安装目录的 lib(例如 D:\MyApp\lib),构建时只读取、不复制。需要:
#                     jxbrowser-<版本>.jar  jxbrowser-swt-<版本>.jar
#                     org.eclipse.swt.win32.win32.x86_64-<版本>.jar
#   -NoBundle       不把后端程序打进 jar(需要手动放到数据目录)
#   -SkipFrontend / -SkipBackend   跳过对应步骤(源码没变时加快构建)
param(
    [string]$Lib = "$PSScriptRoot\lib",
    [switch]$NoBundle,
    [switch]$SkipFrontend,
    [switch]$SkipBackend
)
$ErrorActionPreference = "Stop"

. (Join-Path $PSScriptRoot "jars.ps1")

$Root = Split-Path $PSScriptRoot -Parent
$Dist = Join-Path $PSScriptRoot "dist"
$Build = Join-Path $PSScriptRoot "build"
$BackendExe = Join-Path $Build "backend\fund-analysis.exe"

if (-not $SkipFrontend) {
    Write-Host "== 1/4 构建前端 ==" -ForegroundColor Cyan
    Push-Location (Join-Path $Root "frontend")
    try {
        if (-not (Test-Path node_modules)) { npm install --no-fund --no-audit }
        npm run build
        if ($LASTEXITCODE -ne 0) { throw "前端构建失败" }
    } finally {
        Pop-Location
    }
}

if (-not $SkipBackend) {
    Write-Host "== 2/4 构建后端(-H windowsgui:被插件拉起时不弹控制台窗口)==" -ForegroundColor Cyan
    $BackendDist = Join-Path $Root "backend\dist"
    if (Test-Path $BackendDist) { Remove-Item -Recurse -Force $BackendDist }
    Copy-Item -Recurse (Join-Path $Root "frontend\dist") $BackendDist
    New-Item -ItemType Directory -Force -Path (Split-Path $BackendExe -Parent) | Out-Null
    Push-Location (Join-Path $Root "backend")
    try {
        $env:CGO_ENABLED = "0"
        go build -trimpath -ldflags "-s -w -H windowsgui" -o $BackendExe .
        if ($LASTEXITCODE -ne 0) { throw "后端构建失败" }
    } finally {
        Pop-Location
    }
}

Write-Host "== 3/4 编译插件 ==" -ForegroundColor Cyan
# Get-ChildItem -Filter 不支持 [0-9] 这类字符类,这里用正则匹配文件名
$Jars = @(Find-Jars $Lib -Pattern '^(jxbrowser|jxbrowser-swt|org\.eclipse\.swt\.win32\.win32\.x86_64)-\d+[\d.]*\.jar$')
if ($Jars.Count -eq 0) {
    throw "在 $Lib 下没有找到 JxBrowser / SWT 的 jar,请用 -Lib 指定宿主安装目录的 lib"
}
$ClassPath = $Jars -join ";"

$Classes = Join-Path $Build "classes"
$Resources = Join-Path $Build "resources"
foreach ($stale in @($Classes, $Resources)) {
    if (Test-Path $stale) { Remove-Item -Recurse -Force $stale }
}
New-Item -ItemType Directory -Force -Path $Classes, $Resources | Out-Null
$Sources = @(Get-ChildItem -Path (Join-Path $PSScriptRoot "src") -Recurse -Filter *.java | ForEach-Object { $_.FullName })
javac -encoding UTF-8 --release 21 -proc:none -Xlint:all -Werror -cp $ClassPath -d $Classes $Sources
if ($LASTEXITCODE -ne 0) { throw "插件编译失败" }

# jar 内置的默认配置(不含密钥)与后端程序
Copy-Item (Join-Path $Root "backend\config.yaml") (Join-Path $Resources "config.default.yaml")
if (-not $NoBundle) {
    if (-not (Test-Path $BackendExe)) { throw "找不到 $BackendExe,请去掉 -SkipBackend 先构建后端" }
    $Native = Join-Path $Resources "native\windows-x64"
    New-Item -ItemType Directory -Force -Path $Native | Out-Null
    Copy-Item $BackendExe $Native
}

$Manifest = Join-Path $Build "manifest.mf"
$ManifestText = @"
Manifest-Version: 1.0
Automatic-Module-Name: com.fundanalysis.plugin
Implementation-Title: fund-analysis-plugin
Main-Class: com.fundanalysis.plugin.demo.FundAnalysisDemo
"@
[System.IO.File]::WriteAllText($Manifest, ($ManifestText -replace "`r`n", "`n") + "`n", (New-Object System.Text.UTF8Encoding $false))
New-Item -ItemType Directory -Force -Path $Dist | Out-Null
$Jar = Join-Path $Dist "fund-analysis-plugin.jar"
$PendingJar = Join-Path $Dist "fund-analysis-plugin.new.jar"
$JarLocked = Test-FileLocked $Jar
# --file 必须排在 -C 前面:jar 会把出现在文件参数之后的选项当成文件名
if ($JarLocked) {
    $TargetJar = $PendingJar
} else {
    $TargetJar = $Jar
}
jar --create --no-compress --file $TargetJar --manifest $Manifest -C $Classes . -C $Resources .
if ($LASTEXITCODE -ne 0) { throw "打包 jar 失败" }
if ($JarLocked) {
    # 正被运行中的程序打开着(主程序,或旧方式启动的演示):新包先写到旁边,demo.ps1 会运行更新的那一个
    Write-Host "提示: $Jar 正被运行中的程序占用,没能替换" -ForegroundColor Yellow
    Write-Host "      新包写到了 $PendingJar(demo.ps1 会运行更新的那一个);" -ForegroundColor Yellow
    Write-Host "      关闭占用它的程序后重新构建,即可写回原文件名" -ForegroundColor Yellow
} elseif (Test-Path $PendingJar) {
    Remove-Item -LiteralPath $PendingJar # 上次没能在位的包已经转正
}

Write-Host "== 4/4 复制配置模板 ==" -ForegroundColor Cyan
Copy-Item (Join-Path $Root "backend\config.yaml") (Join-Path $Dist "config.yaml")

if ($JarLocked) {
    Write-Host "完成(正式包没能替换): 新包在 $PendingJar,见上面的提示" -ForegroundColor Green
} else {
    Write-Host "完成: plugin\dist\fund-analysis-plugin.jar" -ForegroundColor Green
}
Write-Host "  · 放进主程序 classpath,调用 FundAnalysisPlugin.attach(shell) 即可挂载(接入方法见「主程序接口文档.md」)"
Write-Host "  · 单独体验: .\demo.ps1 -Lib <主程序lib目录> -Engine swt"
# 旧版构建曾把后端程序单独放在 dist\backend 下;现在只内置在 jar 里
if (Test-Path (Join-Path $Dist "backend")) {
    Write-Host "提示: dist\backend 是旧版构建的遗留,确认其中的程序没有在运行后可以删除" -ForegroundColor Yellow
}
