# 一键构建脚本(Windows PowerShell)
# 产出单二进制 fund-analysis.exe + config.yaml
$ErrorActionPreference = "Stop"

Write-Host "== 1/3 构建前端 ==" -ForegroundColor Cyan
Push-Location frontend
npm install --no-fund --no-audit
npm run build
Pop-Location

Write-Host "== 2/3 嵌入前端并编译后端 ==" -ForegroundColor Cyan
if (Test-Path backend/dist) { Remove-Item -Recurse -Force backend/dist }
Copy-Item -Recurse frontend/dist backend/dist
Push-Location backend
go build -o ../fund-analysis.exe .
Pop-Location

Write-Host "== 3/3 复制配置 ==" -ForegroundColor Cyan
Copy-Item backend/config.yaml config.yaml -Force

Write-Host "完成: fund-analysis.exe(双击运行,浏览器打开 http://localhost:18080)" -ForegroundColor Green
