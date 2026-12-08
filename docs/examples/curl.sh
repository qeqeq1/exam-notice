#!/usr/bin/env bash
# exam-notice 客户端示例：curl + openssl，适合在服务器上临时排查。
#
# 用法：
#     export NJ_BASE=http://127.0.0.1:8081
#     export NJ_KEY_ID=local
#     export NJ_KEY_SECRET=<密钥>
#     ./curl.sh /api/v1/meta
#     ./curl.sh /api/v1/seat "sid=202401010001"
#
# 只演示 GET。查询串请原样以 ASCII 给出，需要中文时用 client.py。

set -euo pipefail

BASE="${NJ_BASE:-http://127.0.0.1:8081}"
KEY_ID="${NJ_KEY_ID:?先设置 NJ_KEY_ID}"
SECRET="${NJ_KEY_SECRET:?先设置 NJ_KEY_SECRET}"

PATH_PART="${1:?用法: ./curl.sh <路径> [查询串]}"
RAW_QUERY="${2:-}"

TS="$(date +%s)"
NONCE="$(openssl rand -hex 16)"

# 五行原文，printf 保证每行一个换行，末尾不多不少。
CANONICAL="$(printf '%s\n%s\n%s\n%s\n%s' "GET" "$PATH_PART" "$RAW_QUERY" "$TS" "$NONCE")"

SIGN="$(printf '%s' "$CANONICAL" | openssl dgst -sha256 -hmac "$SECRET" -r | awk '{print $1}')"

URL="$BASE$PATH_PART"
if [ -n "$RAW_QUERY" ]; then
  URL="$URL?$RAW_QUERY"
fi

curl -sS "$URL" \
  -H "X-Key-Id: $KEY_ID" \
  -H "X-Timestamp: $TS" \
  -H "X-Nonce: $NONCE" \
  -H "X-Signature: $SIGN" \
  -H "Accept: application/json"
echo
