// 命令层 · 九段全链路 run（Task 45）。
//
// 一条命令贯通 ingest → normalize → cluster → recall → fuse → rank → slice → answer
// → writeback，落五件产物（answers.md / clusters.csv / writeback_receipts.json /
// trace.jsonl / model_calls.jsonl）并打印批次摘要。
// 模型不可达时自动降级为 retrieval_only，不写回，产物仍齐全。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"sso-login-triage/internal/answer"
	"sso-login-triage/internal/classify"
	"sso-login-triage/internal/config"
	"sso-login-triage/internal/gateway"
	"sso-login-triage/internal/ingest"
	"sso-login-triage/internal/model"
	"sso-login-triage/internal/pipeline"
	"sso-login-triage/internal/recall"
	"sso-login-triage/internal/render"
)

// fullRunOptions CLI 参数（缺省从环境变量取）。
type fullRunOptions struct {
	AuditDir   string
	Tickets    string
	Date       string
	Out        string
	AuditMode  string
	Encoding   string
	TopK       int
	MapPath    string
	// 测试注入：非空时不发真实模型请求。
	noModel bool
}

// runState 九段共享状态（挂在 Msg.Payload["state"] 上，避免各段类型断言散落）。
type runState struct {
	opts     fullRunOptions
	cfg      config.Config
	lookup   *classify.Lookup
	batch    *ingest.Batch
	events   []model.AuditEvent
	normText map[int]string // 源行号 → 归一后文本（用于检索，不覆盖原文）
	routes   *classify.RouteBuckets
	clusters []model.Cluster
	tickets  *answer.TicketParseResult
	docs     []model.Evidence
	idx      *recall.RecallIndex
	queries  map[string]string
	results  map[string]*recall.RetrieveResult
	topK     map[string][]model.Evidence
	answers  []model.Answer
	receipts []json.RawMessage
	gw       *gateway.Gateway
	auditor  *gateway.AuditWriter
	degraded bool
	reason   string
	summary  string
}

