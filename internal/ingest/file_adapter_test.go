package ingest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

// writeGB18030 把 UTF-8 文本写成 GB18030 文件（模拟厂商真实导出）。
func writeGB18030(t *testing.T, path, text string) {
	t.Helper()
	b, _, err := transform.Bytes(simplifiedchinese.GB18030.NewEncoder(), []byte(text))
	if err != nil {
		t.Fatalf("编码 GB18030 失败：%v", err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatalf("写文件失败：%v", err)
	}
}

const fileAdapterSample = `统一身份认证失败流水导出
timestamp,user,client_ip,terminal_id,event_code,outcome,raw_message
2026-11-19T08:12:03+08:00,zhangsan,10.24.7.31,PC-NURS-03,CAS_TICKET_EXPIRED,FAIL,CAS ticket 已过期请重新登录
/Date(1795047123000)/,lisi,10.24.7.44,PC-DOC-01,PASSWORD_MISMATCH,FAIL,用户输入的密码与系统记录不一致
1795047123000,wangwu,10.24.7.9,PC-EMP-02,CAS_VALIDATE_FAIL,FAIL,服务端校验未通过
BAD-TIMESTAMP,zhaoliu,10.24.7.8,PC-EMP-01,SESSION_TIMEOUT,FAIL,时间戳坏掉应计入降级
,liqi,10.24.7.7,PC-EMP-03,PASSWORD_MISMATCH,FAIL,空时间戳降级

`

func TestFileAdapterGB18030AndTimestamps(t *testing.T) {
	dir := t.TempDir()
	writeGB18030(t, filepath.Join(dir, "auth.csv"), fileAdapterSample)

	batch, err := ReadFileAdapter(dir, Options{}, "2026-11-19")
	if err != nil {
		t.Fatalf("ReadFileAdapter: %v", err)
	}
	// 表头 1 行 + 标题 1 行 + 5 数据行；2 行时间戳坏（BAD-TIMESTAMP、空）计降级。
	if batch.TotalRows != 5 {
		t.Errorf("数据行 %d，期望 5", batch.TotalRows)
	}
	if len(batch.Events) != 3 {
		t.Fatalf("有效事件 %d，期望 3", len(batch.Events))
	}
	if len(batch.Degraded) != 2 {
		t.Errorf("降级行 %d，期望 2", len(batch.Degraded))
	}
	if batch.State != BatchStateOK {
		t.Errorf("批次状态 %q，期望 ok", batch.State)
	}

	// 编码探测：原始字节非 UTF-8，探测结果应为 gb18030。
	raw, _ := os.ReadFile(filepath.Join(dir, "auth.csv"))
	if utf8.Valid(raw) {
		t.Error("测试夹具应是 GB18030（非合法 UTF-8）")
	}
	if batch.Files[0].Encoding != EncodingGB18030 {
		t.Errorf("探测编码 = %q，期望 gb18030", batch.Files[0].Encoding)
	}

	// 三种时间戳形态都能解析，且指向同一时刻（前两条 + 第三条）。
	wantEpoch := int64(1795047123000)
	for i, ev := range batch.Events {
		ts, err := ParseTimestamp(ev.Timestamp)
		if err != nil {
			t.Errorf("事件 %d 时间戳 %q 解析失败：%v", i, ev.Timestamp, err)
			continue
		}
		if ts.UnixMilli() != wantEpoch {
			t.Errorf("事件 %d 时间戳 %q → %d ms，期望 %d", i, ev.Timestamp, ts.UnixMilli(), wantEpoch)
		}
	}
	// 列名变体 user → account_id。
	if batch.Events[0].AccountID != "zhangsan" {
		t.Errorf("列名变体映射失败：account_id=%q", batch.Events[0].AccountID)
	}
	// 行号锚点：首条数据在物理第 3 行。
	if batch.Events[0].SourceLineNo != 3 {
		t.Errorf("首条行号 = %d，期望 3", batch.Events[0].SourceLineNo)
	}
}

func TestFileAdapterDegradedNotDropped(t *testing.T) {
	dir := t.TempDir()
	writeGB18030(t, filepath.Join(dir, "auth.csv"), fileAdapterSample)
	batch, err := ReadFileAdapter(dir, Options{}, "2026-11-19")
	if err != nil {
		t.Fatal(err)
	}
	// 降级行原文必须仍在清单里（不静默丢弃）。
	joined := ""
	for _, is := range batch.Degraded {
		joined += is.Raw + "|"
	}
	if !strings.Contains(joined, "BAD-TIMESTAMP") {
		t.Errorf("降级行原文应留档，实际：%s", joined)
	}
}
