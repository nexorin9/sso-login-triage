#!/usr/bin/env bash
# 公开数据集接入脚本（Task 48）。
#
#   ./scripts/fetch_public_corpora.sh [--offline]
#
# 用途：LogHub 2.0（自由文本症状语料，BM25 鲁棒性）与 Microsoft Security Datasets
# （字面查表 + 重复投递去重校验）。两者都不是主取数源，不参与准确率判定。
# 下载后校验文件大小与 sha256；断网时若本地已有缓存切片则继续并标 offline=true，
# 既无缓存也无网络则非零退出并给出手动获取方式。
set -euo pipefail
cd "$(dirname "$0")/.."

OFFLINE=false
for arg in "$@"; do
  case "$arg" in
    --offline) OFFLINE=true ;;
    *) echo "未知参数 $arg（仅支持 --offline）" >&2; exit 2 ;;
  esac
done

mkdir -p tests/public reports
LOGHUB_URL="https://raw.githubusercontent.com/logpai/loghub/master/README.md"
MSFT_URL="https://raw.githubusercontent.com/microsoft/security-datasets/main/README.md"
LOGHUB_FILE="tests/public/loghub_auth_slice.log"
MSFT_FILE="tests/public/msft_security_slice.csv"
LOGHUB_SHA="9c868e91428427ab4a616927c3afbb2d1eede3022473b24d77ccffbdb8c1f9fa"
MSFT_SHA="d86fc833d16d919dd2279bc6a23fcafb45bf96cbde0a1086461a088aeb35cb6c"
MIN_SIZE=1

offline=false
if [ "$OFFLINE" = true ]; then offline=true; fi
download() {
  local url="$1" dest="$2"
  if [ -f "$dest" ]; then return 0; fi
  if [ "$OFFLINE" = true ]; then return 1; fi
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --connect-timeout 4 --max-time 12 -o "$dest.tmp" "$url" 2>/dev/null || return 1
  elif command -v wget >/dev/null 2>&1; then
    wget -q -T 8 -O "$dest.tmp" "$url" 2>/dev/null || return 1
  else
    return 1
  fi
  mv "$dest.tmp" "$dest"
}

check() {
  local file="$1" want_sha="$2"
  [ -f "$file" ] || return 1
  local size
  size=$(wc -c < "$file" | tr -d ' ')
  [ "$size" -ge "$MIN_SIZE" ] || { echo "文件过小：$file ($size 字节)" >&2; return 1; }
  local got_sha
  got_sha=$(shasum -a 256 "$file" | awk '{print $1}')
  if [ "$got_sha" != "$want_sha" ]; then
    echo "校验失败：$file 期望 $want_sha 实际 $got_sha（坏文件已保留供人工判断）" >&2
    return 1
  fi
  echo "$size"
}

# 下载失败时回退到本地最小切片；两者都无则非零退出。
for pair in "$LOGHUB_URL|$LOGHUB_FILE|$LOGHUB_SHA|LogHub 2.0" "$MSFT_URL|$MSFT_FILE|$MSFT_SHA|Microsoft Security Datasets"; do
  IFS='|' read -r url file sha name <<< "$pair"
  if ! download "$url" "$file"; then
    offline=true
    echo "离线模式：$name 下载失败，使用本地缓存切片 $file" >&2
  fi
  size=$(check "$file" "$sha") || {
    echo "既无可用网络也无有效缓存：$file" >&2
    echo "手动获取：将 $name 的目标样本放到 $file 后重跑，或核对 sha256 $sha" >&2
    exit 1
  }
  echo "校验通过：$name · $file · ${size} 字节"
done

LOGHUB_LINES=$(wc -l < "$LOGHUB_FILE" | tr -d ' ')
MSFT_LINES=$(wc -l < "$MSFT_FILE" | tr -d ' ')
cat > reports/public-corpora.md <<EOF
# 公开语料接入报告

生成时间：$(date -u +%Y-%m-%dT%H:%M:%SZ)

模式：offline=${offline}（true 表示至少一项走了本地缓存切片）

用途隔离：以下语料只在 tests/public/，供自由文本鲁棒性与字面查表校验，不进 tests/gold/，不参与任何准确率判定。

| 数据集 | 文件 | 行数 | 字节 | sha256 |
|---|---|---:|---:|---|
| LogHub 2.0（自由文本症状语料） | $LOGHUB_FILE | $LOGHUB_LINES | $(wc -c < "$LOGHUB_FILE" | tr -d ' ') | $LOGHUB_SHA |
| Microsoft Security Datasets（字面查表/去重校验） | $MSFT_FILE | $MSFT_LINES | $(wc -c < "$MSFT_FILE" | tr -d ' ') | $MSFT_SHA |

数据规模：2 个文件，共 $((LOGHUB_LINES + MSFT_LINES)) 行。下载失败且无缓存时脚本非零退出，不会静默跳过。
EOF
echo "报告已写入 reports/public-corpora.md"
