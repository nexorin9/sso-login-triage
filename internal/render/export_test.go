package render

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"sso-login-triage/internal/model"
)

func sampleExportInput() ExportInput {
	return ExportInput{
		Batch:    "2026-11-19",
		Clusters: []model.Cluster{{ID: "c1", SymptomClass: "password_error", Count: 2}},
		Answers: []model.Answer{{
			ClusterID: "c1", SourceClass: "password_error",
			Reasons:  []string{"密码连续错误触发锁定"},
			Reply:    "已核对账号状态，请重置密码后重试。来源 10.20.3.45。",
			Evidence: []model.Evidence{{TicketID: "T-100", LineNo: 12, Snippet: "client_ip=10.20.3.45 密码错误"}},
		}},
		ClusterRows: []map[string]any{{
			"account_id": "zhangsan", "terminal_id": "TERM-01", "event_code": "PASSWORD_ERROR",
			"symptom_class": "password_error", "answer_summary": "密码错误锁定",
			"evidence": "T-100:12 来源 10.20.3.45", "status": "待确认", "time": "2026-11-19T09:00:00+08:00",
		}},
		Receipts: []json.RawMessage{json.RawMessage(`{"idem_key":"k","status":"written","ticket_id":"ITSM-1"}`)},
	}
}

func TestExportThreeArtifacts(t *testing.T) {
	dir := t.TempDir()
	res, err := Export(dir, sampleExportInput())
	if err != nil {
		t.Fatalf("导出应成功：%v", err)
	}
	for _, p := range []string{res.AnswersPath, res.ClustersPath, res.ReceiptsPath} {
		fi, err := os.Stat(p)
		if err != nil || fi.Size() == 0 {
			t.Errorf("三件产物应齐全且非空：%s err=%v", p, err)
		}
	}
	b, _ := os.ReadFile(res.ClustersPath)
	if len(b) < 3 || b[0] != 0xEF || b[1] != 0xBB || b[2] != 0xBF {
		t.Errorf("CSV 应带 UTF-8 BOM：% x", b[:3])
	}
	csvText := string(b[3:])
	header := strings.Split(strings.Split(csvText, "\n")[0], ",")
	if strings.Join(header, "|") != strings.Join(CSVHeader, "|") {
		t.Errorf("CSV 表头固定：got %v want %v", header, CSVHeader)
	}
	if strings.Contains(csvText, "\r\n") {
		t.Error("CSV 换行应统一为 LF")
	}
}

func TestExportWhitelist(t *testing.T) {
	dir := t.TempDir()
	in := sampleExportInput()
	// 台账行注入白名单外字段：字段白名单应把它们过滤掉，产物中不出现。
	in.ClusterRows[0]["patient_name"] = "张三"
	in.ClusterRows[0]["mrn"] = "MRN-123"
	in.ClusterRows[0]["id_card"] = "110101199001011234"
	res, err := Export(dir, in)
	if err != nil {
		t.Fatalf("白名单外字段应被过滤，导出应成功：%v", err)
	}
	for _, p := range []string{res.AnswersPath, res.ClustersPath, res.ReceiptsPath} {
		b, _ := os.ReadFile(p)
		text := string(b)
		for _, forbidden := range []string{"patient_name", "mrn", "id_card", "姓名"} {
			if strings.Contains(text, forbidden) {
				t.Errorf("白名单外字段 %s 不应出现在 %s", forbidden, p)
			}
		}
	}
	// 高风险字段借回执 JSON 透传时，字段名扫描命中并拒绝导出。
	in2 := sampleExportInput()
	in2.Receipts = []json.RawMessage{json.RawMessage(`{"patient_name":"张三","status":"written"}`)}
	_, err = Export(t.TempDir(), in2)
	var pde *PatientDataError
	if !errors.As(err, &pde) {
		t.Fatalf("回执中的患者字段应拒绝导出：%v", err)
	}
	if pde.File != "writeback_receipts.json" || !strings.Contains(pde.Field, "patient") {
		t.Errorf("应报出命中文件与字段：%+v", pde)
	}
}

func TestExportRejectsPatientIdentifiers(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*ExportInput)
		field  string
	}{
		{"身份证", func(in *ExportInput) {
			in.Answers[0].Reply = "患者身份证 110101199001011234 请核对"
		}, "身份证"},
		{"手机号", func(in *ExportInput) {
			in.Answers[0].Reply = "联系 13812345678 确认"
		}, "手机号"},
		{"住院号", func(in *ExportInput) {
			in.Answers[0].Reply = "住院号 123456 对应账号"
		}, "住院号"},
		{"病案号", func(in *ExportInput) {
			in.Answers[0].Reply = "病案号 MRN 987654 请查"
		}, "病案号"},
		{"姓名", func(in *ExportInput) {
			in.Answers[0].Reply = "姓名 张三 已核对"
		}, "姓名"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := sampleExportInput()
			tc.mutate(&in)
			_, err := Export(t.TempDir(), in)
			var pde *PatientDataError
			if !errors.As(err, &pde) {
				t.Fatalf("%s 应拒绝导出：%v", tc.name, err)
			}
			if pde.Pattern != tc.field {
				t.Errorf("命中规则应为 %s，实际 %s", tc.field, pde.Pattern)
			}
			if pde.File == "" || pde.Field == "" {
				t.Errorf("应报出命中文件与字段：%+v", pde)
			}
			if !strings.Contains(err.Error(), "拒绝导出") {
				t.Errorf("报错文案应说明拒绝导出：%v", err)
			}
		})
	}
}

func TestExportMasksIP(t *testing.T) {
	res, err := Export(t.TempDir(), sampleExportInput())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{res.AnswersPath, res.ClustersPath, res.ReceiptsPath} {
		b, _ := os.ReadFile(p)
		text := string(b)
		if strings.Contains(text, "10.20.3.45") {
			t.Errorf("IP 末段应置 0：%s", p)
		}
		if p == res.AnswersPath || p == res.ClustersPath {
			if !strings.Contains(text, "10.20.3.0") {
				t.Errorf("脱敏后的 IP 应保留前三段：%s", p)
			}
		}
	}
	if got := MaskIP("client=192.168.1.77"); got != "client=192.168.1.0" {
		t.Errorf("MaskIP 失败：%s", got)
	}
}

func TestExportEmptyBatch(t *testing.T) {
	res, err := Export(t.TempDir(), ExportInput{Batch: "  ", Answers: []model.Answer{}})
	if err == nil || res.AnswersPath != "" {
		t.Errorf("空批次应拒绝导出：err=%v res=%+v", err, res)
	}
}
