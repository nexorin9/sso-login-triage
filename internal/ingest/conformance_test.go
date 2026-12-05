package ingest

import (
	"database/sql/driver"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"sso-login-triage/internal/model"
)

const fixtures12 = "../../tests/fixtures/sso_sample_12rows.csv"

// loadFixtureEvents 直接从 fixtures 用 encoding/csv 解析出期望的 12 条字段（UTF-8）。
// 作为「唯一输入」的基准值，三路都必须与它逐字段相等。
func loadFixtureEvents(t *testing.T) []model.AuditEvent {
	t.Helper()
	text, err := readUTF8File(fixtures12)
	if err != nil {
		t.Fatal(err)
	}
	rows := parseCSVRows(text)
	if len(rows) != 12 {
		t.Fatalf("fixtures 应 12 行，实际 %d", len(rows))
	}
	out := make([]model.AuditEvent, 0, 12)
	for _, c := range rows {
		out = append(out, model.AuditEvent{
			Timestamp: c[0], AccountID: c[1], ClientIP: c[2], TerminalID: c[3],
			EventCode: c[4], Outcome: c[5], RawMessage: c[6],
		})
	}
	return out
}

func TestConformanceThreeAdapters(t *testing.T) {
	want := loadFixtureEvents(t)

	// 路 1：文件投递（真实读 fixtures 里的审计样例文件）。
	// 单独建临时目录只放审计样例，避免同目录的工单 fixture 干扰。
	dir := t.TempDir()
	src, err := readUTF8File(fixtures12)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeTextFile(filepath.Join(dir, "sso_sample.csv"), src); err != nil {
		t.Fatal(err)
	}
	fileBatch, err := ReadAuditDir(dir, Options{Encoding: EncodingUTF8}, "2026-11-19")
	if err != nil {
		t.Fatal(err)
	}
	if len(fileBatch.Events) != 12 {
		t.Fatalf("文件路事件数 %d，期望 12", len(fileBatch.Events))
	}

	// 路 2：只读视图（用同一份字段构造 fake 行）。
	dbRows := make([][]driver.Value, 0, 12)
	for _, e := range want {
		dbRows = append(dbRows, []driver.Value{e.Timestamp, e.AccountID, e.ClientIP, e.TerminalID, e.EventCode, e.Outcome, e.RawMessage})
	}
	name, _ := registerFake(dbRows, ExpectedViewColumns, nil)
	db, err := OpenDBView(DBViewOptions{DSN: "fake://x", Driver: name, PageSize: 500, BatchDate: "2026-11-19"})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dbRes, err := ReadDBView(db, DBViewOptions{Driver: name, PageSize: 500, BatchDate: "2026-11-19"})
	if err != nil {
		t.Fatal(err)
	}

	// 路 3：接口（httptest 替身返回同一份字段）。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(apiPage{Events: want})
	}))
	defer srv.Close()
	apiRes, err := ReadAPI(APIOptions{BaseURL: srv.URL, Token: "tok", HTTPClient: srv.Client(), MaxRetries: 2})
	if err != nil {
		t.Fatal(err)
	}

	// 逐字段比对三路（source_line_no 除外：视图与接口不产生物理行号）。
	for i := range want {
		fileEv := fileBatch.Events[i]
		dbEv := dbRes.Events[i]
		apiEv := apiRes.Events[i]
		if !equalExceptLine(want[i], fileEv) {
			t.Errorf("第 %d 条文件路与基准不等\n want=%+v\n got =%+v", i+1, want[i], fileEv)
		}
		if !equalExceptLine(want[i], dbEv) {
			t.Errorf("第 %d 条视图路与基准不等\n want=%+v\n got =%+v", i+1, want[i], dbEv)
		}
		if !equalExceptLine(want[i], apiEv) {
			t.Errorf("第 %d 条接口路与基准不等\n want=%+v\n got =%+v", i+1, want[i], apiEv)
		}
	}
}

// equalExceptLine 逐字段相等（source_line_no 豁免），不等时打印逐字段 diff。
func equalExceptLine(a, b model.AuditEvent) bool {
	if a.Timestamp != b.Timestamp || a.AccountID != b.AccountID || a.ClientIP != b.ClientIP ||
		a.TerminalID != b.TerminalID || a.EventCode != b.EventCode || a.Outcome != b.Outcome ||
		a.RawMessage != b.RawMessage {
		return false
	}
	return true
}

func TestConformanceFailures(t *testing.T) {
	t.Run("FileMissingColumn", func(t *testing.T) {
		dir := t.TempDir()
		writeGB18030(t, filepath.Join(dir, "bad.csv"), "timestamp,ip,code\n2026-11-19T08:00:00+08:00,10.0.0.1,PASSWORD_MISMATCH\n")
		err := FirstMissingColumnError(dir, Options{})
		if err == nil || !strings.Contains(err.Error(), "account_id") {
			t.Errorf("文件缺列应报错点名 account_id：%v", err)
		}
	})
	t.Run("DBNoPermission", func(t *testing.T) {
		err := ClassifyDBError(errorsNew("permission denied"), "postgres")
		if err == nil || !strings.Contains(err.Error(), "只读账号无权限") {
			t.Errorf("视图无权限应分类：%v", err)
		}
	})
	t.Run("APITimeout", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusGatewayTimeout)
		}))
		defer srv.Close()
		_, err := ReadAPI(APIOptions{BaseURL: srv.URL, Token: "t", HTTPClient: srv.Client(), MaxRetries: 0})
		if err == nil || !strings.Contains(err.Error(), "5xx") {
			t.Errorf("接口 504 应按 5xx 分类：%v", err)
		}
	})
}
