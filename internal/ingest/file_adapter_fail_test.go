package ingest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileAdapterFailures(t *testing.T) {
	t.Run("MissingColumn", func(t *testing.T) {
		dir := t.TempDir()
		// 有表头但缺必填列 account_id（只有 ip/code/time）。
		writeGB18030(t, filepath.Join(dir, "bad.csv"),
			"timestamp,client_ip,event_code\n2026-11-19T08:00:00+08:00,10.0.0.1,PASSWORD_MISMATCH\n")
		err := FirstMissingColumnError(dir, Options{})
		if err == nil {
			t.Fatal("缺 account_id 应报错")
		}
		var mce *MissingColumnError
		if !strings.Contains(err.Error(), "缺失列") || !strings.Contains(err.Error(), "account_id") {
			t.Errorf("错误文案应点名缺失列，实际：%v", err)
		}
		if !strings.Contains(err.Error(), "--encoding") {
			t.Errorf("缺列错态应建议 --encoding，实际：%v", err)
		}
		_ = mce
	})

	t.Run("EncodingUnknown", func(t *testing.T) {
		// 一段既非 UTF-8 也非合法 GB18030 的字节（0x81 0x30 单独出现不合法）。
		raw := []byte{0x81, 0x30, 0x81, 0x31, 0xff, 0xfe}
		_, _, err := DetectAndDecode(raw, "")
		if err == nil {
			t.Fatal("不可判编码应报错")
		}
		if !IsEncodingUnknown(err) {
			t.Errorf("应是可判别的编码不可判错误，实际：%v", err)
		}
		if !strings.Contains(err.Error(), "--encoding") {
			t.Errorf("编码失败应提示 --encoding，实际：%v", err)
		}
	})

	t.Run("EmptyBatch", func(t *testing.T) {
		dir := t.TempDir()
		writeGB18030(t, filepath.Join(dir, "empty.csv"),
			"timestamp,user,client_ip,terminal_id,event_code,outcome,raw_message\n")
		batch, err := ReadFileAdapter(dir, Options{}, "2026-11-19")
		if err != nil {
			t.Fatalf("空批次不应报错：%v", err)
		}
		if batch.State != BatchStateEmpty {
			t.Errorf("批次状态 = %q，期望 empty", batch.State)
		}
		if !strings.Contains(batch.Empty.Message, "无登录失败流水") {
			t.Errorf("空态文案不对：%s", batch.Empty.Message)
		}
		if !strings.Contains(batch.Empty.Hint, "--date") {
			t.Errorf("空态应给下一步动作：%s", batch.Empty.Hint)
		}
	})

	t.Run("DirtyAndTruncate", func(t *testing.T) {
		dir := t.TempDir()
		longMsg := strings.Repeat("超", 3000)
		content := "timestamp,user,client_ip,terminal_id,event_code,outcome,raw_message\n" +
			"2026-11-19T08:00:00+08:00,u1,10.0.0.1,PC-01,PASSWORD_MISMATCH,FAIL," + longMsg + "\n" +
			"2026-11-19T08:01:00+08:00,u2,10.0.0.2,PASSWORD_MISMATCH,FAIL,字段数不足\n"
		writeGB18030(t, filepath.Join(dir, "dirty.csv"), content)
		batch, err := ReadFileAdapter(dir, Options{}, "2026-11-19")
		if err != nil {
			t.Fatal(err)
		}
		if batch.Files[0].Truncated < 1 {
			t.Errorf("超长字段应被截断并计数，实际 Truncated=%d", batch.Files[0].Truncated)
		}
		if len(batch.Dirty) < 1 {
			t.Errorf("字段数不符的脏行应计数，实际 Dirty=%d", len(batch.Dirty))
		}
		found := false
		for _, is := range batch.Dirty {
			if strings.Contains(is.Reason, "字段数不符") {
				found = true
			}
		}
		if !found {
			t.Error("脏行原因应点名「字段数不符」")
		}
	})
}

func TestFileAdapterForcedEncoding(t *testing.T) {
	dir := t.TempDir()
	writeGB18030(t, filepath.Join(dir, "a.csv"), fileAdapterSample)
	// 显式指定编码时不猜，直接按 gb18030 解。
	batch, err := ReadFileAdapter(dir, Options{Encoding: EncodingGB18030}, "2026-11-19")
	if err != nil {
		t.Fatalf("显式指定编码：%v", err)
	}
	if len(batch.Events) != 3 {
		t.Errorf("事件数 %d，期望 3", len(batch.Events))
	}
	// 显式指定为 UTF-8 时应失败（文件不是 UTF-8），不回落。
	if _, err := ReadFileAdapter(dir, Options{Encoding: EncodingUTF8}, "2026-11-19"); err == nil {
		t.Error("显式 utf-8 解 GB18030 文件应失败，不回落")
	}
	// 保持 os 包被使用（兼容不同 Go 版本对 import 的检查）。
	_ = os.ErrNotExist
}
