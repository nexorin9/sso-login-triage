# 统一身份登录故障检索

一线说「我登不进去」，把当日的统一身份登录失败流水交给一条命令，即可得到按症状分组的答复草稿：每组三个最可能原因、一句能直接发回企业微信群的话，以及支撑它的历史工单号和原始日志行号。

**它是什么**：信息科一线支持岗的批处理工具。Go 单二进制，无 HTTP 服务面、无常驻端口、无外部存储。
**什么时候用**：每个工作日早班，一次性处理当日 20 至 60 条「登不进去」报障，早会前拿到答复包。
**和现有做法的区别**：不再翻三四个日志文件按时间人工比对，也不凭回忆拼答案；每条结论都带原始日志行号，当场可核。

## 适用场景 / 目标岗位

| 岗位 | 什么时候用 | 得到什么 |
|------|------------|----------|
| 信息科一线支持岗 | 早班处理当日登录报障 | 按症状分组的答复包，每条带账号、事件码、症状类、证据与源行号 |
| 早会主持人 | 早会当场回应一线提问 | 可直接粘贴的答复草稿，一句话说明大概率原因与先做什么 |
| 信息科主管 | 判断是零散故障还是集中爆发 | 每个症状簇的条数、时间跨度、参与账号数 |
| 统一身份系统管理员 | 换了 SSO 版本、厂商事件码变了 | 院内自维护的事件码映射表，带版本号与更新时间，换表不用重编 |
| 安全管理岗 | 出现账号在多终端被使用的疑点 | 安全类症状单独成簇并标转信息安全岗，不与密码输错混在一起 |

## 能力要点

- **把翻日志加问同事的二十多分钟压到一条命令**。读流水、归一、聚簇、三路召回、排序、生成答复，一条 `run` 贯通。
- **每条结论都带得回源行**。答复里的引用行号就是源 CSV 的物理行号；引用校验会逐条回查，对不上即拒绝渲染。
- **认得出「以前没见过」和「见过但没记录」**。映射表未收录的事件码单独进未映射清单交人工，不塞进任何症状类。
- **现场脏数据不装作干净**。编码判不出来、必填列对不上、时间戳坏掉的行都点名报出原因与行号，不静默补空。
- **答复永远等人确认**。系统建议不自动推进业务状态，写回工单必须带人工确认信息，缺一即拒。
- **模型不在也能用**。模型网关不可达时自动降级为检索直出，只出症状簇与 topK 原文，不写回，产物仍齐全。

## 快速开始

### 依赖

- Go 1.22 及以上，只依赖标准库与 `golang.org/x/text`、`gopkg.in/yaml.v3`
- 无需数据库、消息中间件、容器或常驻端口
- macOS / Linux 直接运行；Windows 建议用 WSL

### 安装

```bash
# 取代码并进入产品目录
git clone <仓库地址> && cd sso-login-triage

# 拉依赖（离线环境可先准备好模块缓存）
go mod download

# 编出单二进制
go build -o bin/sso-triage ./cmd/sso-triage

# 看子命令与参数
./bin/sso-triage --help
```

### 配置

凭据类配置全部从环境变量读，不落配置文件、不硬编码密钥。复制 `.env.example` 为 `.env` 后按院内实际值填写。

```bash
export SSO_AUDIT_DIR=/data/sso/audit
export TICKET_EXPORT_DIR=/data/sso/tickets
export SSO_TRIAGE_OUT=./out
# 模型与 ITSM 凭据按院内实际填；缺凭据时命令会点名变量名与提供方
```

### 构建与验证

```bash
go build ./... && go vet ./...
go test ./...
./scripts/verify_slice.sh 2026-11-19
./scripts/verify.sh
```

### 主命令速查

```bash
# 跑一个批次：九段管道一次贯通，落五件产物
go run ./cmd/sso-triage run --audit-dir tests/samples --tickets tests/fixtures --date 2026-11-19 --out ./out

# 指定编码（自动探测失败时）
go run ./cmd/sso-triage run --audit-dir "$SSO_AUDIT_DIR" --date 2026-11-19 --out ./out --encoding gb18030

# 只重建索引，不产答复不写回
go run ./cmd/sso-triage reindex --audit-dir tests/samples --date 2026-11-19

# 体检：未映射事件码、未命中词表、映射表版本、分词降级
go run ./cmd/sso-triage doctor --audit-dir tests/samples --batch 2026-11-19
```

