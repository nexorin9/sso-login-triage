// Package ingest · 文件投递 adapter（Task 5 / Task 6）。
//
// 第一种真实取数形态：SSO/CAS 审计日志按小时或按日导出到目录。
// 主体读取逻辑在 csv.go（编码探测、列名变体、多表头、三时间戳、脏行计数）；
// 本文件补上「入口 + 失败路径」：缺列错态、编码不可判、空批次空态、超长字段计数。
package ingest

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"sso-login-triage/internal/model"
)

// 批次状态：成功 / 空态（与成功路径的退出语义区分，但不作为错误返回）。
const (
	BatchStateOK    = "ok"
	BatchStateEmpty = "empty"
)

// MissingColumnError 缺列错态：点名缺失列名、实际列名，并建议 --encoding。
type MissingColumnError struct {
	Missing []string
	Actual  []string
	File    string
}

func (e *MissingColumnError) Error() string {
	return fmt.Sprintf("文件 %s 缺失列 %s；实际列名：%s；建议核对导出格式或用 --encoding 指定编码",
		e.File, strings.Join(e.Missing, "、"), strings.Join(e.Actual, "、"))
}

// EmptyBatch 空批次结果：零行时明确说明「本批次无登录失败流水」，附下一步动作。
type EmptyBatch struct {
	Message string `json:"message"`
	Hint    string `json:"hint"`
}

// NewEmptyBatch 构造空态文案（Task 6 step 3）。
func NewEmptyBatch(date string) EmptyBatch {
	return EmptyBatch{
		Message: fmt.Sprintf("本批次 %s 无登录失败流水", date),
		Hint:    "检查 --date 与取数目录是否正确，确认文件已投递到 SSO_AUDIT_DIR",
	}
}

// ReadFileAdapter 是文件投递形态的显式入口（Task 5）。
// 它在 ReadAuditDir 的结果上区分空态：零数据行时不报错，而是返回 Batch.State=empty
// 与空态文案，供 CLI 以不同于「错态」的语义呈现。
func ReadFileAdapter(dir string, opts Options, batchDate string) (*Batch, error) {
	batch, err := ReadAuditDir(dir, opts, batchDate)
	if err != nil {
		return nil, err
	}
	if batch.TotalRows == 0 && len(batch.Events) == 0 {
		batch.State = BatchStateEmpty
		batch.Empty = NewEmptyBatch(batchDate)
	} else {
		batch.State = BatchStateOK
	}
	return batch, nil
}

// FirstMissingColumnError 扫描目录里所有 CSV/TSV 的表头，返回第一个缺列错态。
// 供失败路径测试直接断言「缺哪一列 + 实际有哪些列」。
func FirstMissingColumnError(dir string, opts Options) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("取数目录不可用 %q：%w", dir, err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".csv", ".tsv":
		default:
			continue
		}
		raw, rerr := os.ReadFile(filepath.Join(dir, e.Name()))
		if rerr != nil {
			return rerr
		}
		text, _, derr := DetectAndDecode(raw, opts.Encoding)
		if derr != nil {
			return derr
		}
		delim := ','
		if strings.EqualFold(filepath.Ext(e.Name()), ".tsv") {
			delim = '\t'
		}
		header := firstHeader(text, delim)
		if header == nil {
			continue
		}
		_, cerr := ResolveColumns(header)
		if cerr != nil {
			return &MissingColumnError{Missing: MissingColumns(header), Actual: header, File: e.Name()}
		}
	}
	return nil
}

// firstHeader 找到第一个「看起来像表头」的行（跳过标题行）。
func firstHeader(text string, delim rune) []string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		parts := strings.Split(line, string(delim))
		if LooksLikeHeader(parts) {
			return parts
		}
	}
	return nil
}

// IsEncodingUnknown 判断错误是否为编码不可判（供 CLI 决定提示 --encoding）。
func IsEncodingUnknown(err error) bool {
	return errors.Is(err, ErrEncodingUnknown)
}

// EnsureEventsNonNil 保证事件切片非 nil（空结果也要有完整结构，不返回 nil 冒充）。
func EnsureEventsNonNil(batch *Batch) {
	if batch.Events == nil {
		batch.Events = []model.AuditEvent{}
	}
}
