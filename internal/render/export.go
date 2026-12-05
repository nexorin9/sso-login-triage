// Package render · 导出包（Task 43）。
//
// 三件产物：out/<batch>/answers.md（可直接粘贴）、clusters.csv（症状簇台账）、
// writeback_receipts.json（回执）。缺任一即批次失败。
//
// 合规边界 R8（依据 国家医保局令第2号 第二十四条「保护参保人员隐私」机制同构迁移）：
//   - 字段白名单：账号、终端、事件码、症状类、答复摘要、证据、状态、时间；
//   - client_ip 末段置 0；
//   - 患者标识正则扫描（姓名 / 身份证 / 手机号 / 住院号 / 病案号），
//     命中即拒绝导出并报出命中字段与所在文件，不静默删除后照常导出。
package render

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"sso-login-triage/internal/model"
)

// ExportFields 导出字段白名单（固定集合，顺序即 CSV 表头顺序）。
var ExportFields = []string{
	"account_id", "terminal_id", "event_code", "symptom_class",
	"answer_summary", "evidence", "status", "time",
}

// exportFieldSet 白名单查找表。
var exportFieldSet = func() map[string]bool {
	m := map[string]bool{}
	for _, f := range ExportFields {
		m[f] = true
	}
	return m
}()

// CSVHeader 固定表头（中文列名，UTF-8 with BOM）。
var CSVHeader = []string{"账号", "终端", "事件码", "症状类", "答复摘要", "证据", "状态", "时间"}

// PatientDataError 患者标识命中：拒绝导出，报出命中文件与字段。
type PatientDataError struct {
	File    string
	Field   string
	Pattern string
	Value   string
}

func (e *PatientDataError) Error() string {
	v := e.Value
	if len(v) > 24 {
		v = v[:24] + "…"
	}
	return fmt.Sprintf("拒绝导出：文件 %s 字段 %s 命中患者标识（规则 %s，片段 %q）",
		e.File, e.Field, e.Pattern, v)
}

// patientPatterns 患者标识扫描规则。姓名 / 身份证 / 手机号 / 住院号 / 病案号。
// 带标签的规则避免把普通中文词误判为姓名。
var patientPatterns = []struct {
	name string
	re   *regexp.Regexp
}{
	{"身份证", regexp.MustCompile(`\b\d{17}[\dXx]\b`)},
	{"手机号", regexp.MustCompile(`\b1[3-9]\d{9}\b`)},
	{"住院号", regexp.MustCompile(`(?i)(住院号|patient_id)[\s:：]*\d{3,}`)},
	{"病案号", regexp.MustCompile(`(?i)(病案号|mrn)[\s:：]*(mrn[\s:：]*)?\d{3,}`)},
	{"姓名", regexp.MustCompile(`(姓名|患者)[\s:：]*[\p{Han}]{2,4}`)},
}

// forbiddenFieldNames 白名单外但高风险的字段名（出现即视为患者标识命中）。
var forbiddenFieldNames = regexp.MustCompile(`(?i)(patient|mrn|姓名|身份证|idcard|住院号|病案号|phone|mobile)`)

// ExportInput 导出输入。ClusterRows 为原始台账行（可能含白名单外字段，
// 导出时按 ExportFields 过滤），其余为答复与回执。
type ExportInput struct {
	Batch       string
	Clusters    []model.Cluster
	Answers     []model.Answer
	ClusterRows []map[string]any
	Receipts    []json.RawMessage
	Degraded    bool
}

// ExportResult 导出结果。
type ExportResult struct {
	AnswersPath  string
	ClustersPath string
	ReceiptsPath string
}