## 命令 / API / 配置说明

### 关键配置项

| 参数 | 默认值 | 说明 |
|------|--------|------|
| `--audit-dir` | `SSO_AUDIT_DIR` | 审计流水目录，读取目录下全部 CSV/TSV 文件 |
| `--tickets` | `TICKET_EXPORT_DIR` | 历史工单导出目录，供三路召回与引用绑定 |
| `--date` | 当天 `YYYY-MM-DD` | 批次日期，按北京时间归属；不属于该日期的行计数上报但不入批 |
| `--out` | `SSO_TRIAGE_OUT` 或 `./out` | 产物根目录，批次子目录自动创建 |
| `--audit-mode` | `file` | 取数形态，可选 `file` / `dbview` / `api` |
| `--encoding` | 自动探测 | 强制指定 `utf-8` 或 `gb18030`；探测不出来时报错并提示此参数 |
| `--top-k` | 8 | 每条答复保留的候选条数 |
| `--map` | `configs/cluster_map.yaml` | 事件码映射表，缺 `version` / `updated_at` / `event_codes` 即报错 |

### 环境变量

| 变量 | 默认值 | 提供方 |
|------|--------|--------|
| `SSO_AUDIT_DIR` | 无 | 信息科审计日志管理员 |
| `TICKET_EXPORT_DIR` | 无 | 信息科工单系统管理员 |
| `SSO_ENCODING` | 自动探测 | 取数文件实际编码 |
| `SSO_DB_DSN` | 无 | 信息科数据库管理员，供 `dbview` 形态使用 |
| `SSO_API_BASE_URL` / `SSO_API_TOKEN` | 无 | 统一身份平台接口负责人，供 `api` 形态使用 |
| `ITSM_BASE_URL` / `ITSM_TOKEN` | 无 | 信息科 ITSM 管理员，写回必需 |
| `MODEL_BASE_URL` / `MODEL_API_KEY` / `MODEL_NAME` | 无 | 院内模型服务运维，缺一即走降级路径 |
| `MODEL_TIMEOUT_MS` | 30000 | 院内模型服务运维 |
| `SSO_TRIAGE_OUT` | `./out` | 运行参数 |

### CLI 子命令

| 命令 | 用途 | 关键参数 |
|------|------|----------|
| `run` | 九段全链路，落答复包、台账、回执、trace 与模型审计 | `--audit-dir` `--tickets` `--date` `--out` `--audit-mode` `--top-k` |
| `reindex` | 只重建 BM25、字面表与召回缓存，不产答复不写回 | `--audit-dir` `--date` `--tickets` |
| `writeback` | 只写回已人工确认的簇，幂等键与回执库照旧 | `--batch` `--out` `--confirmed` |
| `doctor` | 输出未映射事件码、未命中词表、映射表版本、分词降级与停用词覆盖 | `--batch` `--audit-dir` |

### 错误与降级

| 场景 | 表现 | 处理方式 |
|------|------|----------|
| 必填列缺失 | 错态列出缺失列名、实际列名与下一步动作 | 换取数口径或表头后重跑 |
| 编码判不出来 | 报错提示无法判定编码并给出 `--encoding` 用法 | 显式指定 `utf-8` 或 `gb18030`，不猜 |
| 行内账号含控制字符 | 该行计入脏行，理由写一行出现多个账号并给行号 | 交人工核对，不猜哪个账号是真的 |
| 字段数与表头不一致 | 该行计入脏行并给行号 | 不补空列不丢列，整行拦下 |
| 时间戳无法解析 | 该行计入降级，摘要写明行号，批次标 degraded | 不猜时间，原文留在降级清单 |
| 事件码未收录 | 不进症状簇，单独进未映射清单 | `doctor` 清单供补映射表 |
| 取数目录无 CSV/TSV | 错态说明目录内没有可读文件 | 核对 `--date` 与取数目录 |
| 模型不可达或限流 | 降级态显示本批答复未经模型生成 | 走检索直出，本批不触发写回；模型恢复后重跑 |
| 回执里有患者标识 | 拒绝导出并报出命中文件与字段 | 先清理源数据，不静默删除后照常导出 |

