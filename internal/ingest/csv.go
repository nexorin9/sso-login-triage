package ingest

import (
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"sso-login-triage/internal/model"
)

// DefaultMaxRawMessage 原始报文保留上限（按字符数）；超长截断并计数，不静默截断。
const DefaultMaxRawMessage = 2048

// Options 取数选项。
type Options struct {
	// Encoding 显式指定编码（"" 表示自动探测）。
	Encoding string
	// MaxRawMessage 原始报文保留上限，按字符计。
	MaxRawMessage int
}

// Issue 一条被拦下的问题记录（脏行 / 降级行），带行号与原因，供摘要与回看。
type Issue struct {
	File   string `json:"file"`
	Line   int    `json:"line"`
	Reason string `json:"reason"`
	Raw    string `json:"raw"`
}

// FileSummary 单个文件的取数摘要。
type FileSummary struct {
	File       string `json:"file"`
	Encoding   string `json:"encoding"`
	HeaderLine int    `json:"header_line"`
	TitleRows  int    `json:"title_rows"`
	DataRows   int    `json:"data_rows"`
	Dirty      int    `json:"dirty_rows"`
	Degraded   int    `json:"degraded_rows"`
	OutOfDate  int    `json:"out_of_date_rows"`
	Truncated  int    `json:"truncated_fields"`
}

// Batch 一次取数的结果。
type Batch struct {
	// Events 属于本批次、且时间戳可解析的事件。
	Events []model.AuditEvent
	// Files 逐文件摘要。
	Files []FileSummary
	// Dirty 脏行清单：字段数不符 / 账号列为空 / 账号含控制字符。
	Dirty []Issue
	// Degraded 降级清单：时间戳无法解析（R9，不猜，原文留档）。
	Degraded []Issue
	// OutOfDate 不属于批次日期的行数。
	OutOfDate int
	// TotalRows 读到的数据行总数（含被拦下的行）。
	TotalRows int
	// State 批次状态：ok / empty（空态与成功路径语义区分，Task 6）。
	State string `json:"state"`
	// Empty 空态文案（State=empty 时填写）。
	Empty EmptyBatch `json:"empty,omitempty"`
}

// BatchLocation 批次日期所在时区。院内统一身份日志按北京时间出，固定 +08:00，
// 不依赖宿主机是否装了 tzdata。
var BatchLocation = time.FixedZone("CST", 8*3600)

// ReadAuditDir 读取取数目录下的 CSV/TSV 文件，产出统一事件与各类计数。
//
// batchDate 形如 2026-11-19；不属于该日期的行不进入批次但计数上报。
func ReadAuditDir(dir string, opts Options, batchDate string) (*Batch, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("取数目录不可用 %q：%w", dir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("取数路径不是目录：%q", dir)
	}
	day, err := time.ParseInLocation("2006-01-02", batchDate, BatchLocation)
	if err != nil {
		return nil, fmt.Errorf("批次日期格式错误 %q（应为 2026-11-19）", batchDate)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("取数目录不可读 %q：%w", dir, err)
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".csv", ".tsv":
			names = append(names, e.Name())
		}
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("取数目录 %q 内没有 CSV/TSV 文件", dir)
	}
	sort.Strings(names)

	batch := &Batch{Events: []model.AuditEvent{}, Files: []FileSummary{}, Dirty: []Issue{}, Degraded: []Issue{}}
	for _, name := range names {
		res, err := readAuditFile(filepath.Join(dir, name), opts, day)
		if err != nil {
			return nil, err
		}
		batch.Events = append(batch.Events, res.Events...)
		batch.Files = append(batch.Files, res.Summary)
		batch.Dirty = append(batch.Dirty, res.Dirty...)
		batch.Degraded = append(batch.Degraded, res.Degraded...)
		batch.OutOfDate += res.Summary.OutOfDate
		batch.TotalRows += res.Summary.DataRows
	}
	return batch, nil
}

// FileResult 单个文件的读取结果。
type FileResult struct {
	Summary  FileSummary
	Events   []model.AuditEvent
	Dirty    []Issue
	Degraded []Issue
}