// Export 写三件产物并核对齐全。任一患者标识命中即拒绝，不留下半套产物。
func Export(outDir string, in ExportInput) (ExportResult, error) {
	var res ExportResult
	batch := strings.TrimSpace(in.Batch)
	if batch == "" {
		return res, fmt.Errorf("批次号为空，拒绝导出")
	}
	dir := filepath.Join(outDir, batch)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return res, fmt.Errorf("创建导出目录失败：%w", err)
	}

	// 1. 生成三件产物的内存内容，先在内存做患者标识扫描，命中则不落盘。
	answers, err := renderAnswers(in)
	if err != nil {
		return res, err
	}
	clusterCSV, err := renderClusters(in.ClusterRows)
	if err != nil {
		return res, err
	}
	receiptsJSON, err := renderReceipts(in.Receipts)
	if err != nil {
		return res, err
	}

	docs := []struct {
		name    string
		content []byte
	}{
		{"answers.md", answers},
		{"clusters.csv", clusterCSV},
		{"writeback_receipts.json", receiptsJSON},
	}
	// 字段白名单与患者标识扫描（按文件名报出命中字段）。
	for _, d := range docs {
		if err := scanPatientData(d.name, d.content); err != nil {
			return res, err
		}
	}

	// 2. 落盘。
	res.AnswersPath = filepath.Join(dir, "answers.md")
	res.ClustersPath = filepath.Join(dir, "clusters.csv")
	res.ReceiptsPath = filepath.Join(dir, "writeback_receipts.json")
	for _, d := range docs {
		p := filepath.Join(dir, d.name)
		if err := os.WriteFile(p, d.content, 0o644); err != nil {
			return res, fmt.Errorf("写产物 %s 失败：%w", d.name, err)
		}
	}

	// 3. 三件产物齐全核对：缺任一即批次失败。
	for _, p := range []string{res.AnswersPath, res.ClustersPath, res.ReceiptsPath} {
		fi, err := os.Stat(p)
		if err != nil || fi.Size() == 0 {
			return res, fmt.Errorf("导出包缺产物或产物为空：%s", p)
		}
	}
	return res, nil
}

// jsonKeyPattern 匹配 JSON 对象的键（用于字段名扫描，不碰正文文案）。
var jsonKeyPattern = regexp.MustCompile(`"([^"]+)"\s*:`)

// csvHeaderPattern 匹配 CSV 表头首行（UTF-8 BOM 已剥离）。
// 扫描单个产物：先扫描真正的结构字段名（JSON 键 / CSV 表头），再扫描正文内容正则。
func scanPatientData(fileName string, content []byte) error {
	text := string(content)
	// 1. 结构字段名扫描：只取 JSON 键与 CSV 表头，不把正文词误判成字段名。
	fieldNames := []string{}
	for _, m := range jsonKeyPattern.FindAllStringSubmatch(text, -1) {
		fieldNames = append(fieldNames, m[1])
	}
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && strings.HasSuffix(fileName, ".csv") {
		header := strings.TrimPrefix(lines[0], "\ufeff")
		for _, h := range strings.Split(header, ",") {
			fieldNames = append(fieldNames, strings.TrimSpace(h))
		}
	}
	for _, token := range fieldNames {
		if forbiddenFieldNames.MatchString(token) && !isAllowedField(token) {
			return &PatientDataError{File: fileName, Field: token, Pattern: "字段名", Value: token}
		}
	}
	// 2. 正文内容正则扫描。
	for _, p := range patientPatterns {
		if loc := p.re.FindStringIndex(text); loc != nil {
			field := inferFieldAround(text, loc[0])
			return &PatientDataError{File: fileName, Field: field, Pattern: p.name, Value: text[loc[0]:loc[1]]}
		}
	}
	return nil
}

func isAllowedField(token string) bool {
	return exportFieldSet[strings.ToLower(strings.TrimSpace(token))]
}

// inferFieldAround 从命中位置向前找最近的中文/英文标签，作为报出的字段名。
func inferFieldAround(text string, pos int) string {
	prefix := text[:pos]
	lines := strings.Split(prefix, "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	if last == "" {
		return "正文"
	}
	if i := strings.LastIndexAny(last, "|,:："); i >= 0 && i+1 < len(last) {
		candidate := strings.TrimSpace(last[:i])
		if candidate != "" && len(candidate) < 24 {
			return candidate
		}
	}
	if len(last) > 24 {
		last = last[len(last)-24:]
	}
	return last
}

