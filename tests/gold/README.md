# 金标准标注规范（tests/gold）

本目录是本项目的**判得对**的唯一证据来源。判定内核（症状归类、召回、答复生成）
必须先在本目录的夹具上跑出混淆矩阵，再谈上线。

> **数据隔离**：本目录（`tests/gold/`）与 `tests/stress/` 物理分开。
> `tests/stress/` 由生成器造，只做规模与鲁棒性，**不得**参与准确率判定，
> 更不得用 stress 的结果声称准确率。

---

## 1. 目录内容

| 文件 | 作用 |
|------|------|
| `cases.jsonl` | 人工标注夹具，每行一条，含 64 例 |
| `archived_export_2026-11-19.csv` | 标注所依据的归档快照（早班审计导出，脱敏），64 行 + 表头；`source_line_no` 指向此文件的物理行号 |
| `cases.go` | 夹具结构定义与结构校验器（`LoadCases` / `Validate` / `LoadSnapshot`） |
| `load_test.go` | 结构与一致性测试（规模、负样本占比、必填字段、id 唯一、行号锚点、跨案例关系） |
| `baseline.md` | 人工基线口径与标注一致性统计，供后续 benchmark 任务对照 |

---

## 2. 字段说明

每行一个 JSON 对象：

| 字段 | 类型 | 说明 |
|------|------|------|
| `case_id` | string | `GOLD-0001` 起编号，唯一；被误判时按此 id 回报 |
| `input.event.timestamp` | string | 审计流水时间戳，混排 ISO8601 / `/Date(...)/` / epoch 毫秒三种形态 |
| `input.event.account_id` | string | 域账号主键。**仅**「账号主键歧义」样例允许为空或含多账号 |
| `input.event.client_ip` | string | 客户端 IP（脱敏占位段） |
| `input.event.terminal_id` | string | 终端 / 资产编号，仅次键 |
| `input.event.event_code` | string | 厂商事件码 |
| `input.event.outcome` | string | `FAIL` / `SUCCESS` |
| `input.event.raw_message` | string | 厂商原始报文片段 |
| `input.event.source_line_no` | int | 归档快照的物理行号（表头是第 1 行，首条数据是第 2 行） |
| `input.一线原话` | string | 报障群里的原话，含科室与口语；**语义归簇的主要线索** |
| `expected_cluster` | string | 期望归属的技术症状类；「不应归簇」的样例一律为空串 |
| `expected_source_class` | string | 判定来源类，见第 4 节 |
| `expected_basis` | string | 判定依据：命中哪条规则、哪份映射表、哪句原话 |
| `expected_candidates` | array | 两类均可解释时给出的两个候选；其余情况为空数组 |
| `is_negative` | bool | 是否负样本（不该产出普通症状簇答复） |
| `negative_kind` | string | 负样本子类；正样本为空串 |
| `annotator` | string | 标注人角色代号：`support-a` / `support-b` / `vendor-eng` |
| `agreement` | string | 一致性：`2of2`（两人一致）或 `2of3_arbitrated`（分歧由第三人仲裁） |

---

## 3. 标注规范（怎么标）

1. **先看事件，再读原话，最后才看事件码**。
   事件码是厂商的视角，原话是一线的视角；两者冲突时以「一线实际遇到什么」为准，
   并把冲突写进 `expected_basis`。冲突无法消解时归「应判错边界」类，不下结论。
2. **账号主键是 `account_id`**（工号 / 域账号）。终端编号只是次键。
   同一终端出现两个账号、或账号字段为空 / 含多个账号，一律**拒判**，不猜是谁。
3. **安全类单列**。认证失败 / 越权 / 账号异常类（`credential_misuse`、`unauthorized`、
   `account_anomaly`）不得与「密码输错」合并到同一症状簇，标注时分开写。
4. **判不了就写判不了**。两类都能解释时写 `expected_candidates` 两个候选，
   不挑一个当答案。判不了的现象不硬套进任何症状类。
5. **依据必须可复核**：`expected_basis` 要写清命中了哪个事件码、哪份映射表版本、
   原话里的哪个关键词。写不出依据的样例不入库。
6. **不造数据**：账号、IP、终端均为脱敏占位；不写入任何患者可识别信息。

---

## 4. 判定来源类（`expected_source_class`）

| 取值 | 含义 | 期望行为 |
|------|------|----------|
| `audit_log` | 仅凭审计流水的确定性字段即可判定 | 归入 `expected_cluster` 并出答复 |
| `audit_plus_ticket` | 需结合历史工单处置佐证 | 归入 `expected_cluster` 并出答复（引用须绑定历史工单号） |
| `unmapped` | 事件码未在映射表出现 | 进 `unmapped` 桶交人工，**不进任何症状簇**（R10） |
| `rejected` | 实体绑定不成立或歧义 | 拒判，不猜、不并簇（R5 / R4） |
| `uncertain` | 两类均可解释 | 给两个候选并标 `uncertain`，**不下结论** |
| `needs_local_confirmation` | 跨科室同义 | 保留候选簇并标 `needs_local_confirmation`，不下结论 |
| `normal` | 非登录失败事件（`outcome=SUCCESS`） | 进 `normal` 桶，不进聚类也不产答复 |

**normal 桶的判据是 `outcome=SUCCESS`**，与事件码是否登记在映射表里无关；
`outcome` 非成功且事件码未登记，才进 `unmapped` 桶。

---

## 5. 负样本收录标准（六大类）

负样本是本夹具的主体：**34 / 64 = 53.1%**。只喂正例等于自己给自己判卷。