### 对接现有系统

入站有三种真实取数形态，统一产出同一份内部事件结构（账号、终端、事件码、时间戳、原始报文、源行号），下游判定不区分数据从哪来：

| 形态 | 现场来源 | 说明 |
|------|----------|------|
| 文件投递 | SSO/CAS 审计日志按小时或按日导出到目录 | GB18030 探测、列名变体、多表头、脏行与降级计数、三种时间戳形态 |
| 只读数据库视图 | 院内审计日志库的只读视图 | `database/sql` 加方言分页，列名漂移与权限失败分类报错 |
| 正式接口 / 前置机 | SSO 厂商审计查询 REST 接口或 RFC5424 syslog 前置机 | 游标分页、429 退避、部分成功、断点续跑、重投去重 |

出站写回 `POST {ITSM_BASE_URL}/api/v1/tickets`，带 bearer 凭据与 `Idempotency-Key` 头。请求字段规范见 `docs/itsm-api.md`，契约测试会核对文档字段集与代码字段集一致。

## 典型场景

### 场景 1：早班一次性处理当日登录报障

先看摘要确认取数没出岔子，再摊开台账按簇答复。

```bash
go run ./cmd/sso-triage run --audit-dir "$SSO_AUDIT_DIR" --tickets "$TICKET_EXPORT_DIR" --date 2026-11-19 --out ./out
cat out/2026-11-19/answers.md
column -s, -t out/2026-11-19/clusters.csv | less -S
```

产出是一份可粘贴的答复包与一份可点回源行的症状簇台账，早会材料直接引用其中的证据。

### 场景 2：doctor 排查未映射事件码与未命中词表

换版本后先体检，再决定补映射表还是补同义词。

```bash
go run ./cmd/sso-triage doctor --audit-dir "$SSO_AUDIT_DIR" --batch 2026-11-19
go run ./cmd/sso-triage reindex --audit-dir "$SSO_AUDIT_DIR" --date 2026-11-19
```

输出含未映射事件码清单、未命中词表、映射表 `version` 与 `updated_at`、分词降级条数与停用词覆盖。

### 场景 3：writeback 写回工单并拿回执号

只有人工勾选确认后才写回，程序不会自动推进状态。

```bash
export ITSM_BASE_URL=https://itsm.internal.example
export ITSM_TOKEN=<由信息科 ITSM 管理员提供>
go run ./cmd/sso-triage writeback --batch 2026-11-19 --out ./out --confirmed <工号>
cat out/2026-11-19/writeback_receipts.json
```

未带 `--confirmed` 时命令以非零码退出并说明原因，且不发出任何 HTTP 请求。同一簇同批次重跑命中幂等键，记 `skipped_duplicate`，不产生第二份工单。

### 场景 4：换了 SSO 版本，事件码全变了

改 `configs/cluster_map.yaml`，带上新的 `version` 与 `updated_at`，重跑即可，不改代码。

```bash
vim configs/cluster_map.yaml
go run ./cmd/sso-triage run --audit-dir "$SSO_AUDIT_DIR" --date 2026-11-19 --out ./out
```

摘要里的映射表版本号与更新时间随之变化；新事件码不再落到未映射清单里。

## 输出样例

### 答复包 `out/<批次>/answers.md`

真实运行片段，IP 末段已置 0：

```markdown
## 1. 簇 password_error-16a33afab4d7b675

症状类：password_error

可粘贴回复：

这类登录问题常见原因：连续 3 次密码错误、用户输入的密码与系统记录不一致；请先按历史处置重试，仍不行请转对应岗位。

引用：

- 工单 审计流水 · 源行 5：连续 3 次密码错误
- 工单 TK-0021 · 源行 4：用户输入的密码与系统记录不一致
```

### 症状簇台账 `out/<批次>/clusters.csv`

UTF-8 with BOM，Excel 直接打开不乱码，表头固定为八列白名单字段：