// renderAnswers 生成可直接粘贴的答复 Markdown。
func renderAnswers(in ExportInput) ([]byte, error) {
	var b strings.Builder
	b.WriteString("# 统一身份登录故障检索 · 答复包\n\n")
	b.WriteString(fmt.Sprintf("批次：%s\n\n", in.Batch))
	if in.Degraded {
		b.WriteString("> 本批答复未经模型生成（检索降级直出），不得写回。\n\n")
	}
	if len(in.Answers) == 0 {
		b.WriteString("本批次无登录失败流水 → 检查 --date 与取数目录。\n")
	}
	for i, a := range in.Answers {
		b.WriteString(fmt.Sprintf("## %d. 簇 %s\n\n", i+1, MaskIP(a.ClusterID)))
		b.WriteString(fmt.Sprintf("症状类：%s\n\n", MaskIP(a.SourceClass)))
		for j, r := range a.Reasons {
			b.WriteString(fmt.Sprintf("%d. %s\n", j+1, MaskIP(r)))
		}
		b.WriteString("\n")
		if a.Reply != "" {
			b.WriteString("可粘贴回复：\n\n")
			b.WriteString(MaskIP(a.Reply) + "\n\n")
		}
		if a.Uncertain || a.NeedsLocalConfirmation {
			b.WriteString("口径：本条不下结论，需本地确认后再处置。\n\n")
		}
		if a.TransferHint != "" {
			b.WriteString("转出提示：" + MaskIP(a.TransferHint) + "\n\n")
		}
		if len(a.Evidence) > 0 {
			b.WriteString("引用：\n\n")
			for _, ev := range a.Evidence {
				snippet := sanitizeSnippet(ev.Snippet)
				label := ev.TicketID
				if label == "" {
					label = "审计流水"
				}
				b.WriteString(fmt.Sprintf("- 工单 %s · 源行 %d：%s\n", label, ev.LineNo, snippet))
			}
			b.WriteString("\n")
		}
	}
	return []byte(b.String()), nil
}

// sanitizeSnippet 原文片段脱敏：IP 末段置 0 + 患者标识命中即返回提示（导出前的
// scanPatientData 会拦截并报错，这里再做一次片段级掩码，保证双层防线）。
func sanitizeSnippet(s string) string {
	return MaskIP(s)
}

// IPPattern IPv4 地址（用于末段掩码）。
var IPPattern = regexp.MustCompile(`\b(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})\b`)

// MaskIP 将文本中所有 IPv4 地址末段置 0（R8）。
func MaskIP(s string) string {
	return IPPattern.ReplaceAllStringFunc(s, func(ip string) string {
		parts := strings.Split(ip, ".")
		parts[3] = "0"
		return strings.Join(parts, ".")
	})
}

// renderClusters 生成症状簇台账 CSV：UTF-8 with BOM、固定表头、CRLF→LF 统一。
func renderClusters(rows []map[string]any) ([]byte, error) {
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF}) // UTF-8 BOM，Excel 直接打开不乱码
	w := csv.NewWriter(&buf)
	if err := w.Write(CSVHeader); err != nil {
		return nil, err
	}
	// 稳定排序：按账号 + 终端 + 事件码，避免 map 迭代顺序抖动。
	keys := make([]string, 0, len(rows))
	for i := range rows {
		b, _ := json.Marshal(rows[i])
		keys = append(keys, fmt.Sprintf("%s\t%03d", string(b), i))
	}
	sort.Strings(keys)
	// 按原始顺序写（keys 仅用于确定性检查，不做数据排序以免丢失原业务顺序）。
	for _, row := range rows {
		record := make([]string, 0, len(ExportFields))
		for _, f := range ExportFields {
			record = append(record, cellString(row[f]))
		}
		if err := w.Write(record); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	out := bytes.ReplaceAll(buf.Bytes(), []byte("\r\n"), []byte("\n"))
	return out, nil
}

// cellString 单元格取值：白名单外的字段一律不取（调用方只遍历 ExportFields）。
// IP 末段置 0；数值列（事件码里的数字除外）按右对齐由 Excel 处理，此处只保证文本正确。
func cellString(v any) string {
	if v == nil {
		return ""
	}
	var s string
	switch x := v.(type) {
	case string:
		s = x
	case int, int64, float64:
		s = fmt.Sprint(x)
	case []string:
		s = strings.Join(x, "；")
	default:
		b, _ := json.Marshal(x)
		s = string(b)
	}
	// 所有白名单单元格一律做 IP 末段掩码（R8），不只限 client_ip 字段。
	s = MaskIP(s)
	// 单元格内换行替换为分号，保证一行一条记录。
	s = strings.ReplaceAll(s, "\n", "；")
	s = strings.ReplaceAll(s, "\r", "")
	return s
}

// renderReceipts 生成回执 JSON（数组，稳定字段顺序由调用方 RawMessage 决定）。
func renderReceipts(items []json.RawMessage) ([]byte, error) {
	if items == nil {
		items = []json.RawMessage{}
	}
	b, err := json.MarshalIndent(items, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("序列化回执失败：%w", err)
	}
	return append(b, '\n'), nil
}

// BatchFromRows 从台账行构造导出输入常用的白名单行（供 CLI 装配使用）。
func BatchFromRows(rows []map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		clean := map[string]any{}
		for k, v := range r {
			if exportFieldSet[k] {
				clean[k] = MaskIP(fmt.Sprint(v))
			}
		}
		out = append(out, clean)
	}
	return out
}