| # | 类别 | `negative_kind` | 收录标准 | 本轮条数 |
|---|------|-----------------|----------|----------|
| 一 | 应判不出 | `unmapped_event_code` | 事件码未在映射表出现，无论原话像什么，都只能交人工 | 8 |
| 二 | 应拒判 · 账号主键歧义 | `ambiguous_account` | `account_id` 为空、或一格里含多个账号，主键不成立 | 2 |
| 三 | 应拒判 · 同终端多账号 | `multi_account_on_terminal` | 同一 `terminal_id` 在本批映射到 ≥2 个账号 | 2 |
| 四 | 应拒判 · 跨终端并发共用 | `concurrent_shared_account` | 同一账号在时间窗内于 ≥2 个终端出现成功认证，独立成簇并标「疑似共用，请核实」 | 2 |
| 五 | 应判错边界 | `confusable_boundary` | 两类都能解释（验证码 vs 密码、密码错 vs 账号锁、权限不足 vs 认证失败、票据过期 vs 会话超时），给两个候选不下结论 | 8 |
| 六 | 歧义与混入 | `cross_dept_synonym` / `normal_login_mixed_in` | 同一句抱怨在两个科室含义不同（保留候选簇并标 `needs_local_confirmation`）；或导出里混入正常登录记录 | 8 + 4 |

> 第六类含两个 `negative_kind` 取值，故全集合计 7 个 `negative_kind`；
> `load_test.go` 按上表逐类设条数下限，缺任一类即测试失败。

**跨案例关系可核对**（`load_test.go` 逐条断言）：

- 同终端多账号的两条样例在归档快照里确实共用一个 `terminal_id`；
  其余样例的终端在快照里都只对应一个账号——多账号判据因此是有意义的，不是随手标的。
- 并发共用的两条样例在快照里确实能找到窗口内 ≥2 个终端的成功认证；
  那 4 条成功认证行本身就是「正常登录混入」类的样例。
- 应判不出的 8 个事件码确实不在 `configs/cluster_map.yaml` 里；
  其余样例的事件码确实在表里。

---

## 6. 角色分工与仲裁流程

| 角色 | 代号 | 职责 |
|------|------|------|
| 信息科一线支持岗（主） | `support-a` | 出题与首轮标注：给事件、给原话、给期望结论与依据 |
| 信息科一线支持岗（副） | `support-b` | 独立盲标：不看 `support-a` 的结论，另起一份 |
| 集成商工程师 | `vendor-eng` | 复核：只看厂商事件码与报文语义，确认事件码翻译无误 |

仲裁流程：

1. 两人独立标注 → 一致（`agreement=2of2`）→ 入库。
2. 不一致 → 第三人（`vendor-eng`）独立看原始材料 → 少数意见 → 仲裁（`agreement=2of3_arbitrated`），
   并把**分歧理由**写进 `expected_basis`（例如「事件码指向 X，原话指向 Y，两类均可解释，
   归入应判错边界类，给两个候选不下结论」）。
3. 仲裁后仍无共识的样例**不入库**，改写问题描述后重新出题。
4. 争议集中在两类症状之间的样例（`confusable_boundary`、`cross_dept_synonym`），
   这两类的仲裁比例明显高于正例——这是预期现象，不是标注质量问题。

---

## 7. 指标口径（本目录为后续评估的契约）

判定内核的评估跑在本夹具上，输出 `reports/gold-matrix.json` 与 `reports/gold-matrix.md`：

| 指标 | 口径 | 门槛 |
|------|------|------|
| 簇归属 precision | 系统归了簇的样例里，归对的比例 | ≥ 0.90 |
| 簇归属 recall | 30 条可判定样例里归对的比例 | ≥ 0.85 |
| 拒判率 | 应拒判 / 应判不出 / 正常登录的样例被强行归进普通症状簇的比例 | **= 0**（硬门槛） |
| 不下结论率 | `uncertain` / `needs_local_confirmation` 样例被给了单一结论的比例 | **= 0**（硬门槛） |

误判清单按 `case_id` 逐条列出，并标注触发的规则编号，**用于改规则而不是放宽门槛**。

---

## 8. 标注来源与效力声明

- **来源**：本夹具由实现方按本规范**逐条拟制**（simulated annotation）：事件、话术、
  期望结论与依据都是一条条拟出来的，不调用任何判定引擎，也不由映射表反推标签。
  归档快照 `archived_export_2026-11-19.csv` 是这些标注的载体，供行号锚点核对。
- **效力**：本轮**尚未**经院内三人独立复核。因此夹具可以支撑
  「规则与标注自洽」的回归（改规则必须改标注、改标注必然触发失败），
  **但不能**作为临床性能结论对外引用。
- **接入条件**：院内按第 6 节流程完成一轮独立标注后，
  以院内标注覆盖 `cases.jsonl`，`expected_cluster` 与 `expected_source_class` 保持同一口径，
  评估门槛（precision ≥ 0.90 / recall ≥ 0.85 / 拒判率 = 0）即可直接沿用。
- **修改纪律**：改标注必须同步改 `cases.jsonl` 与归档快照两处，并重跑
  `go test ./tests/gold/...`；不许为了让实现通过而单方面放宽夹具。

---

## 9. 怎么跑

```bash
cd sso-login-triage
go test ./tests/gold/... -v
```

测试覆盖：规模与负样本占比、必填字段、id 唯一、负样本子类条数下限、
行号锚点回源、终端账号绑定、并发共用证据、事件码与映射表对齐，
以及校验器对四类坏夹具确实报错（规模不足 / 占比不足 / 字段为空 / id 重复）。