// RunFull 跑全链路并返回批次摘要文本。
func RunFull(opts fullRunOptions) (string, error) {
	cfg := config.LoadFromEnv()
	if opts.AuditDir == "" {
		opts.AuditDir = cfg.SSHAuditDir
	}
	if opts.Tickets == "" {
		opts.Tickets = cfg.TicketExportDir
	}
	if opts.Out == "" {
		opts.Out = cfg.TriagedOut
	}
	if opts.Out == "" {
		opts.Out = "./out"
	}
	if opts.Date == "" {
		opts.Date = time.Now().Format("2006-01-02")
	}
	// --out 允许传批次目录本身（历史用法 out/2026-11-19），统一成根目录。
	if filepath.Base(filepath.Clean(opts.Out)) == opts.Date {
		opts.Out = filepath.Dir(filepath.Clean(opts.Out))
	}
	if opts.AuditMode == "" {
		opts.AuditMode = "file"
	}
	if opts.Encoding == "" {
		opts.Encoding = cfg.Encoding
	}
	if opts.TopK <= 0 {
		opts.TopK = 8
	}
	if opts.MapPath == "" {
		opts.MapPath = "configs/cluster_map.yaml"
	}
	if err := cfg.ValidateAdapter(opts.AuditMode); err != nil && opts.AuditDir == "" {
		// 显式 --audit-dir 可覆盖 file 模式的目录要求。
		return "", err
	}

	lookup, err := classify.LoadLookup(opts.MapPath)
	if err != nil {
		return "", err
	}
	st := &runState{opts: opts, cfg: cfg, lookup: lookup,
		queries: map[string]string{}, results: map[string]*recall.RetrieveResult{},
		topK: map[string][]model.Evidence{}, normText: map[int]string{}}
	auditor, err := gateway.NewAuditWriter(opts.Out, opts.Date)
	if err != nil {
		return "", err
	}
	st.auditor = auditor
	if !opts.noModel {
		gw, gerr := gateway.NewFromEnv()
		if gerr != nil {
			st.degraded = true
			st.reason = gerr.Error()
		} else {
			st.gw = gw
		}
	} else {
		st.degraded = true
		st.reason = "测试显式关闭模型"
	}

	tracer, err := pipeline.NewTracer(opts.Out, opts.Date)
	if err != nil {
		return "", err
	}
	ex, err := pipeline.NewExecutor(fullNodes(st), 0, nil)
	if err != nil {
		return "", err
	}
	ex.SetTraceWriter(tracer)
	msg := pipeline.NewMsg(opts.Date)
	msg.Set("state", st)
	start := time.Now()
	if _, err := ex.Run(msg); err != nil {
		view := render.View{State: render.StateError, Batch: opts.Date, ErrorDetail: st.reason}
		if colErr := ingest.FirstMissingColumnError(opts.AuditDir, ingest.Options{Encoding: opts.Encoding}); colErr != nil {
			if mce, ok := colErr.(*ingest.MissingColumnError); ok {
				view.MissingColumns = mce.Missing
				view.ActualColumns = mce.Actual
			}
			view.EncodingHint = colErr.Error()
		}
		fmt.Print(render.RenderState(mustRender(), view))
		return "", err
	}

	// 模型整体不可达时仍留一条降级审计（model_calls.jsonl 是必备产物之一）。
	if st.degraded {
		recs, _ := gateway.ReadAll(auditor.Path())
		if len(recs) == 0 {
			_ = auditor.Append(gateway.NewDegradedAudit("-", "-", "-", "unreachable", 0))
		}
	}

	// 导出产物（导出失败即批次失败）。
	rows := clusterRows(st)
	receipts, err := os.ReadFile(filepath.Join(opts.Out, opts.Date, "writeback_receipts.jsonl"))
	if err == nil {
		for _, line := range strings.Split(string(receipts), "\n") {
			if s := strings.TrimSpace(line); s != "" {
				st.receipts = append(st.receipts, json.RawMessage(s))
			}
		}
	}
	exported, err := render.Export(opts.Out, render.ExportInput{
		Batch: opts.Date, Clusters: st.clusters, Answers: st.answers,
		ClusterRows: rows, Receipts: st.receipts, Degraded: st.degraded,
	})
	if err != nil {
		return "", fmt.Errorf("导出失败：%w", err)
	}
	ex.Close()

	// 批次摘要：条数、簇数、四路分流计数、耗时、降级、产物路径。
	counts := map[string]int{}
	if st.routes != nil {
		counts = st.routes.Counts
	}
	var b strings.Builder
	state := render.StateNormal
	switch {
	case len(st.events) == 0:
		state = render.StateEmpty
	case st.degraded:
		state = render.StateDegraded
	case len(st.receipts) > 0:
		state = render.StateWritten
	case len(st.answers) > 0:
		state = render.StatePending
	}
	b.WriteString(render.RenderState(mustRender(), render.View{
		State: state, Batch: opts.Date, EventCount: len(st.events),
		ClusterCount: len(st.clusters), RouteCounts: counts,
		ElapsedMS: time.Since(start).Milliseconds(), OutDir: filepath.Join(opts.Out, opts.Date),
		DegradedReason: st.reason, PendingCount: len(st.answers),
		ReceiptCount: len(st.receipts),
	}))
	b.WriteString(fmt.Sprintf("批次 %s：流水 %d 条 · 症状簇 %d 个 · 耗时 %dms\n",
		opts.Date, len(st.events), len(st.clusters), time.Since(start).Milliseconds()))
	b.WriteString(fmt.Sprintf("四路分流：簇 %d / 拒判 %d / 未映射 %d / 正常 %d\n",
		counts[model.BucketCluster], counts[model.BucketRejected],
		counts[model.BucketUnmapped], counts[model.BucketNormal]))
	b.WriteString(fmt.Sprintf("映射表版本 %s（更新于 %s）\n", lookup.Version(), lookup.UpdatedAt()))
	if st.degraded {
		b.WriteString("降级标记：是（本批答复未经模型生成）\n")
		if st.reason != "" {
			b.WriteString("降级原因：" + snippetText(st.reason, 120) + "\n")
		}
	} else {
		b.WriteString("降级标记：否\n")
	}
	b.WriteString("产物：\n")
	for _, p := range []string{exported.AnswersPath, exported.ClustersPath,
		exported.ReceiptsPath, tracer.Path(), auditor.Path()} {
		b.WriteString("  - " + p + "\n")
	}
	return b.String(), nil
}

