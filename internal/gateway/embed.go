// Package gateway · 批量 embedding 请求封装（Task 19）。
//
// 一次请求多条文本，返回向量数组。模型名与维度从配置读。
// Embed 的 HTTP 实现在 retry.go；本文件提供「按批次分块」与「维度校验」辅助，
// 保证向量不可得时由调用方（recall/vector.go）显式标 unavailable，不补零。
package gateway

import (
	"context"
	"fmt"
)

// EmbedBatch 分批取 embedding：每批最多 batchSize 条，避免单次请求体过大。
func (g *Gateway) EmbedBatch(ctx context.Context, texts []string, batchSize int) ([][]float64, error) {
	if batchSize <= 0 {
		batchSize = 32
	}
	out := make([][]float64, 0, len(texts))
	for start := 0; start < len(texts); start += batchSize {
		end := start + batchSize
		if end > len(texts) {
			end = len(texts)
		}
		resp, err := g.Embed(ctx, EmbedRequest{Input: texts[start:end]})
		if err != nil {
			return nil, err
		}
		if len(resp.Vectors) != end-start {
			return nil, &GatewayError{Class: ErrClassProtocol,
				Err: fmt.Errorf("embedding 返回向量数 %d 与输入 %d 不符", len(resp.Vectors), end-start)}
		}
		out = append(out, resp.Vectors...)
	}
	return out, nil
}

// VerifyDim 校验向量维度一致；不一致返回错误（该路标 unavailable）。
func VerifyDim(vectors [][]float64) (int, error) {
	if len(vectors) == 0 {
		return 0, fmt.Errorf("无向量")
	}
	d := len(vectors[0])
	if d == 0 {
		return 0, fmt.Errorf("向量维度为 0")
	}
	for i, v := range vectors {
		if len(v) != d {
			return 0, fmt.Errorf("第 %d 个向量维度 %d 与首个 %d 不符", i, len(v), d)
		}
	}
	return d, nil
}
