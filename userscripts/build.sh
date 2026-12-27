#!/bin/zsh
# 把 header.js + vendor/Readability.js + src/main.js 拼成完整的 userscript。
# 用法：./userscripts/build.sh [输出路径]（默认 userscripts/summaryboyk.user.js）
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
OUT="${1:-$HERE/summaryboyk.user.js}"

{
  cat "$HERE/src/header.js"
  echo
  echo "// -----------------------------------------------------------------------------"
  echo "// Readability.js（Mozilla，Apache-2.0）"
  echo "// -----------------------------------------------------------------------------"
  cat "$HERE/vendor/Readability.js"
  echo
  cat "$HERE/src/main.js"
} > "$OUT"

echo "built: $OUT ($(wc -c < "$OUT") bytes)"
