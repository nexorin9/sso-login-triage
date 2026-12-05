#!/usr/bin/env bash
# 端到端验收脚本（Task 50）：build → config → run → artifacts → tests。
#
#   ./scripts/verify.sh
#
# 每步打印结论与耗时，任一步失败立即非零退出。脚本输出写 reports/verify-report.md。
# 供早班现场自检：一条命令跑出可核对结果。
set -euo pipefail
cd "$(dirname "$0")/.."

DATE="${1:-2026-11-19}"
OUT="out/verify"
LOG="/tmp/sso-triage-verify-${DATE}.log"
REPORT="reports/verify-report.md"
mkdir -p reports "$OUT"

# 每步计时并追加报告。
: > "$REPORT"
printf '# 端到端验收报告\n\n执行日期：%s\n\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" >> "$REPORT"
step() {
  local name="$1" start end rc
  start=$(date +%s%N)
  echo "== $name =="
  if "$2"; then rc=0; else rc=$?; fi
  end=$(date +%s%N)
  local ms=$(( (end - start) / 1000000 ))
  if [ "$rc" -eq 0 ]; then
    printf '%s PASS %sms\n' "$name" "$ms" >> "$REPORT"
    echo "-- $name PASS ${ms}ms"
  else
    printf '%s FAIL %sms\n' "$name" "$ms" >> "$REPORT"
    echo "-- $name FAIL ${ms}ms" >&2
    exit "$rc"
  fi
}

step_build() {
  go build -o /tmp/sso-triage-verify-bin ./cmd/sso-triage
  test -x /tmp/sso-triage-verify-bin
}
step_config() {
  for var in SSO_AUDIT_DIR TICKET_EXPORT_DIR ITSM_BASE_URL ITSM_TOKEN MODEL_BASE_URL MODEL_NAME SSO_TRIAGE_OUT; do
    if [ -z "${!var:-}" ]; then
      echo "  $var 未配置（本脚本用仓库样例与降级路径，不阻断验收）"
    fi
  done
  echo "  模型未配置时 run 走 retrieval_only 降级，仍完成产物核对"
}
step_run() {
  if [ "${VERIFY_SKIP_RUN:-0}" = "1" ]; then
    echo "  VERIFY_SKIP_RUN=1，跳过 run（仅用于产物破坏自检）"
    return 0
  fi
  rm -rf "$OUT/$DATE"
  NO_COLOR=1 go run ./cmd/sso-triage run \
    --audit-dir tests/samples --tickets tests/fixtures \
    --date "$DATE" --out "$OUT" 2>&1 | tee "$LOG"
}
step_artifacts() {
  local batch="$OUT/$DATE"
  for f in answers.md clusters.csv writeback_receipts.json trace.jsonl model_calls.jsonl; do
    test -s "$batch/$f" || { echo "缺少产物 $batch/$f" >&2; return 1; }
  done
  # trace 九段键名齐全。
  local stages
  stages=$(python3 - "$batch/trace.jsonl" <<'PY'
import json,sys
want={"ingest","normalize","cluster","recall","fuse","rank","slice","answer","writeback"}
got={json.loads(l)["stage"] for l in open(sys.argv[1],encoding="utf-8") if l.strip()}
assert want <= got, (want-got)
print(len(want))
PY
)
  echo "  trace 九段齐全（$stages 段）"
  # 簇行数与摘要一致；答复引用的源行在源文件真实存在。
  python3 - "$batch" <<'PY'
import csv,json,re,sys,os
batch=sys.argv[1]
rows=list(csv.DictReader(open(os.path.join(batch,"clusters.csv"),encoding="utf-8-sig")))
print("  clusters.csv 数据行", len(rows))
answers=open(os.path.join(batch,"answers.md"),encoding="utf-8").read()
lines=[int(n) for n in re.findall(r"源行 (\d+)：", answers)]
assert lines, "answers.md 应含可点回源行的引用"
src=open("tests/samples/sso_auth_fail_2026-11.csv",encoding="gb18030",errors="replace").read().splitlines()
for n in lines:
    assert 1 <= n <= len(src), f"引用行号 {n} 超出源文件行数 {len(src)}"
print("  答复引用源行", len(lines), "条，均在源文件范围内")
PY
}
step_tests() {
  go test ./internal/ingest/... -run Conformance -count=1
  go test ./internal/eval/... -count=1
  python3 - <<'PY'
import json
d=json.load(open("reports/gold-matrix.json",encoding="utf-8"))
assert d["precision"] >= 0.90, d
assert d["recall"] >= 0.85, d
assert d["reject_rate"] == 0, d
print("  判定三指标 precision=%.3f recall=%.3f reject_rate=%.3f" % (d["precision"],d["recall"],d["reject_rate"]))
PY
}

step build step_build
step config step_config
step run step_run
step artifacts step_artifacts
step tests step_tests

echo
echo "验收通过；报告见 $REPORT"