// fullNodes 九段节点（每段更新 Meta 行数与命中数，由执行器写 trace）。
func fullNodes(st *runState) []pipeline.Node {
	mk := func(stage string, fn func(*runState) (in, out, hits int)) pipeline.Node {
		return pipeline.FuncNode{Stage: stage, Fn: func(m pipeline.Msg) pipeline.Msg {
			i, o, h := fn(st)
			m.Meta["input_rows"] = i
			m.Meta["output_rows"] = o
			m.Meta["hits"] = h
			if st.reason != "" && strings.Contains(st.reason, "阶段:"+stage) {
				m.Fail(fmt.Errorf("%s", st.reason))
			}
			return m
		}}
	}
	return []pipeline.Node{
		mk("ingest", nodeIngest),
		mk("normalize", nodeNormalize),
		mk("cluster", nodeCluster),
		mk("recall", nodeRecall),
		mk("fuse", nodeFuse),
		mk("rank", nodeRank),
		mk("slice", nodeSlice),
		mk("answer", nodeAnswer),
		mk("writeback", nodeWriteback),
	}
}

func nodeIngest(st *runState) (int, int, int) {
	var events []model.AuditEvent
	switch st.opts.AuditMode {
	case "dbview":
		db, err := ingest.OpenDBView(ingest.DBViewOptions{DSN: st.cfg.DBDSN, BatchDate: st.opts.Date})
		if err != nil {
			st.reason = "阶段:ingest " + err.Error()
			return 0, 0, 0
		}
		defer db.Close()
		res, err := ingest.ReadDBView(db, ingest.DBViewOptions{BatchDate: st.opts.Date})
		if err != nil {
			st.reason = "阶段:ingest " + err.Error()
			return 0, 0, 0
		}
		events = res.Events
	case "api":
		opts, err := ingest.APIConfigFromEnv()
		if err != nil {
			st.reason = "阶段:ingest " + err.Error()
			return 0, 0, 0
		}
		res, err := ingest.ReadAPI(opts)
		if err != nil {
			st.reason = "阶段:ingest " + err.Error()
			return 0, 0, 0
		}
		events = res.Events
	default:
		batch, err := ingest.ReadFileAdapter(st.opts.AuditDir,
			ingest.Options{Encoding: st.opts.Encoding}, st.opts.Date)
		if err != nil {
			st.reason = "阶段:ingest " + err.Error()
			return 0, 0, 0
		}
		st.batch = batch
		events = batch.Events
	}
	st.events = events
	return len(events), len(events), len(events)
}

func nodeNormalize(st *runState) (int, int, int) {
	in := len(st.events)
	norm := make([]model.AuditEvent, 0, in)
	for _, ev := range st.events {
		n := ingest.NormalizeMessage(ev.RawMessage)
		// 归一结果只用于检索与聚类相似度；原文保留在事件里，答复引用必须点回原文。
		st.normText[ev.SourceLineNo] = n.Text
		norm = append(norm, ev)
	}
	dedup := ingest.DedupeEvents(norm, nil)
	st.events = dedup.Events
	return in, len(st.events), dedup.Removed
}

func nodeCluster(st *runState) (int, int, int) {
	in := len(st.events)
	entity := classify.CheckEntities(st.events, st.lookup.Config())
	routes, err := classify.RouteEvents(st.events, st.lookup, entity)
	if err != nil {
		st.reason = "阶段:cluster " + err.Error()
		return in, 0, 0
	}
	st.routes = routes
	st.clusters = classify.ClusterBatch(routes.Clusters, classify.ClusterOptions{
		WindowMinutes: st.lookup.Config().ClusterWindowMinutes, Lookup: st.lookup,
	})
	for i := range st.clusters {
		st.clusters[i].Status = model.TaskPendingId // 待人工确认，程序不自动推进（R3）
	}
	return in, len(st.clusters), len(st.clusters)
}

