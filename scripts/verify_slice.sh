#!/usr/bin/env bash
# 端到端竖切自检：一条命令跑通「真实形态输入 → 带行号锚点的判定 → 落盘产物」，并逐条断言。
#
#   ./scripts/verify_slice.sh [批次日期]
#
# 断言项：
#   1. verdicts.csv 落盘且表头齐全
#   2. 首行判定的 source_line_no 等于该记录在源 CSV 中的物理行号（点得回源行）
#   3. 三种时间戳形态（ISO8601 / /Date(...)/ / epoch ms）指向同一时刻
#   4. 脏行、降级行、未映射事件码都出现在批次摘要里，不静默吞掉
#
# 注：产品本身只用 Go 跑；脚本里的 python3 仅用于断言时间戳等价，不参与产品路径。
set -euo pipefail

cd "$(dirname "$0")/.."

DATE="${1:-2026-11-19}"
SRC="tests/samples/sso_auth_fail_2026-11.csv"
OUT="out/${DATE}"

echo "== 1. 跑一次批次 =="
rm -rf "$OUT"
go run ./cmd/sso-triage run --audit-dir tests/samples --date "$DATE" --out "$OUT/" | tee /tmp/sso-triage-slice.log

echo
echo "== 2. 断言判定台账与行号锚点 =="
test -f "$OUT/verdicts.csv" || { echo "FAIL: 未产出 $OUT/verdicts.csv"; exit 1; }

HEADER=$(head -1 "$OUT/verdicts.csv")
for col in account_id event_code symptom_class basis source_line_no; do
  case "$HEADER" in
    *"$col"*) ;;
    *) echo "FAIL: 表头缺少列 $col"; exit 1 ;;
  esac
done

# 首行判定的 source_line_no：取倒数第 4 个逗号字段（依据原文里即便有逗号也不影响定位）
OUT_LINE=$(awk -F, 'NR==2{print $(NF-3)}' "$OUT/verdicts.csv")
# 源文件里表头行之后的第一条数据行，就是首行判定对应的物理行
SRC_HEADER_LINE=$(grep -a -n '^timestamp,user,' "$SRC" | head -1 | cut -d: -f1)
SRC_LINE=$((SRC_HEADER_LINE + 1))

if [ "$OUT_LINE" != "$SRC_LINE" ]; then
  echo "FAIL: 判定台账首行 source_line_no=$OUT_LINE，源 CSV 对应物理行号=$SRC_LINE"
  exit 1
fi
echo "PASS: 首行判定 source_line_no=$OUT_LINE == 源 CSV 物理行号 $SRC_LINE"

echo
echo "== 3. 断言三种时间戳形态指向同一时刻 =="
python3 - "$OUT/verdicts.csv" <<'PY'
import csv, sys, datetime
rows = list(csv.DictReader(open(sys.argv[1], encoding="utf-8-sig")))
forms = [rows[0]["timestamp"], rows[1]["timestamp"], rows[2]["timestamp"]]
assert forms[0].startswith("2026-"), forms
assert forms[1].startswith("/Date("), forms
assert forms[2].isdigit(), forms
ms = int(forms[1][6:forms[1].index(")")])
assert int(forms[2]) == ms, (forms[2], ms)
iso = datetime.datetime.strptime(forms[0], "%Y-%m-%dT%H:%M:%S%z")
assert int(iso.timestamp() * 1000) == ms, (forms[0], ms)
print(f"PASS: {forms[0]} / {forms[1]} / {forms[2]} 三种形态同一时刻 {ms}")
PY

echo
echo "== 4. 断言脏行 / 降级 / 未映射都可见 =="
grep -q '脏行 3' /tmp/sso-triage-slice.log || { echo "FAIL: 摘要未报出脏行计数"; exit 1; }
grep -q '降级 1' /tmp/sso-triage-slice.log || { echo "FAIL: 摘要未报出降级计数"; exit 1; }
grep -q 'VENDOR_EVENT_X9' /tmp/sso-triage-slice.log || { echo "FAIL: 摘要未报出未映射事件码"; exit 1; }
grep -q '第13行' /tmp/sso-triage-slice.log || { echo "FAIL: 摘要未报出降级行号"; exit 1; }
echo "PASS: 脏行 3 / 降级 1 / 未映射 VENDOR_EVENT_X9 / 降级行号 第13行 均在摘要中"

echo
echo "全部断言通过。"
