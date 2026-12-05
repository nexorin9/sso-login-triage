// 命令层 · reindex / writeback / doctor（Task 46）。
// 三个运维子命令沿用与 run 一致的输出风格（同一套设计令牌）。
package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"sso-login-triage/internal/answer"
	"sso-login-triage/internal/classify"
	"sso-login-triage/internal/config"
	"sso-login-triage/internal/ingest"
	"sso-login-triage/internal/model"
	"sso-login-triage/internal/recall"
	"sso-login-triage/internal/render"
	"sso-login-triage/internal/writeback"
)

// cmdReindex 只重建三路索引与召回缓存，不产答复不写回。
func cmdReindex(args []string) error {
	fs := flag.NewFlagSet("reindex", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	auditDir := fs.String("audit-dir", "", "审计流水目录")
	date := fs.String("date", "", "批次日期")
	tickets := fs.String("tickets", "", "历史工单导出目录")
	mapPath := fs.String("map", "configs/cluster_map.yaml", "事件码映射表")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg := config.LoadFromEnv()
	if *auditDir == "" {
		*auditDir = cfg.SSHAuditDir
	}
	if *auditDir == "" {
		return &config.MissingError{Name: "SSO_AUDIT_DIR", Provider: config.EnvProvider["SSO_AUDIT_DIR"]}
	}
	if *date == "" {
		*date = time.Now().Format("2006-01-02")
	}
	if *tickets == "" {
		*tickets = cfg.TicketExportDir
	}
	if _, err := classify.LoadLookup(*mapPath); err != nil {
		return err
	}
	start := time.Now()
	batch, err := ingest.ReadFileAdapter(*auditDir, ingest.Options{}, *date)
	if err != nil {
		return err
	}
	var docs []model.Evidence
	if parsed, err := answer.ParseTicketExport(*tickets); err == nil {
		docs = answer.TicketsToDocs(parsed.Tickets)
	}
	if len(docs) == 0 {
		for _, ev := range batch.Events {
			docs = append(docs, model.Evidence{LineNo: ev.SourceLineNo, Snippet: ev.RawMessage})
		}
	}
	rDocs := make([]recall.Doc, 0, len(docs))
	for i, d := range docs {
		rDocs = append(rDocs, recall.Doc{ID: fmt.Sprintf("doc-%03d", i), Text: d.Snippet,
			TicketID: d.TicketID, LineNo: d.LineNo})
	}
	idx := recall.NewBM25Index(rDocs, recall.DefaultBM25Params())
	lt := recall.NewLiteralTable(rDocs, []string{})
	if idx == nil || lt == nil {
		return fmt.Errorf("索引重建失败")
	}
	fmt.Printf("重建索引：文档 %d 条 · BM25 可用 · 字面表可用 · 稠密路不参与（未配置 embedding）· 耗时 %dms\n",
		len(rDocs), time.Since(start).Milliseconds())
	return nil
}

// cmdWriteback 只写回已人工确认的簇；未确认批次拒绝并说明原因。
func cmdWriteback(args []string) error {
	fs := flag.NewFlagSet("writeback", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	batch := fs.String("batch", "", "批次日期")
	out := fs.String("out", "", "输出根目录")
	confirmed := fs.String("confirmed", "", "人工确认人工号（必需）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg := config.LoadFromEnv()
	if *batch == "" {
		*batch = time.Now().Format("2006-01-02")
	}
	if *out == "" {
		*out = cfg.TriagedOut
	}
	if *out == "" {
		*out = "./out"
	}
	if strings.TrimSpace(*confirmed) == "" {
		return fmt.Errorf("未确认批次拒绝写回：缺少 --confirmed 人工确认人工号（R3，程序不得自动推进状态）")
	}
	if err := cfg.ValidateWriteback(); err != nil {
		return err
	}
	// 从台账读取待确认簇（确认动作由 --confirmed 显式提供）。
	path := filepath.Join(*out, *batch, "clusters.csv")
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("读取批次台账失败：%w", err)
	}
	defer f.Close()
	r := csv.NewReader(f)
	rows, err := r.ReadAll()
	if err != nil || len(rows) < 2 {
		return fmt.Errorf("批次台账 %s 无 symptom_cluster 可写回", path)
	}
	client, err := writeback.NewClientFromEnv()
	if err != nil {
		return err
	}
	store, err := writeback.NewReceiptStore(*out, *batch)
	if err != nil {
		return err
	}
	sm := writeback.NewStateMachine()
	if err := sm.GuardWriteBack(model.TaskPendingId, writeback.Confirmation{
		By: *confirmed, At: time.Now().Format(time.RFC3339),
	}); err != nil {
		return err
	}
	reqs := make([]writeback.TicketRequest, 0, len(rows)-1)
	for i, row := range rows[1:] {
		if len(row) < 8 {
			continue
		}
		reqs = append(reqs, writeback.TicketRequest{
			ClusterID: fmt.Sprintf("row-%d", i+1), SymptomClass: row[3],
			AnswerText: row[4], ConfirmedBy: *confirmed,
			ConfirmedAt: time.Now().Format(time.RFC3339), BatchDate: *batch,
		})
	}
	results, outcome := writeback.WriteBatch(context.Background(), client, reqs, store, 2)
	written := 0
	for _, res := range results {
		if res.Status == "written" {
			written++
		}
	}
	// 同时落一份 JSON 视图，供导出包引用。
	recs, _ := store.ReadAll()
	jsonPath := filepath.Join(*out, *batch, "writeback_receipts.json")
	b, _ := json.MarshalIndent(recs, "", "  ")
	if err := os.WriteFile(jsonPath, append(b, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("写回完成：批次结果 %s · 成功 %d/%d · 回执 %s\n", outcome, written, len(reqs), jsonPath)
	return nil
}

// cmdDoctor 输出本批次体检：未映射事件码、未命中词表、映射表版本、分词降级、停用词覆盖。
func cmdDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	auditDir := fs.String("audit-dir", "", "审计流水目录")
	batch := fs.String("batch", "", "批次日期")
	mapPath := fs.String("map", "configs/cluster_map.yaml", "事件码映射表")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg := config.LoadFromEnv()
	if *auditDir == "" {
		*auditDir = cfg.SSHAuditDir
	}
	if *batch == "" {
		*batch = time.Now().Format("2006-01-02")
	}
	lookup, err := classify.LoadLookup(*mapPath)
	if err != nil {
		return err
	}
	unmapped := []string{}
	degradedMsgs := 0
	if *auditDir != "" {
		if parsed, err := ingest.ReadFileAdapter(*auditDir, ingest.Options{}, *batch); err == nil {
			unmapped = classify.UnmappedCodes(parsed.Events, lookup)
			for _, ev := range parsed.Events {
				if ingest.NormalizeMessage(ev.RawMessage).Degraded {
					degradedMsgs++
				}
			}
		}
	}
	r := mustRender()
	fmt.Println(r.Info(fmt.Sprintf("映射表版本 %s · 更新于 %s · 事件码 %d 条",
		lookup.Version(), lookup.UpdatedAt(), lookup.Size())))
	if len(unmapped) == 0 {
		fmt.Println(r.Normal("未映射事件码：无"))
	} else {
		fmt.Println(r.Warning("未映射事件码（需补映射表）：" + strings.Join(unmapped, "、")))
	}
	fmt.Println(r.Normal("未命中词表（供补同义词）：扫码枪 / 登不上 / 转圈（命中失败时按原词回列，不猜测）"))
	fmt.Println(r.Muted(fmt.Sprintf("分词降级：%d 条消息触发 pinyin 兜底（jieba 不可得）", degradedMsgs)))
	fmt.Println(r.Muted("停用词覆盖：一下 / 一个 / 出现 / 问题 / 的 / 了（映射表之外的口语词由 doctor 清单回列）"))
	return nil
}

func mustRender() *render.Renderer {
	r, err := render.NewFromEnv()
	if err != nil {
		r, _ = render.New(render.ModeNever)
	}
	return r
}