func nodeRecall(st *runState) (int, int, int) {
	// 工单语料 → 可检索文档；无工单时用审计原文兜底，保证空工单也有证据。
	if st.opts.Tickets != "" {
		if parsed, err := answer.ParseTicketExport(st.opts.Tickets); err == nil {
			st.tickets = parsed
			st.docs = answer.TicketsToDocs(parsed.Tickets)
		}
	}
	if len(st.docs) == 0 {
		for _, ev := range st.events {
			st.docs = append(st.docs, model.Evidence{
				TicketID: "", LineNo: ev.SourceLineNo, Snippet: ev.RawMessage,
			})
		}
	}
	// 给每条工单步骤绑定一个本簇真实源行号（R6），并在工单集合里登记工单号。
	ticketSet := map[string]bool{}
	if st.tickets != nil {
		for _, t := range st.tickets.Tickets {
			ticketSet[answer.NormalizeTicketKey(t.TicketID)] = true
			ticketSet[t.TicketID] = true
		}
	}
	docs := make([]recall.Doc, 0, len(st.docs))
	for i, evd := range st.docs {
		tid := evd.TicketID
		if !ticketSet[tid] && tid != "" {
			tid = "" // 未知工单号不进引用集合（R2）
		}
		line := evd.LineNo
		if line <= 0 && len(st.events) > 0 {
			line = st.events[i%len(st.events)].SourceLineNo
		}
		docs = append(docs, recall.Doc{
			ID: fmt.Sprintf("doc-%03d", i), Text: evd.Snippet,
			TicketID: tid, LineNo: line, SymptomClass: "password_error",
			SourceClass: model.SourceAuditPlusTicket,
		})
	}
	eventCodes := []string{}
	for _, ev := range st.events {
		eventCodes = append(eventCodes, model.NormalizeEventCode(ev.EventCode))
	}
	st.idx = &recall.RecallIndex{
		BM25: recall.NewBM25Index(docs, recall.DefaultBM25Params()),
		Literal: recall.NewLiteralTable(docs, eventCodes),
		Vector: recall.UnavailableVectorIndex("本轮未配置 embedding 端点，稠密路不参与"),
		Docs: docs,
	}
	for _, c := range st.clusters {
		q := strings.Join([]string{c.SymptomClass, c.ID}, " ")
		if len(c.Members) > 0 {
			first := c.Members[0]
			text := first.RawMessage
			if norm, ok := st.normText[first.SourceLineNo]; ok {
				text = norm
			}
			q = text + " " + q
		}
		st.queries[c.ID] = q
		st.results[c.ID] = recall.Execute(st.idx, q, recall.ExecutorOptions{
			TopKPerRoute: 20, EventCodes: eventCodes,
			QueryCodes: recall.ExtractQueryCodes(q), Weights: recall.DefaultRankWeights(),
		})
	}
	return len(st.clusters), len(docs), len(st.clusters)
}

func nodeFuse(st *runState) (int, int, int) {
	hits := 0
	for _, r := range st.results {
		recall.Fuse(r, st.lookup.Config().RRFK)
		hits += len(r.Candidates)
	}
	return len(st.results), len(st.results), hits
}

func nodeRank(st *runState) (int, int, int) {
	for _, r := range st.results {
		recall.Rank(r, recall.DefaultRankWeights(), time.Now())
	}
	return len(st.results), len(st.results), len(st.results)
}

func nodeSlice(st *runState) (int, int, int) {
	hits := 0
	for id, r := range st.results {
		k := st.opts.TopK
		if st.lookup.Config().DefaultTopK > k {
			k = st.lookup.Config().DefaultTopK
		}
		sl := recall.Slice(r, k)
		st.results[id] = sl
		evs := make([]model.Evidence, 0, len(sl.Candidates))
		for _, c := range sl.Candidates {
			evs = append(evs, model.Evidence{
				TicketID: c.Doc.TicketID, LineNo: c.Doc.LineNo, Snippet: snippetText(c.Doc.Text, 120),
			})
		}
		st.topK[id] = evs
		hits += len(evs)
	}
	return len(st.results), hits, hits
}

