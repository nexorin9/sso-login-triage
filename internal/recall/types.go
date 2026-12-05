// Package recall 是核心差异化模块：多路召回（BM25 / 稠密 / 字面 + 标量过滤）+
// RRF 融合 + 可解释排序 + topK 截断。保留源产品「索引三件套 + reduce→order→slice」形态。
package recall

// Doc 一条可检索文档（来自历史工单处置或审计原文）。
type Doc struct {
	ID      string `json:"id"`
	Text    string `json:"text"`
	TicketID string `json:"ticket_id"`
	LineNo  int    `json:"line_no"`
	// SecurityClass 供排序严重度因子使用（R1）。
	SecurityClass string `json:"security_class"`
	// SymptomClass 症状类，供标量过滤收缩候选集。
	SymptomClass string `json:"symptom_class"`
	// SourceClass 判定来源类，供标量过滤。
	SourceClass string `json:"source_class"`
	// TerminalID 终端编号，供标量过滤。
	TerminalID string `json:"terminal_id"`
	// Timestamp 供时间邻近因子与标量过滤使用。
	Timestamp string `json:"timestamp"`
}

// Route 一路召回的来源标记。
type Route string

const (
	RouteBM25   Route = "bm25"
	RouteVector Route = "vector"
	RouteLiteral Route = "literal"
	RouteScalar Route = "scalar"
)

// Candidate 统一候选集元素：doc + 各路得分/名次/命中标记。
type Candidate struct {
	Doc       Doc                `json:"doc"`
	Scores    map[string]float64 `json:"scores"`
	Ranks     map[string]int     `json:"ranks"`
	HitRoutes []string           `json:"hit_routes"`
	Exact     bool               `json:"exact"`      // 字面命中加成标记（Task 18）
	RRFScore  float64            `json:"rrf_score"`
	FinalScore float64           `json:"final_score"`
	// 排序因子分解（Task 23）。
	Factors ScoreFactors `json:"factors"`
}

// ScoreFactors 三因子分解（可解释排序）。
type ScoreFactors struct {
	Severity float64 `json:"severity"`
	Hits     float64 `json:"hits"`
	Recency  float64 `json:"recency"`
	Weighted float64 `json:"weighted"`
}

// RouteStat 单路命中统计。
type RouteStat struct {
	Route     Route `json:"route"`
	Hits      int   `json:"hits"`
	HitRate   float64 `json:"hit_rate"`
	Overlap   int   `json:"overlap"`
	Available bool  `json:"available"`
	Reason    string `json:"reason,omitempty"`
}

// RetrieveResult 召回结果（空结果也要完整结构，不是空白页）。
type RetrieveResult struct {
	Candidates []Candidate `json:"candidates"`
	RouteStats []RouteStat `json:"route_stats"`
	Participating int       `json:"participating_routes"`
	Empty      bool         `json:"empty"`
	EmptyHint  string       `json:"empty_hint,omitempty"`
	NextAction string       `json:"next_action,omitempty"`
}
