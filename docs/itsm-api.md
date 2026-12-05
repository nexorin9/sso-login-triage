# ITSM 建单接口字段规范（docs/itsm-api.md）

本文件是 `internal/writeback/client.go` 请求体字段集的唯一规范来源。契约测试
`writeback_test.go` 会解析本文件的 `request_fields` 列表并与代码请求体字段集逐项比对，
防止文档与代码漂移。

## 接口

- 方法：`POST`
- 路径：`/api/v1/tickets`
- 完整地址：`{ITSM_BASE_URL}/api/v1/tickets`
- 鉴权头：`Authorization: bearer $ITSM_TOKEN`
- 幂等头：`Idempotency-Key: sha256(cluster_id|batch_date)`
- 内容类型：`Content-Type: application/json`

## request_fields

以下 7 个字段按固定顺序出现，缺一即拒绝发送：

1. `cluster_id` (string, 必填) — 症状簇稳定 ID，来自簇归并（Task 26）。
2. `symptom_class` (string, 必填) — 技术症状类，映射表口径。
3. `answer_text` (string, 必填) — 经人工确认的答复正文（可粘贴的一段中文）。
4. `evidence` (array, 必填) — 引用块，每项 `{ticket_id: string, line_no: int}`，行号为正整数。
5. `confirmed_by` (string, 必填) — 人工确认人（工号），由勾选人提供。
6. `confirmed_at` (string, 必填) — 人工确认时间，ISO8601（含时区）。
7. `batch_date` (string, 必填) — 批次日期 `YYYY-MM-DD`，参与幂等键计算。

## 响应字段

- `ticket_id` (string) — ITSM 建单号。
- `receipt_id` (string) — 回执号，写入 `writeback_receipts.json`。
- `status` (string) — `created` / `duplicate` / `rejected`。

## 错误码语义

| HTTP 状态 | 分类 | 处理 | 回执状态 |
|---|---|---|---|
| 2xx | 成功 | 记回执号 | `written` |
| 4xx（含 400/401/403/404/422） | client_error | 不重试 | `rejected` |
| 429 | client_error | 不重试（接口侧限流人工介入） | `rejected` |
| 5xx | server_error | 指数退避重试 2 次 | 超限 `failed` |
| 网络错误 / 超时 | unreachable / timeout | 指数退避重试 2 次 | 超限 `failed` |

## 凭据来源

`ITSM_BASE_URL` 与 `ITSM_TOKEN` 全部从环境变量读，不硬编码；缺失时客户端报错点名变量名，
不发出任何请求。测试使用本地 httptest 协议替身（仅测试层），真实 ITSM 端点本轮未实连。