```csv
账号,终端,事件码,症状类,答复摘要,证据,状态,时间
lisi,PC-DOC-01,PASSWORD_MISMATCH,password_error,连续三次密码错误触发锁定,5 条,待确认,2026-11-19T08:12:03+08:00
wangwu,PC-NURS-07,PASSWORD_MISMATCH,password_error,核对输入法与大小写,4 条,待确认,2026-11-19T08:14:03+08:00
```

另有 `verdicts.csv` 保留逐条判定与 `source_line_no`，供早班点回源文件核对。

### 终端批次摘要

```text
△ 降级 批次 2026-11-19
本批答复未经模型生成（answer_source=retrieval_only），只出症状簇与 topK 原文，不写回。
下一步：模型恢复后重跑 run；本批不触发 writeback
批次 2026-11-19：流水 7 条 · 症状簇 2 个 · 耗时 3ms
四路分流：簇 2 / 拒判 4 / 未映射 1 / 正常 0
```

摘要里的三个数字是给早会用的口径：读了多少行、分成几簇、各分流桶各有多少条。

### 实测证据文件

- 终端主屏：[`docs/screenshots/01-cli-main.png`](docs/screenshots/01-cli-main.png)
- 答复包页面：[`docs/screenshots/02-answer-pack.png`](docs/screenshots/02-answer-pack.png)
- 症状簇台账：[`docs/screenshots/03-clusters-table.png`](docs/screenshots/03-clusters-table.png)
- 空态：[`docs/screenshots/04-empty.png`](docs/screenshots/04-empty.png)
- 错态：[`docs/screenshots/05-error.png`](docs/screenshots/05-error.png)
- 降级态：[`docs/screenshots/06-degraded.png`](docs/screenshots/06-degraded.png)

每张截图的触发命令与日期见 `docs/screenshots/README.md`，全部为真实运行截取。

## 概念 / 实测对照

### 视觉目标

结构化视觉目标卡见 `docs/concepts/visual-target.md`。

| 画面 | 设计意图 |
|------|----------|
| 终端主屏 | 一屏一个主角，结论与证据同屏出现，状态用颜色加文字标签双编码 |
| 导出答复包 | 答复正文是主角，簇标题是导航，引用块是背书，状态行是脚注 |
| 六态齐备 | 正常、空、错、降级、待确认、已写回，空态与错态必须给下一步动作 |
| 三档宽度 | 80 / 100 / 120 列下表格不溢出，列宽不足截断并加省略号 |

### 实测证据

六张截图均为真实运行产物。终端输出在无颜色终端下走纯文本标记，着色模式下语义色一律来自设计令牌，仓库内没有散落的裸色值。

## 架构与数据流

```
 输入源三种形态                 九段串行管道                    产物与外发
 ┌──────────────┐
 │ 文件投递 CSV │ ─┐
 │ 只读库视图   │ ─┼→ ingest → normalize → cluster → recall
 │ REST /syslog │ ─┘                → fuse → rank → slice → answer → writeback
 └──────────────┘                              │              │
                                               ▼              ▼
                              answers.md / clusters.csv / writeback_receipts.json
                              trace.jsonl / model_calls.jsonl    │
                                                                ▼
                                          ITSM 幂等建单（需人工确认）
```

每段一个节点，串行推进，节点报错即停；阶段耗时超阈值写 stall 记录到 trace，不中断流程。`trace.jsonl` 只增不改，同批次重跑追加，不覆盖历史。

### 关键不变量

- **行号锚点不可漂移**：引用行号恒等于记录在该源文件中的物理行号，引用校验逐条回查。
- **账号是主键，终端只是次键**：同一终端出现多个账号一律拒判，账号为空同样拒判。
- **不静默改数据**：脏行、降级行、未映射事件码都有明确计数与清单，一条都不会被悄悄丢掉或补空。
- **等保互斥**：安全类症状单列并标转信息安全岗，不与密码输错合并。
- **人工确认闸门**：未带 `confirmed_by` 与 `confirmed_at` 一律拒绝写回，模型输出永不改业务状态。
- **写回幂等**：幂等键为 `sha256(cluster_id|batch_date)`，命中记 `skipped_duplicate`。
- **导出白名单**：只导出账号、终端、事件码、症状类、答复摘要、证据、状态、时间；患者标识命中即拒导出。
- **映射表可热更**：`version` 与 `updated_at` 随表走，换表不改代码。

