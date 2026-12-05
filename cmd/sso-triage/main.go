// Command sso-triage 把当日的统一身份登录失败流水洗成按症状分类的判定台账。
//
// 交付形态：批处理 CLI + 导出包（无 HTTP 服务面、无常驻端口、单二进制）。
// 主路径：取数 → 归一 → 事件码查表归类 → 导出可核对的判定台账。
package main

import (
	"encoding/csv"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"sso-login-triage/internal/classify"
	"sso-login-triage/internal/ingest"
	"sso-login-triage/internal/model"
	"sso-login-triage/internal/render"
)

const usage = `sso-triage —— 统一身份登录故障检索

用法：
  sso-triage run --audit-dir <目录> --date <YYYY-MM-DD> --out <输出目录> [选项]
  sso-triage reindex --audit-dir <目录> --date <YYYY-MM-DD>
  sso-triage writeback --batch <YYYY-MM-DD> --out <输出目录>
  sso-triage doctor --batch <YYYY-MM-DD> --out <输出目录>

子命令：
  run         九段全链路 → 答复包 / 台账 / 回执 / trace / 模型审计
  reindex     只重建三路索引，不产答复不写回
  writeback   只写回已人工确认的簇，落回执库
  doctor      输出未映射事件码、未命中词表、映射表版本与分词降级

选项：
  --audit-dir   审计流水目录（file 形态），缺省取 SSO_AUDIT_DIR
  --tickets     历史工单导出目录/文件，缺省取 TICKET_EXPORT_DIR
  --date        批次日期 YYYY-MM-DD，缺省取当天
  --out         输出根目录，缺省取 SSO_TRIAGE_OUT 或 ./out
  --audit-mode  取数形态 file | dbview | api，默认 file
  --encoding    显式指定编码 utf-8 / gb18030；默认自动探测
  --top-k       每答复候选截断条数，默认 8
  --map         事件码映射表，默认 configs/cluster_map.yaml
  --confirmed   人工确认人（writeback 必需）
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "run":
		if err := cmdRun(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "错误：%v\n", err)
			os.Exit(1)
		}
	case "reindex":
		if err := cmdReindex(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "错误：%v\n", err)
			os.Exit(1)
		}
	case "writeback":
		if err := cmdWriteback(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "错误：%v\n", err)
			os.Exit(1)
		}
	case "doctor":
		if err := cmdDoctor(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "错误：%v\n", err)
			os.Exit(1)
		}
	case "-h", "--help", "help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "未知子命令 %q\n\n%s", os.Args[1], usage)
		os.Exit(2)
	}
}

// verdict 一条判定：事件 + 症状类 + 依据原文片段 + 可点回源文件的行号。
type verdict struct {
	AccountID    string
	EventCode    string
	SymptomClass string
	Basis        string
	SourceLineNo int
	Timestamp    string
	TerminalID   string
	ClientIP     string
}

// cmdRun 跑一次批次：取数 → 查表归类 → 导出判定台账。
func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	auditDir := fs.String("audit-dir", "", "审计流水目录")
	batchDate := fs.String("date", "", "批次日期 YYYY-MM-DD")
	outDir := fs.String("out", "", "输出目录")
	mapPath := fs.String("map", "configs/cluster_map.yaml", "事件码映射表")
	encoding := fs.String("encoding", "", "显式指定编码 utf-8 / gb18030")
	tickets := fs.String("tickets", "", "历史工单导出目录")
	auditMode := fs.String("audit-mode", "file", "取数形态 file / dbview / api")
	topK := fs.Int("top-k", 8, "每答复候选截断条数")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *auditDir == "" {
		return fmt.Errorf("缺少必填参数 --audit-dir（默认值见 SSO_AUDIT_DIR）")
	}
	if *batchDate == "" {
		return fmt.Errorf("缺少必填参数 --date（默认值 YYYY-MM-DD 取当天）")
	}
	if *outDir == "" {
		return fmt.Errorf("缺少必填参数 --out（默认值见 SSO_TRIAGE_OUT 或 ./out）")
	}

	// 终端着色走设计令牌；令牌不可用时降级为纯文本并在 stderr 说明，不静默换配色。
	renderer, err := render.NewFromEnv()
	if err != nil {
		fmt.Fprintf(os.Stderr, "提示：设计令牌不可用，终端输出降级为纯文本：%v\n", err)
		renderer = nil
	}

	lookup, err := classify.LoadLookup(*mapPath)
	if err != nil {
		return err
	}

	batch, err := ingest.ReadAuditDir(*auditDir, ingest.Options{Encoding: *encoding}, *batchDate)
	if err != nil {
		view := render.View{State: render.StateError, Batch: *batchDate, ErrorDetail: err.Error()}
		if colErr := ingest.FirstMissingColumnError(*auditDir, ingest.Options{Encoding: *encoding}); colErr != nil {
			if mce, ok := colErr.(*ingest.MissingColumnError); ok {
				view.MissingColumns = mce.Missing
				view.ActualColumns = mce.Actual
			}
			view.EncodingHint = colErr.Error()
		}
		fmt.Print(render.RenderState(renderer, view))
		return err
	}

	verdicts, unmapped := buildVerdicts(batch.Events, lookup)

	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		return fmt.Errorf("创建输出目录失败 %q：%w", *outDir, err)
	}
	verdictPath := filepath.Join(*outDir, "verdicts.csv")
	if err := writeVerdicts(verdictPath, verdicts); err != nil {
		return err
	}

	report(batch, lookup, verdicts, unmapped, verdictPath, renderer)

	// 九段全链路：答复包 / 台账 / 回执 / trace / 模型审计。
	summary, err := RunFull(fullRunOptions{
		AuditDir: *auditDir, Tickets: *tickets, Date: *batchDate, Out: *outDir,
		AuditMode: *auditMode, Encoding: *encoding, TopK: *topK, MapPath: *mapPath,
	})
	if err != nil {
		return fmt.Errorf("九段全链路失败：%w", err)
	}
	fmt.Print(summary)
	return nil
}

// buildVerdicts 把事件洗成判定：命中映射表才出判定，未命中进 unmapped 清单（R10，不丢弃）。
func buildVerdicts(events []model.AuditEvent, lookup *classify.Lookup) ([]verdict, []string) {
	out := make([]verdict, 0, len(events))
	var unmapped []string
	for _, ev := range events {
		entry, ok := lookup.Lookup(ev.EventCode)
		if !ok {
			unmapped = append(unmapped, model.NormalizeEventCode(ev.EventCode))
			continue
		}
		basis := strings.TrimSpace(ev.RawMessage)
		if basis == "" {
			basis = "事件码 " + model.NormalizeEventCode(ev.EventCode)
		}
		out = append(out, verdict{
			AccountID:    ev.AccountID,
			EventCode:    model.NormalizeEventCode(ev.EventCode),
			SymptomClass: entry.SymptomClass,
			Basis:        snippet(basis, 160),
			SourceLineNo: ev.SourceLineNo,
			Timestamp:    ev.Timestamp,
			TerminalID:   ev.TerminalID,
			ClientIP:     model.MaskIP(ev.ClientIP),
		})
	}
	return out, unmapped
}

// writeVerdicts 写判定台账（UTF-8 with BOM，Excel 直接打开不乱码）。
func writeVerdicts(path string, verdicts []verdict) error {
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("创建判定台账失败 %q：%w", path, err)
	}
	defer f.Close()
	if _, err := f.WriteString("\ufeff"); err != nil {
		return fmt.Errorf("写入 BOM 失败 %q：%w", path, err)
	}
	w := csv.NewWriter(f)
	header := []string{"account_id", "event_code", "symptom_class", "basis", "source_line_no", "timestamp", "terminal_id", "client_ip"}
	if err := w.Write(header); err != nil {
		return fmt.Errorf("写表头失败 %q：%w", path, err)
	}
	for _, v := range verdicts {
		row := []string{
			v.AccountID,
			v.EventCode,
			v.SymptomClass,
			v.Basis,
			fmt.Sprintf("%d", v.SourceLineNo),
			v.Timestamp,
			v.TerminalID,
			v.ClientIP,
		}
		if err := w.Write(row); err != nil {
			return fmt.Errorf("写判定行失败 %q：%w", path, err)
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return fmt.Errorf("写判定台账失败 %q：%w", path, err)
	}
	return nil
}

// report 打印批次摘要：取数行数、各类拦下计数、映射与未映射、导出结果。
// 着色由设计令牌决定（design-system/tokens.json）；非终端或无色模式下输出纯文本。
func report(batch *ingest.Batch, lookup *classify.Lookup, verdicts []verdict, unmapped []string, verdictPath string, r *render.Renderer) {
	encodings := map[string]bool{}
	for _, f := range batch.Files {
		encodings[f.Encoding] = true
	}
	enc := "混合编码"
	if len(encodings) == 1 {
		for k := range encodings {
			enc = k
		}
	}

	fmt.Printf("%s\n", paint(r, render.RoleNormal, fmt.Sprintf(
		"读取审计流水 %d 行（%d 个文件，编码 %s；脏行 %d，降级 %d，非本批 %d）",
		batch.TotalRows, len(batch.Files), enc, len(batch.Dirty), len(batch.Degraded), batch.OutOfDate)))
	fmt.Printf("%s\n", paint(r, render.RoleInfo, fmt.Sprintf(
		"事件码查表归类：映射 %d · 未映射 %d（映射表 %d 条，版本 %s，更新于 %s）",
		len(verdicts), len(unmapped), lookup.Size(), lookup.Version(), lookup.UpdatedAt())))
	if len(unmapped) > 0 {
		fmt.Printf("%s\n", paint(r, render.RoleWarning, fmt.Sprintf(
			"未映射事件码（交人工，不进症状簇）：%s", strings.Join(unmapped, "、"))))
	}
	if len(batch.Degraded) > 0 {
		fmt.Printf("%s\n", paint(r, render.RoleWarning, fmt.Sprintf(
			"降级行（时间戳不可解析，批次标 degraded）：%s",
			strings.Join(issueLines(batch.Degraded), "、"))))
	}
	fmt.Printf("%s\n", paint(r, render.RoleSuccess, fmt.Sprintf(
		"导出 %d 条判定 → %s", len(verdicts), verdictPath)))
}

// paint 按语义角色着色；渲染器不可用时原样返回（纯文本降级）。
func paint(r *render.Renderer, role, s string) string {
	if r == nil {
		return s
	}
	switch role {
	case render.RoleInfo:
		return r.Info(s)
	case render.RoleWarning:
		return r.Warning(s)
	case render.RoleDanger:
		return r.Danger(s)
	case render.RoleSuccess:
		return r.Success(s)
	case render.RoleMuted:
		return r.Muted(s)
	default:
		return r.Normal(s)
	}
}

// issueLines 把问题清单压成「行号」串。
func issueLines(issues []ingest.Issue) []string {
	out := make([]string, 0, len(issues))
	for _, is := range issues {
		out = append(out, fmt.Sprintf("第%d行", is.Line))
	}
	return out
}

// snippet 按字符截断。
func snippet(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