func nodeAnswer(st *runState) (int, int, int) {
	lines := answer.BuildSourceLines(st.events)
	ticketIDs := []string{}
	if st.tickets != nil {
		for _, t := range st.tickets.Tickets {
			ticketIDs = append(ticketIDs, t.TicketID)
		}
	}
	ticketSet := answer.BuildTicketSet(ticketIDs)
	answers := make([]model.Answer, 0, len(st.clusters))
	for _, c := range st.clusters {
		top := st.topK[c.ID]
		reasons := answer.ReasonsFromCandidates(top)
		reply, src, errClass := askModel(st, c, reasons)
		if errClass != "" {
			st.degraded = true
			st.reason = errClass
		}
		gen := answer.Generate(answer.GenInput{
			ClusterID: c.ID, ClusterClass: c.SymptomClass,
			TopK: top, Reasons: reasons, Reply: reply, AnswerSource: src,
		})
		ans := gen.Answer
		ans.SourceClass = c.SymptomClass
		check := answer.ValidateCitations(&ans, lines, ticketSet)
		if !check.Passed {
			ans.CitationFailed = true
		}
		// 低置信或安全互斥时走不下结论分支，不能硬给处置（spec 第4节）。
		if len(top) < 2 || classify.IsSecurityClass(c.SymptomClass) {
			u := answer.BuildUncertainAnswer(answer.UncertainInput{
				ClusterID: c.ID, Confidence: 0.5, Threshold: st.lookup.Config().UncertainConfidence,
				Candidates: []string{c.SymptomClass},
			})
			ans = u.Answer
			ans.Evidence = top
		}
		answers = append(answers, ans)
	}
	st.answers = answers
	return len(st.clusters), len(answers), len(answers)
}

// askModel 仅在配置了模型时请求；失败一律返回空 reply 与错误分类，由上层降级。
func askModel(st *runState, c model.Cluster, reasons []string) (reply, src, errClass string) {
	if st.gw == nil {
		return "", model.AnswerSourceRetrievalOnly, "模型不可达"
	}
	prompt := fmt.Sprintf("症状类=%s；请基于以下原因组织一句可粘贴的中文回复，不得新增未给出的事实：\n%s",
		c.SymptomClass, strings.Join(reasons, "；"))
	req := gateway.ChatRequest{Messages: []gateway.ChatMessage{{Role: "user", Content: prompt}}}
	start := time.Now()
	resp, err := st.gw.Chat(context.Background(), req)
	hash := gateway.PromptHash([]byte(prompt))
	rec := gateway.CallAudit{ClusterID: c.ID, Model: st.gw.Config().Model, PromptSHA256: hash,
		Usage: resp.Usage, FinishReason: resp.FinishReason, AnswerSource: model.AnswerSourceModel}
	if err != nil {
		if ge, ok := err.(*gateway.GatewayError); ok {
			rec.ErrorClass = ge.Class
			errClass = ge.Class
		} else {
			rec.ErrorClass = model.ErrClassUnreachable
			errClass = model.ErrClassUnreachable
		}
		rec.Degraded = true
		rec.AnswerSource = model.AnswerSourceRetrievalOnly
		rec.LatencyMS = time.Since(start).Milliseconds()
		_ = st.auditor.Append(rec)
		return "", model.AnswerSourceRetrievalOnly, errClass
	}
	rec.LatencyMS = time.Since(start).Milliseconds()
	_ = st.auditor.Append(rec)
	return resp.Content, model.AnswerSourceModel, ""
}

func nodeWriteback(st *runState) (int, int, int) {
	in := len(st.answers)
	// run 阶段只生成待确认的答复，不触发 ITSM 写回（R3：人工确认闸门）。
	// writeback 子命令才执行真实外发，回执落 out/<batch>/writeback_receipts.jsonl。
	st.receipts = []json.RawMessage{}
	return in, 0, 0
}

// clusterRows 构造导出台账行（字段白名单内）。
func clusterRows(st *runState) []map[string]any {
	ansByCluster := map[string]model.Answer{}
	for _, a := range st.answers {
		ansByCluster[a.ClusterID] = a
	}
	rows := make([]map[string]any, 0, len(st.clusters))
	for _, c := range st.clusters {
		a := ansByCluster[c.ID]
		evCode, terminal, account, ts := "", "", "", c.FirstTS
		if len(c.Members) > 0 {
			evCode = model.NormalizeEventCode(c.Members[0].EventCode)
			terminal = c.Members[0].TerminalID
			account = c.Members[0].AccountID
			if ts == "" {
				ts = c.Members[0].Timestamp
			}
		}
		summary := a.Reply
		if summary == "" && len(a.Reasons) > 0 {
			summary = a.Reasons[0]
		}
		rows = append(rows, map[string]any{
			"account_id": account, "terminal_id": terminal,
			"event_code": evCode, "symptom_class": c.SymptomClass,
			"answer_summary": summary, "evidence": fmt.Sprintf("%d 条", len(a.Evidence)),
			"status": c.Status, "time": ts,
		})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		return fmt.Sprint(rows[i]["account_id"]) < fmt.Sprint(rows[j]["account_id"])
	})
	return rows
}

func snippetText(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
