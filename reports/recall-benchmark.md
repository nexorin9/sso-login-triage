## 召回质量 benchmark

回放集：金标准正例 20 例（tests/gold/cases.jsonl，人工标注）；语料：历史工单 10 条。
stress 生成数据不参与本判定。topK=4。

| 配置 | topK 命中数 | 命中率 | 门槛 |
|---|---|---|---|
| 仅 BM25 基线 | 17/20 | 0.850 | 参考 |
| 三路 RRF 融合 | 17/20 | 0.850 | ≥ 0.80 |

命中率差：0.000（融合 - BM25）。

BM25 未命中 case_id：GOLD-0007、GOLD-0008、GOLD-0009

融合未命中 case_id：GOLD-0007、GOLD-0008、GOLD-0009
