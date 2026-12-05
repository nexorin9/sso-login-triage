# 实测截图清单

全部截图均来自目标环境的真实命令输出或真实导出产物，非设计稿、示意图或概念图。
采集日期：2026-11-26。采集前已跑 `go test ./...` 与金标准回归，全绿。

## 01-cli-main.png

终端主屏，真实 `run` 会话。触发命令：

```
NO_COLOR=1 go run ./cmd/sso-triage run --audit-dir tests/samples --tickets tests/fixtures --date 2026-11-19 --out out/2026-11-19
```

画面含取数计数、四路分流、降级标记、五件产物路径。

## 02-answer-pack.png

真实导出的 `out/2026-11-19/answers.md` 片段。内容已脱敏：IP 末段置 0，无患者标识。
引用行号均可点回 `tests/samples/sso_auth_fail_2026-11.csv` 的物理行。

## 03-clusters-table.png

真实导出的 `out/2026-11-19/clusters.csv` 片段。UTF-8 with BOM，表头固定为八列白名单字段。

## 04-empty.png

空态。输入目录只放一份仅含表头的 CSV，真实命令：

```
NO_COLOR=1 go run ./cmd/sso-triage run --audit-dir /tmp/sso-shot-empty --date 2026-11-19 --out /tmp/shot-empty-out
```

画面给出「检查 --date 与取数目录」的下一步动作。

## 05-error.png

错态。输入目录放一份缺 `event_code` 列的 CSV，真实命令：

```
NO_COLOR=1 go run ./cmd/sso-triage run --audit-dir /tmp/sso-shot-error --date 2026-11-19 --out /tmp/shot-error-out
```

画面列出缺失列名、实际列名与 `--encoding` 建议。

## 06-degraded.png

降级态。不设置 `MODEL_BASE_URL`，模型不可达时 `run` 自动走 `retrieval_only`。
画面显示「本批答复未经模型生成」并提示本批不触发 `writeback`。
