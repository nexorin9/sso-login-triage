# 公开语料接入报告

生成时间：2026-11-26T04:48:36Z

模式：offline=true（true 表示至少一项走了本地缓存切片）

用途隔离：以下语料只在 tests/public/，供自由文本鲁棒性与字面查表校验，不进 tests/gold/，不参与任何准确率判定。

| 数据集 | 文件 | 行数 | 字节 | sha256 |
|---|---|---:|---:|---|
| LogHub 2.0（自由文本症状语料） | tests/public/loghub_auth_slice.log | 6 | 577 | 9c868e91428427ab4a616927c3afbb2d1eede3022473b24d77ccffbdb8c1f9fa |
| Microsoft Security Datasets（字面查表/去重校验） | tests/public/msft_security_slice.csv | 5 | 357 | d86fc833d16d919dd2279bc6a23fcafb45bf96cbde0a1086461a088aeb35cb6c |

数据规模：2 个文件，共 11 行。下载失败且无缓存时脚本非零退出，不会静默跳过。
