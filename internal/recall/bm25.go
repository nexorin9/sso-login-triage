// Package recall · BM25 倒排与打分（Task 17）。
//
// 自研 BM25，不用重型检索框架，保持单二进制。索引三件套分工：
// 写入器 NewBM25Index（分词 + 落倒排）→ 分析器链（ingest.NormalizeMessage + normalize.Tokenize）
// → 读取器 Search（打分取候选）。
package recall

import (
	"math"
	"sort"
	"strings"

	"sso-login-triage/internal/normalize"
)

// BM25 参数。
type BM25Params struct {
	K1           float64
	B            float64
	MaxDocRunes  int
}

// DefaultBM25Params k1=1.2 b=0.75，超长字段 4096 字符。
func DefaultBM25Params() BM25Params {
	return BM25Params{K1: 1.2, B: 0.75, MaxDocRunes: 4096}
}

// BM25Index 倒排索引：词 → 文档频率表；文档长度统计。
type BM25Index struct {
	params   BM25Params
	docs     []Doc
	postings map[string]map[int]int // term → docIdx → tf
	docLen   []int
	avgLen   float64
	Truncated int // 超长字段截断计数
	// 停用词集合：不进倒排词表（grep 断言）。
	stopTerms map[string]bool
}

// NewBM25Index 写入器：分词并落倒排。
func NewBM25Index(docs []Doc, params BM25Params) *BM25Index {
	if params.K1 <= 0 {
		params.K1 = 1.2
	}
	if params.B < 0 {
		params.B = 0.75
	}
	if params.MaxDocRunes <= 0 {
		params.MaxDocRunes = 4096
	}
	idx := &BM25Index{
		params: params, docs: docs, postings: map[string]map[int]int{},
		docLen: make([]int, len(docs)), stopTerms: map[string]bool{
			"的": true, "了": true, "在": true, "是": true, "我": true, "请": true,
		},
	}
	totalLen := 0
	for i, d := range docs {
		text := d.Text
		if len([]rune(text)) > params.MaxDocRunes {
			text = string([]rune(text)[:params.MaxDocRunes])
			idx.Truncated++
		}
		tokens := analyze(text)
		idx.docLen[i] = len(tokens)
		totalLen += len(tokens)
		for _, t := range tokens {
			if idx.stopTerms[t] {
				continue
			}
			if idx.postings[t] == nil {
				idx.postings[t] = map[int]int{}
			}
			idx.postings[t][i]++
		}
	}
	if len(docs) > 0 {
		idx.avgLen = float64(totalLen) / float64(len(docs))
	}
	return idx
}

// analyze 分析器链：归一 + 双路切分。
func analyze(text string) []string {
	return normalize.Tokenize(text).Tokens
}

// BM25Hit 一条命中与得分。
type BM25Hit struct {
	Doc   Doc
	Score float64
	Index int
}

// Search 读取器：BM25 打分取 topN。
func (idx *BM25Index) Search(query string, topN int) []BM25Hit {
	qterms := analyze(query)
	scores := map[int]float64{}
	n := float64(len(idx.docs))
	for _, term := range qterms {
		posting := idx.postings[term]
		df := len(posting)
		if df == 0 {
			continue
		}
		idf := math.Log(1 + (n-float64(df)+0.5)/(float64(df)+0.5))
		for docIdx, tf := range posting {
			dl := float64(idx.docLen[docIdx])
			denom := float64(tf) + idx.params.K1*(1-idx.params.B+idx.params.B*dl/math.Max(idx.avgLen, 1))
			scores[docIdx] += idf * (float64(tf)*(idx.params.K1+1)) / denom
		}
	}
	hits := make([]BM25Hit, 0, len(scores))
	for i, s := range scores {
		hits = append(hits, BM25Hit{Doc: idx.docs[i], Score: s, Index: i})
	}
	sort.Slice(hits, func(i, j int) bool {
		if math.Abs(hits[i].Score-hits[j].Score) < 1e-9 {
			return hits[i].Doc.ID < hits[j].Doc.ID // 稳定破平
		}
		return hits[i].Score > hits[j].Score
	})
	if topN > 0 && len(hits) > topN {
		hits = hits[:topN]
	}
	return hits
}

// Terms 倒排词表（供测试 grep 断言停用词不在其中）。
func (idx *BM25Index) Terms() map[string]bool {
	out := map[string]bool{}
	for t := range idx.postings {
		out[t] = true
	}
	return out
}

// PostingSize 倒排表词数。
func (idx *BM25Index) PostingSize() int { return len(idx.postings) }

// NormalizeQuery 供测试/调用方复用分析器。
func NormalizeQuery(q string) string { return strings.Join(analyze(q), " ") }
