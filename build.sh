#!/usr/bin/env bash
# 一键构建脚本(Linux/macOS/Git Bash)
set -e

echo "== 1/3 构建前端 =="
cd frontend
npm install --no-fund --no-audit
npm run build
cd ..

echo "== 2/3 嵌入前端并编译后端 =="
rm -rf backend/dist
cp -r frontend/dist backend/dist
cd backend
go build -o ../fund-analysis .
cd ..

echo "== 3/3 复制配置 =="
cp backend/config.yaml config.yaml

echo "完成: ./fund-analysis(运行后浏览器打开 http://localhost:18080)"
