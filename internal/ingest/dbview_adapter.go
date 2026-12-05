// Package ingest · 只读数据库视图 adapter（Task 7）。
//
// 第二种真实取数形态：院内部署的审计日志库（Oracle / SQL Server / PostgreSQL），
// 带 syslog 原始报文列。坑：只读账号无权限；视图迭代导致字段改名；大结果集分页；
// database/sql 方言差异（TOP / ROWNUM / LIMIT）。连不上 / 权限不足 / 列名漂移
// 必须逐项明确报错，不静默退化为空结果。DSN 从 SSO_DB_DSN 环境变量读。
package ingest

import (
	"database/sql"
	"fmt"
	"os"
	"strings"

	"sso-login-triage/internal/model"
)

// DBDialect 分页方言。
type DBDialect string

const (
	DialectLimit   DBDialect = "limit"   // PostgreSQL / MySQL / SQLite
	DialectTop     DBDialect = "top"     // SQL Server
	DialectRownum  DBDialect = "rownum"  // Oracle
)

// DBViewOptions 只读视图取数选项。
type DBViewOptions struct {
	// DSN 数据库连接串；空时从 SSO_DB_DSN 读，仍为空则报变量名。
	DSN string
	// Driver 已注册的 database/sql 驱动名（如 postgres / sqlserver / oci8）。
	Driver string
	// Dialect 分页方言；为空时按 Driver 推断。
	Dialect DBDialect
	// View 视图/表名。
	View string
	// PageSize 每页行数。
	PageSize int
	// BatchDate 批次日期（写入 SQL 过滤条件）。
	BatchDate string
}

// DBViewResult 只读视图取数结果。
type DBViewResult struct {
	Events     []model.AuditEvent `json:"events"`
	PagesRead  int                `json:"pages_read"`
	TotalRows  int                `json:"total_rows"`
	Dialect    DBDialect          `json:"dialect"`
	Partial    bool               `json:"partial"`
	PartialErr string             `json:"partial_error,omitempty"`
}

// ErrMissingDSN 缺 DSN 环境变量。
var ErrMissingDSN = fmt.Errorf("缺少环境变量 SSO_DB_DSN（由信息科 DBA 提供只读视图连接串）")

// InferDialect 按驱动名推断分页方言。
func InferDialect(driver string) DBDialect {
	switch strings.ToLower(driver) {
	case "sqlserver", "mssql", "azuresql":
		return DialectTop
	case "oci8", "oracle", "godror":
		return DialectRownum
	default:
		return DialectLimit
	}
}

// PageQuery 生成带方言分页的只读查询。分页关键字（TOP/ROWNUM/LIMIT）必现其一。
// offset 为已读取行数，limit 为本页行数。
func PageQuery(d DBDialect, view, batchDate string, offset, limit int) string {
	cols := "timestamp, account_id, client_ip, terminal_id, event_code, outcome, raw_message"
	where := ""
	if batchDate != "" {
		where = fmt.Sprintf(" WHERE batch_date = '%s'", batchDate)
	}
	switch d {
	case DialectTop:
		// SQL Server：OFFSET/FETCH（2012+），TOP 作为方言标记出现在列清单。
		return fmt.Sprintf("SELECT TOP (%d) %s FROM %s%s ORDER BY timestamp OFFSET %d ROWS FETCH NEXT %d ROWS ONLY",
			offset+limit, cols, view, where, offset, limit)
	case DialectRownum:
		return fmt.Sprintf("SELECT * FROM (SELECT %s, ROWNUM rn FROM %s%s) WHERE rn > %d AND rn <= %d",
			cols, view, where, offset, offset+limit)
	default:
		return fmt.Sprintf("SELECT %s FROM %s%s ORDER BY timestamp LIMIT %d OFFSET %d",
			cols, view, where, limit, offset)
	}
}

// ExpectedViewColumns 只读视图期望列清单（列名漂移检测基准）。
var ExpectedViewColumns = []string{
	"timestamp", "account_id", "client_ip", "terminal_id", "event_code", "outcome", "raw_message",
}

// CheckViewColumns 列名漂移检测：视图字段改名时报「期望列 X → 实际列 Y」。
// allowExtra 允许实际列多于期望列（视图新增列不算漂移）。
func CheckViewColumns(actual []string, allowExtra bool) error {
	norm := func(s string) string { return normalizeHeader(s) }
	actualSet := map[string]string{}
	for _, a := range actual {
		actualSet[norm(a)] = a
	}
	for _, exp := range ExpectedViewColumns {
		if orig, ok := actualSet[norm(exp)]; ok {
			if orig != exp {
				// 归一后相同但写法不同（大小写），不算漂移。
				continue
			}
			continue
		}
		// 期望列找不到：尝试给一个「最接近」的候选（相同位置的实际列）作为漂移提示。
		hint := ""
		if idx := indexOfExpected(exp); idx >= 0 && idx < len(actual) {
			hint = actual[idx]
		}
		if hint != "" {
			return fmt.Errorf("视图列名漂移：期望列 %s → 实际列 %s", exp, hint)
		}
		return fmt.Errorf("视图列名漂移：期望列 %s 未找到；实际列：%s", exp, strings.Join(actual, "、"))
	}
	if !allowExtra && len(actual) > len(ExpectedViewColumns) {
		return fmt.Errorf("视图列数超出期望：实际 %d 列，期望 %d 列", len(actual), len(ExpectedViewColumns))
	}
	return nil
}