## 安全与合规边界

- 本工具不做认证与授权本身，只读统一身份审计流水、只解释失败事件，不替系统放行任何账号。
- 安全类症状不由本工具下结论，只标转出提示。
- 导出产物只含域账号、终端编号、事件码与依据片段，IP 末段掩码；患者标识正则扫描命中即拒绝导出并报出文件与字段。
- 模型审计只存提示词哈希，不落提示词原文与患者可识别内容。
- 写回需要人工确认，失败簇记原因与重试次数，不因一簇失败把整批标成失败。

## 验收与自检

| 验收项 | 命令 | 期望结果 |
|--------|------|----------|
| 单元测试与静态检查 | `go build ./... && go vet ./... && go test ./...` | 全绿 |
| 端到端竖切 | `./scripts/verify_slice.sh` | 行号锚点、时间戳等价、脏数据可见四项断言通过 |
| 端到端验收 | `./scripts/verify.sh` | build / config / run / artifacts / tests 五步均 PASS，报告落盘 |
| 召回 benchmark | `go test ./internal/recall/...` | 三路融合命中率不低于 0.80，报告落盘 |
| 判定三指标 | `go test ./internal/eval/...` | precision ≥ 0.90、recall ≥ 0.85、拒判率 = 0 |
| 写回契约 | `go test ./internal/writeback/...` | 成功、幂等重跑、单簇失败、未确认拒绝四类通过 |
| 规模验证 | `go test ./tests/stress/...` | 500 行耗时 ≤ 30 秒，内存增长比低于线性基准 |
| 公开语料隔离 | `./scripts/fetch_public_corpora.sh --offline` | 离线缓存可用，语料只在 `tests/public/` |

公开语料只用于自由文本鲁棒性与字面查表校验，不参与任何准确率判定，报告见 `reports/public-corpora.md`。规模验证报告见 `reports/perf.md`，混淆矩阵见 `reports/gold-matrix.md`。

## 项目结构

```
sso-login-triage/
├── cmd/sso-triage/          # CLI 入口：run / reindex / writeback / doctor
├── internal/
│   ├── model/               # 统一事件、症状簇、答复与状态常量
│   ├── ingest/              # 三形态 adapter、编码探测、归一去重、工单解析
│   ├── classify/            # 映射表、簇归并、互斥、拒判、四路分流、有界语义归簇
│   ├── recall/              # BM25、稠密向量、字面表、标量位图、RRF、排序、topK
│   ├── gateway/             # OpenAI-compatible 网关、重试、审计、结构化输出
│   ├── answer/              # 答复生成、引用校验、不下结论、降级
│   ├── writeback/           # ITSM 客户端、幂等回执、状态机、重试与部分失败隔离
│   ├── pipeline/            # 九段节点契约、串行推进、停滞检测、trace
│   ├── render/              # 设计令牌、终端六态、导出包与脱敏
│   └── config/              # 环境变量配置面与校验
├── configs/cluster_map.yaml # 院内维护的事件码映射表，带版本与更新时间
├── design-system/           # 设计令牌真源与 CSS 副本
├── docs/                    # 设计说明、ITSM 字段规范、实测截图
├── reports/                 # 召回 benchmark、混淆矩阵、性能与验收报告
├── scripts/                 # 公开语料接入、竖切自检、端到端验收
├── tests/
│   ├── fixtures/            # 审计与工单样例
│   ├── gold/                # 金标准夹具，判得对的唯一证据
│   ├── public/              # 公开语料最小缓存切片，不参与准确率
│   ├── samples/             # 真实形态流水样例
│   └── stress/              # 压力集生成器与数据
├── .env.example             # 全部环境变量样例，不含真实密钥
└── README.md
```

## License

MIT

---

## 关注我们

欢迎扫码关注公众号，获取项目更新与交流加群：

![关注我们](qrcode.jpg)