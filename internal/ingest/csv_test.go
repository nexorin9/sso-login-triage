package ingest

import (
	"os"
	"strings"
	"testing"
	"time"
)

// samplePath 真实形态样例（GB18030 编码、列名变体 user、多表头、空行、缺列行、脏行、三种时间戳混排）。
const samplePath = "../../tests/samples/sso_auth_fail_2026-11.csv"

// TestSampleVerticalSlice 竖切断言：样例读出的条数、各类拦下计数、首行行号锚点。
func TestSampleVerticalSlice(t *testing.T) {
	day, err := time.ParseInLocation("2006-01-02", "2026-11-19", BatchLocation)
	if err != nil {
		t.Fatalf("批次日期解析失败：%v", err)
	}
	res, err := readAuditFile(samplePath, Options{}, day)
	if err != nil {
		t.Fatalf("读取样例失败：%v", err)
	}

	if res.Summary.Encoding != EncodingGB18030 {
		t.Errorf("编码探测 = %q，期望 %q", res.Summary.Encoding, EncodingGB18030)
	}
	if res.Summary.TitleRows != 1 {
		t.Errorf("标题行数 = %d，期望 1", res.Summary.TitleRows)
	}
	if res.Summary.HeaderLine != 2 {
		t.Errorf("表头行号 = %d，期望 2", res.Summary.HeaderLine)
	}
	if res.Summary.DataRows != 11 {
		t.Errorf("数据行数 = %d，期望 11", res.Summary.DataRows)
	}
	if len(res.Dirty) != 3 {
		t.Errorf("脏行数 = %d，期望 3：%+v", len(res.Dirty), res.Dirty)
	}
	if len(res.Degraded) != 1 {
		t.Errorf("降级行数 = %d，期望 1：%+v", len(res.Degraded), res.Degraded)
	}
	// 入批事件 7 条：其中 6 条事件码命中映射表，1 条（VENDOR_EVENT_X9）未映射，
	// 未映射的仍在批次里，由归类环节分流到 unmapped 桶，不在取数环节丢弃（R10）。
	if len(res.Events) != 7 {
		t.Fatalf("入批事件数 = %d，期望 7", len(res.Events))
	}
	unmapped := 0
	for _, ev := range res.Events {
		if ev.EventCode == "VENDOR_EVENT_X9" {
			unmapped++
		}
	}
	if unmapped != 1 {
		t.Errorf("未映射事件码 VENDOR_EVENT_X9 应仍在批次里（不在取数环节丢弃），实际出现 %d 次", unmapped)
	}

	// 首行判定的 source_line_no 必须等于该记录在源文件中的物理行号。
	if res.Events[0].SourceLineNo != 3 {
		t.Errorf("首行 source_line_no = %d，期望 3", res.Events[0].SourceLineNo)
	}
	physical := physicalLineOf(t, samplePath, "2026-11-19T08:12:03+08:00,zhangsan")
	if physical != res.Events[0].SourceLineNo {
		t.Errorf("源文件物理行号 = %d，判定行号 = %d，两者必须一致", physical, res.Events[0].SourceLineNo)
	}

	// 三种时间戳形态必须指向同一时刻。
	base, err := ParseTimestamp(res.Events[0].Timestamp)
	if err != nil {
		t.Fatalf("ISO8601 时间戳解析失败：%v", err)
	}
	for _, ev := range res.Events[1:3] {
		got, err := ParseTimestamp(ev.Timestamp)
		if err != nil {
			t.Fatalf("时间戳 %q 解析失败：%v", ev.Timestamp, err)
		}
		if !got.Equal(base) {
			t.Errorf("时间戳形态 %q 解析得 %s，与 ISO8601 的 %s 不一致", ev.Timestamp, got, base)
		}
	}

	// 账号列变体：源表头用的是 user，必须映射到 account_id。
	if res.Events[0].AccountID != "zhangsan" {
		t.Errorf("account_id = %q，期望 zhangsan", res.Events[0].AccountID)
	}
}

// TestSampleDegradedAndDirty 断言脏行与降级行的理由指名具体原因。
func TestSampleDegradedAndDirty(t *testing.T) {
	day, _ := time.ParseInLocation("2006-01-02", "2026-11-19", BatchLocation)
	res, err := readAuditFile(samplePath, Options{}, day)
	if err != nil {
		t.Fatalf("读取样例失败：%v", err)
	}
	reasons := map[string]bool{}
	lines := map[int]bool{}
	for _, d := range res.Dirty {
		reasons[d.Reason] = true
		lines[d.Line] = true
	}
	for _, want := range []int{7, 10, 12} {
		if !lines[want] {
			t.Errorf("第 %d 行应被判为脏行，实际脏行行号：%v", want, keys(lines))
		}
	}
	joined := strings.Join(keys(reasons), " | ")
	if !strings.Contains(joined, "账号列为空") {
		t.Errorf("脏行理由应含「账号列为空」，实际：%s", joined)
	}
	if !strings.Contains(joined, "字段数不符") {
		t.Errorf("脏行理由应含「字段数不符」，实际：%s", joined)
	}
	if !strings.Contains(joined, "控制字符") {
		t.Errorf("脏行理由应含「控制字符」，实际：%s", joined)
	}
	if len(res.Degraded) != 1 || res.Degraded[0].Line != 13 {
		t.Errorf("降级行应只有第 13 行，实际：%+v", res.Degraded)
	}
}

// physicalLineOf 在源文件里找包含指定文本的物理行号（1 起）。
func physicalLineOf(t *testing.T, path, needle string) int {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取源文件失败：%v", err)
	}
	text, _, err := DetectAndDecode(raw, "")
	if err != nil {
		t.Fatalf("源文件解码失败：%v", err)
	}
	for i, line := range strings.Split(text, "\n") {
		if strings.Contains(line, needle) {
			return i + 1
		}
	}
	t.Fatalf("源文件里找不到 %q", needle)
	return 0
}

// keys 取 map 的键列表。
func keys[K comparable, V any](m map[K]V) []K {
	out := make([]K, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
