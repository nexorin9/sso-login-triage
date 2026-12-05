package ingest

import (
	"database/sql"
	"database/sql/driver"
	"fmt"
	"io"
	"strings"
	"sync"
)

// 轻量内存 SQL 驱动替身（仅测试层）：记录执行过的 SQL，返回预设行。
// 不连真实生产库，只用于断言分页方言与错误路径。
type fakeDriver struct {
	mu       sync.Mutex
	queries  *[]string
	rows     [][]driver.Value
	cols     []string
	queryErr error
}

var fakeCounter int
var fakeDrivers = map[string]*fakeDriver{}
var fakeMu sync.Mutex

func registerFake(rows [][]driver.Value, cols []string, queryErr error) (string, *fakeDriver) {
	fakeMu.Lock()
	defer fakeMu.Unlock()
	fakeCounter++
	name := fmt.Sprintf("fake%d", fakeCounter)
	queries := &[]string{}
	fd := &fakeDriver{queries: queries, rows: rows, cols: cols, queryErr: queryErr}
	if _, exists := fakeDrivers[name]; !exists {
		sql.Register(name, fd)
		fakeDrivers[name] = fd
	}
	return name, fd
}

func (d *fakeDriver) Open(string) (driver.Conn, error) { return &fakeConn{d: d}, nil }

type fakeConn struct{ d *fakeDriver }

func (c *fakeConn) Prepare(query string) (driver.Stmt, error) { return &fakeStmt{c: c, q: query}, nil }
func (c *fakeConn) Close() error                             { return nil }
func (c *fakeConn) Begin() (driver.Tx, error)                 { return nil, fmt.Errorf("no tx") }
func (c *fakeConn) Ping() error                              { return nil }

type fakeStmt struct {
	c *fakeConn
	q string
}

func (s *fakeStmt) Close() error  { return nil }
func (s *fakeStmt) NumInput() int { return -1 }
func (s *fakeStmt) Exec([]driver.Value) (driver.Result, error) {
	return nil, fmt.Errorf("no exec")
}
func (s *fakeStmt) Query([]driver.Value) (driver.Rows, error) {
	d := s.c.d
	d.mu.Lock()
	*d.queries = append(*d.queries, s.q)
	qerr := d.queryErr
	rows := d.rows
	cols := d.cols
	d.mu.Unlock()
	if qerr != nil {
		return nil, qerr
	}
	return &fakeRows{cols: cols, rows: rows}, nil
}

type fakeRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *fakeRows) Columns() []string {
	if len(r.cols) > 0 {
		return r.cols
	}
	return ExpectedViewColumns
}
func (r *fakeRows) Close() error { return nil }
func (r *fakeRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

// 让 fmt 包被实际使用（部分 Go 版本对未使用 import 严格）。
var _ = fmt.Sprintf
var _ = strings.Contains
