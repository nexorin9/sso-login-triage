# 取数适配层（ingest）

三种真实取数形态最终都产出同一个 `model.AuditEvent`（8 字段，`source_line_no` 仅文件路产生）。
`conformance_test.go` 用同一份 `tests/fixtures/sso_sample_12rows.csv` 走三条路，逐字段相等。

## 三形态对照

| 形态 | 现场来源 | 凭据 / 连接位 | 字段贴合度 | 编码 / 协议坑 | 失败路径 |
|---|---|---|---|---|---|
| 文件投递 | SSO/CAS 审计按日导出到目录 | `SSO_AUDIT_DIR` | 8/8（含物理行号） | GB18030/UTF-8 混编、列名变体、多表头、三时间戳 | 缺列→错态点名缺失列；编码不可判→提示 `--encoding`；空批次→empty 态；脏行/超长→计数留档 |
| 只读视图 | Oracle / SQL Server / PostgreSQL 审计视图 | `SSO_DB_DSN`（DBA 提供） | 7/8（无物理行号） | TOP/ROWNUM/LIMIT 方言分页、视图字段改名 | 权限不足→「只读账号无权限」；连不上→指向 DSN；列漂移→「期望列 X→实际列 Y」；单页失败→保留已完成页并标 partial |
| 正式接口 / syslog | SSO 厂商 REST API 或 RFC5424 前置机 | `SSO_API_BASE_URL` / `SSO_API_TOKEN` | 7/8（无物理行号） | 游标分页、429 Retry-After、RFC5424 STRUCTURED-DATA 缺字段 | 4xx 不重试（请求数 1）；5xx/超时退避重试 2 次；部分成功→保留分片 + 断点游标；幂等重投按 event_id 去重 |

## 关键纪律

- **编码探测失败不猜**：UTF-8 校验失败 → 试 GB18030（含替换符检测）→ 仍失败即报错并提示 `--encoding`；显式指定时不回落。
- **时间戳三种形态**：ISO8601 / `/Date(ms)/` / epoch ms，解析失败计入 `degraded` 并留原文，不猜测时间。
- **未知事件码不丢弃**：取数层只认字段，事件码语义由 `classify` 查表决定；未映射码进 `unmapped` 桶（R10）。
- **失败不产出空结果冒充成功**：缺列、无权限、连接失败都返回结构化错误，文案点名具体原因。

## 测试

```bash
go test ./internal/ingest/... -run FileAdapter
go test ./internal/ingest/... -run FileAdapterFailures
go test ./internal/ingest/... -run DbView
go test ./internal/ingest/... -run APIAdapter
go test ./internal/ingest/... -run Conformance
```