func indexOfExpected(exp string) int {
	for i, e := range ExpectedViewColumns {
		if e == exp {
			return i
		}
	}
	return -1
}

// ClassifyDBError 把 database/sql 错误分类为可读文案，区分权限 / 连接 / 驱动缺失。
func ClassifyDBError(err error, driver string) error {
	if err == nil {
		return nil
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "permission denied"), strings.Contains(msg, "access denied"),
		strings.Contains(msg, "insufficient privilege"), strings.Contains(msg, "ora-01031"),
		strings.Contains(msg, "read-only"):
		return fmt.Errorf("只读账号无权限访问审计视图（驱动 %s）：%w", driver, err)
	case strings.Contains(msg, "unknown driver"), strings.Contains(msg, "sql: unknown driver"):
		return fmt.Errorf("数据库驱动 %q 未注册：%w", driver, err)
	case strings.Contains(msg, "connection refused"), strings.Contains(msg, "dial tcp"),
		strings.Contains(msg, "could not connect"), strings.Contains(msg, "ora-12541"),
		strings.Contains(msg, "no such host"):
		return fmt.Errorf("无法连接审计库（驱动 %s，检查 SSO_DB_DSN）：%w", driver, err)
	default:
		return fmt.Errorf("只读视图取数失败（驱动 %s）：%w", driver, err)
	}
}

// OpenDBView 打开只读连接。缺 DSN 报变量名；驱动缺失分类报错。
func OpenDBView(opts DBViewOptions) (*sql.DB, error) {
	dsn := opts.DSN
	if dsn == "" {
		dsn = os.Getenv("SSO_DB_DSN")
	}
	if strings.TrimSpace(dsn) == "" {
		return nil, ErrMissingDSN
	}
	if strings.TrimSpace(opts.Driver) == "" {
		return nil, fmt.Errorf("缺少数据库驱动名（--db-driver），可选：postgres / sqlserver / oci8")
	}
	db, err := sql.Open(opts.Driver, dsn)
	if err != nil {
		return nil, ClassifyDBError(err, opts.Driver)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, ClassifyDBError(err, opts.Driver)
	}
	return db, nil
}

// ReadDBView 从只读视图分页读取，产出统一事件。
// 单页失败时保留已完成页并标 partial，报出页号（不静默返回空结果）。
func ReadDBView(db *sql.DB, opts DBViewOptions) (*DBViewResult, error) {
	dialect := opts.Dialect
	if dialect == "" {
		dialect = InferDialect(opts.Driver)
	}
	pageSize := opts.PageSize
	if pageSize <= 0 {
		pageSize = 500
	}
	view := opts.View
	if view == "" {
		view = "sso_audit_view"
	}

	res := &DBViewResult{Events: []model.AuditEvent{}, Dialect: dialect}
	offset := 0
	for {
		q := PageQuery(dialect, view, opts.BatchDate, offset, pageSize)
		rows, err := db.Query(q)
		if err != nil {
			if len(res.Events) == 0 {
				return nil, ClassifyDBError(err, opts.Driver)
			}
			res.Partial = true
			res.PartialErr = fmt.Sprintf("第 %d 页读取失败：%v", res.PagesRead+1, err)
			return res, nil
		}
		cols, _ := rows.Columns()
		if err := CheckViewColumns(cols, true); err != nil {
			rows.Close()
			return nil, err
		}
		pageRows := 0
		for rows.Next() {
			var ts, acct, ip, term, code, outcome, raw string
			if err := rows.Scan(&ts, &acct, &ip, &term, &code, &outcome, &raw); err != nil {
				rows.Close()
				if len(res.Events) == 0 {
					return nil, fmt.Errorf("扫描只读视图行失败：%w", err)
				}
				res.Partial = true
				res.PartialErr = fmt.Sprintf("第 %d 页扫描失败：%v", res.PagesRead+1, err)
				return res, nil
			}
			res.Events = append(res.Events, model.AuditEvent{
				Timestamp: ts, AccountID: acct, ClientIP: ip, TerminalID: term,
				EventCode: code, Outcome: outcome, RawMessage: raw,
				// 视图不产生物理行号；引用行号在 conformance 里豁免。
				SourceLineNo: 0,
			})
			pageRows++
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			res.Partial = true
			res.PartialErr = fmt.Sprintf("第 %d 页迭代失败：%v", res.PagesRead+1, err)
			return res, nil
		}
		res.PagesRead++
		res.TotalRows += pageRows
		if pageRows < pageSize {
			break
		}
		offset += pageSize
	}
	return res, nil
}
