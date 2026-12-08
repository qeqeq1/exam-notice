#!/usr/bin/env bash
# 构建前端并打包进二进制。
# 依赖：node 18 以上、go 1.22 以上。
set -euo pipefail
cd "$(dirname "$0")/.."

if [ ! -d web/node_modules ]; then
  echo "首次构建，安装前端依赖"
  ( cd web && npm install --no-audit --no-fund )
fi

echo "构建前端"
( cd web && npm run build )

echo "构建二进制"
mkdir -p bin
if [ "${GOOS:-}" = "linux" ]; then
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o bin/examd ./cmd/examd
  ls -l bin/examd
else
  go build -o bin/examd.exe ./cmd/examd
  ls -l bin/examd.exe
fi

echo "完成。启动：bin/examd$( [ "${GOOS:-}" = "linux" ] && echo "" || echo ".exe" ) serve -c config.json"
