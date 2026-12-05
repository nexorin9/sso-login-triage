package ingest

import (
	"database/sql/driver"
	"errors"
	"strings"
	"testing"
)

func sampleDBRows(n int) [][]driver.Value {
	rows := make([][]driver.Value, 0, n)
	for i := 0; i < n; i++ {
		rows = append(rows, []driver.Value{
			"2026-11-19T08:00:00+08:00", "u1", "10.0.0.1", "PC-01",
			"PASSWORD_MISMATCH", "FAIL", "密码错误",
		})
	}
	return rows
}

func TestDbViewPaginationDialects(t *testing.T) {
	cases := []struct {
		dialect DBDialect
		keyword string
	}{
		{DialectLimit, "LIMIT"},
		{DialectTop, "TOP"},
		{DialectRownum, "ROWNUM"},
	}
	for _, c := range cases {
		q := PageQuery(c.dialect, "sso_audit_view", "2026-11-19", 0, 500)
		if !strings.Contains(strings.ToUpper(q), c.keyword) {
			t.Errorf("方言 %s 的分页 SQL 未含 %s：%s", c.dialect, c.keyword, q)
		}
	}
}

func TestDbViewReadAndInfer(t *testing.T) {
	name, fd := registerFake(sampleDBRows(3), ExpectedViewColumns, nil)
	db, err := OpenDBView(DBViewOptions{DSN: "fake://x", Driver: name, View: "sso_audit_view", PageSize: 500, BatchDate: "2026-11-19"})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	res, err := ReadDBView(db, DBViewOptions{Driver: name, View: "sso_audit_view", PageSize: 500, BatchDate: "2026-11-19"})
	if err != nil {
		t.Fatal(err)
	}
	if res.TotalRows != 3 || len(res.Events) != 3 {
		t.Errorf("读取行数 %d / 事件 %d，期望 3/3", res.TotalRows, len(res.Events))
	}
	fd.mu.Lock()
	queries := append([]string{}, (*fd.queries)...)
	fd.mu.Unlock()
	if len(queries) == 0 || !strings.Contains(strings.ToUpper(queries[0]), "LIMIT") {
		t.Errorf("未生成 LIMIT 分页 SQL：%v", queries)
	}

	// 方言推断。
	if InferDialect("sqlserver") != DialectTop || InferDialect("oci8") != DialectRownum || InferDialect("postgres") != DialectLimit {
		t.Error("方言推断错误")
	}
}

func TestDbViewColumnDrift(t *testing.T) {
	drifted := []string{"timestamp", "user", "client_ip", "terminal_id", "event_code", "outcome", "raw_message"}
	err := CheckViewColumns(drifted, true)
	if err == nil {
		t.Fatal("列名漂移应报错")
	}
	if !strings.Contains(err.Error(), "account_id") || !strings.Contains(err.Error(), "user") {
		t.Errorf("应报「期望列 X → 实际列 Y」，实际：%v", err)
	}
}

func TestDbViewPermissionAndDSN(t *testing.T) {
	// 权限失败分类。
	err := ClassifyDBError(errors.New("permission denied for relation sso_audit_view"), "postgres")
	if err == nil || !strings.Contains(err.Error(), "只读账号无权限") {
		t.Errorf("权限失败文案错误：%v", err)
	}
	// 连接失败分类。
	err = ClassifyDBError(errors.New("dial tcp 10.0.0.1:5432: connection refused"), "postgres")
	if err == nil || !strings.Contains(err.Error(), "无法连接审计库") {
		t.Errorf("连接失败文案错误：%v", err)
	}
	// 缺 DSN 报变量名。
	_ = ErrMissingDSN
	if !strings.Contains(ErrMissingDSN.Error(), "SSO_DB_DSN") {
		t.Errorf("缺 DSN 错误应点名变量：%v", ErrMissingDSN)
	}
}
