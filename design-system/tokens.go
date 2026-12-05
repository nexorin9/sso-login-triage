// Package designsystem 承载设计令牌的机器可读真源。
//
// 令牌文件与本文件同目录，go:embed 随二进制一起打包，
// 单二进制在任何目录下都能渲染，不依赖外部资源。
// 改令牌改 tokens.json，不改本文件。
package designsystem

import _ "embed"

// TokensJSON 是 design-system/tokens.json 的原文。
//
// 令牌真源由 uis/UI_BASELINE.md 约束；internal/render 读取它并映射成
// 终端 ANSI 序列与导出包样式变量，代码里不再出现裸色值。
//
//go:embed tokens.json
var TokensJSON []byte