// readAuditFile 读一个 CSV/TSV 文件：探测编码 → 找表头 → 按列名变体映射 → 逐行校验。
func readAuditFile(path string, opts Options, day time.Time) (*FileResult, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取审计文件失败 %q：%w", path, err)
	}
	text, encoding, err := DetectAndDecode(raw, opts.Encoding)
	if err != nil {
		return nil, fmt.Errorf("审计文件 %q：%w", path, err)
	}

	delim := ','
	if strings.EqualFold(filepath.Ext(path), ".tsv") {
		delim = '\t'
	}
	r := csv.NewReader(strings.NewReader(text))
	r.Comma = delim
	// 允许列数不齐的行读进来，由我们自己判脏并计数，而不是让 csv 库直接报错。
	r.FieldsPerRecord = -1
	r.LazyQuotes = false
	r.ReuseRecord = false

	maxRaw := opts.MaxRawMessage
	if maxRaw <= 0 {
		maxRaw = DefaultMaxRawMessage
	}

	res := &FileResult{Events: []model.AuditEvent{}, Dirty: []Issue{}, Degraded: []Issue{}}
	res.Summary = FileSummary{File: filepath.Base(path), Encoding: encoding}

	var colmap ColumnMap
	haveHeader := false
	for {
		rec, err := r.Read()
		if err != nil {
			if err.Error() == "EOF" {
				break
			}
			return nil, fmt.Errorf("审计文件 %q 解析失败：%w", path, err)
		}
		line, _ := r.FieldPos(0)

		if !haveHeader {
			if !LooksLikeHeader(rec) {
				res.Summary.TitleRows++
				continue
			}
			cm, cerr := ResolveColumns(rec)
			if cerr != nil {
				return nil, fmt.Errorf("审计文件 %q：%w", path, cerr)
			}
			colmap = cm
			haveHeader = true
			res.Summary.HeaderLine = line
			continue
		}

		res.Summary.DataRows++
		if len(rec) != len(colmap.Header()) {
			res.Summary.Dirty++
			res.Dirty = append(res.Dirty, Issue{
				File:   res.Summary.File,
				Line:   line,
				Reason: fmt.Sprintf("字段数不符（表头 %d 列，本行 %d 列）", len(colmap.Header()), len(rec)),
				Raw:    truncate(strings.Join(rec, " "), 160),
			})
			continue
		}

		account := strings.TrimSpace(cell(rec, colmap, ColAccountID))
		if account == "" {
			res.Summary.Dirty++
			res.Dirty = append(res.Dirty, Issue{
				File:   res.Summary.File,
				Line:   line,
				Reason: "账号列为空，无法绑定主键（拒判不猜）",
				Raw:    truncate(strings.Join(rec, " "), 160),
			})
			continue
		}
		if hasControlChar(account) {
			res.Summary.Dirty++
			res.Dirty = append(res.Dirty, Issue{
				File:   res.Summary.File,
				Line:   line,
				Reason: "账号含控制字符（制表符/换行等），一行出现多个账号",
				Raw:    truncate(strings.Join(rec, " "), 160),
			})
			continue
		}

		tsRaw := strings.TrimSpace(cell(rec, colmap, ColTimestamp))
		ts, terr := ParseTimestamp(tsRaw)
		if terr != nil {
			res.Summary.Degraded++
			res.Degraded = append(res.Degraded, Issue{
				File:   res.Summary.File,
				Line:   line,
				Reason: "时间戳无法解析（不猜，计入降级）",
				Raw:    truncate(tsRaw, 120),
			})
			continue
		}
		if ts.In(BatchLocation).Format("2006-01-02") != day.Format("2006-01-02") {
			res.Summary.OutOfDate++
			continue
		}

		rawMsg := strings.TrimSpace(cell(rec, colmap, ColRawMessage))
		if runeLen(rawMsg) > maxRaw {
			rawMsg = truncate(rawMsg, maxRaw)
			res.Summary.Truncated++
		}

		res.Events = append(res.Events, model.AuditEvent{
			Timestamp:    tsRaw,
			AccountID:    account,
			ClientIP:     strings.TrimSpace(cell(rec, colmap, ColClientIP)),
			TerminalID:   strings.TrimSpace(cell(rec, colmap, ColTerminalID)),
			EventCode:    strings.TrimSpace(cell(rec, colmap, ColEventCode)),
			Outcome:      strings.TrimSpace(cell(rec, colmap, ColOutcome)),
			RawMessage:   rawMsg,
			SourceLineNo: line,
		})
	}

	if !haveHeader {
		return nil, fmt.Errorf("审计文件 %q 未找到表头行（缺列名，无法定位必填列）", path)
	}
	return res, nil
}

// cell 取某内部字段在当前行的值；列不存在时返回空串。
func cell(rec []string, cm ColumnMap, field string) string {
	idx, ok := cm.Lookup(field)
	if !ok || idx >= len(rec) {
		return ""
	}
	return rec[idx]
}

var dateRe = regexp.MustCompile(`^/Date\((-?\d+)\)`)

// ParseTimestamp 解析三种时间戳形态：ISO8601、/Date(...)/、epoch 毫秒。
//
// 解析失败返回错误，调用方计入 degraded，不得猜测时间。
func ParseTimestamp(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, fmt.Errorf("时间戳为空")
	}
	if m := dateRe.FindStringSubmatch(s); m != nil {
		ms, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return time.Time{}, fmt.Errorf("无法解析 /Date() 时间戳 %q", s)
		}
		return time.UnixMilli(ms).UTC(), nil
	}
	if ms, err := strconv.ParseInt(s, 10, 64); err == nil {
		switch {
		case ms > 1e12:
			return time.UnixMilli(ms).UTC(), nil
		case ms > 1e9:
			return time.Unix(ms, 0).UTC(), nil
		}
		return time.Time{}, fmt.Errorf("数值时间戳长度异常 %q", s)
	}
	layouts := []string{
		time.RFC3339Nano,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02 15:04:05.000",
	}
	for _, layout := range layouts {
		if t, err := time.ParseInLocation(layout, s, BatchLocation); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("无法解析时间戳 %q", s)
}

// hasControlChar 判断字符串里是否有制表符、换行等控制字符。
func hasControlChar(s string) bool {
	for _, r := range s {
		if r == '\t' || r == '\n' || r == '\r' || unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// truncate 按字符截断（不切碎多字节字符）。
func truncate(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// runeLen 字符串字符数。
func runeLen(s string) int { return len([]rune(s)) }
