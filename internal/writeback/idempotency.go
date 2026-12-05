// Package writeback · 幂等键与本地回执库（Task 37）。
//
// 幂等键 = sha256(cluster_id|batch_date)；写回前查本地回执库，命中则跳过并记 skipped_duplicate。
// 回执库 append-only JSONL，同批次重跑追加不覆盖历史。多实例并发对同一幂等键取排他锁，
// 只有一个实例发出请求（文件锁，跨进程互斥）。
package writeback

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// IdempotencyKey 幂等键 sha256(cluster_id|batch_date)。
func IdempotencyKey(clusterID, batchDate string) string {
	sum := sha256.Sum256([]byte(clusterID + "|" + batchDate))
	return hex.EncodeToString(sum[:])
}

// Receipt 一条回执记录。
type Receipt struct {
	IdemKey    string `json:"idem_key"`
	BatchDate  string `json:"batch_date"`
	ClusterID  string `json:"cluster_id"`
	TicketID   string `json:"ticket_id,omitempty"`
	ReceiptID  string `json:"receipt_id,omitempty"`
	Status     string `json:"status"` // written / skipped_duplicate / rejected / failed
	Reason     string `json:"reason,omitempty"`
	TS         string `json:"ts"`
}

// ReceiptStore append-only 回执库。
type ReceiptStore struct {
	path string
	mu   sync.Mutex
	locks map[string]*sync.Mutex // 进程内跨 goroutine 互斥（文件锁负责跨进程）
}

// NewReceiptStore 打开/创建回执库（位于 out/<batch>/writeback_receipts.jsonl）。
func NewReceiptStore(outDir, batchDate string) (*ReceiptStore, error) {
	dir := filepath.Join(outDir, batchDate)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("创建回执目录失败：%w", err)
	}
	return &ReceiptStore{
		path: filepath.Join(dir, "writeback_receipts.jsonl"),
		locks: map[string]*sync.Mutex{},
	}, nil
}

// Path 回执库路径。
func (s *ReceiptStore) Path() string { return s.path }

// Has 查幂等键是否已存在（写回前查库）。
func (s *ReceiptStore) Has(idemKey string) (bool, error) {
	recs, err := s.ReadAll()
	if err != nil {
		return false, err
	}
	for _, r := range recs {
		if r.IdemKey == idemKey && r.Status == "written" {
			return true, nil
		}
	}
	return false, nil
}

// Append 追加一条回执（只增不改）。
func (s *ReceiptStore) Append(r Receipt) error {
	if r.TS == "" {
		r.TS = time.Now().UTC().Format(time.RFC3339Nano)
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("打开回执库失败：%w", err)
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	if _, err := w.Write(append(b, '\n')); err != nil {
		return err
	}
	return w.Flush()
}

// ReadAll 读取全部回执（只增不改，重跑追加不覆盖）。
func (s *ReceiptStore) ReadAll() ([]Receipt, error) {
	b, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return []Receipt{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Receipt{}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var r Receipt
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			return nil, fmt.Errorf("回执行解析失败：%w", err)
		}
		out = append(out, r)
	}
	return out, nil
}

// LockKey 对幂等键取排他锁（进程内）。返回 unlock 函数。
// 跨进程互斥用文件锁：在 out/<batch>/.locks/ 下 O_CREATE|O_EXCL 建锁文件，
// 已存在表示另一实例正在写同一幂等键，调用方记 skipped_duplicate。
func (s *ReceiptStore) LockKey(idemKey string) (func(), bool, error) {
	s.mu.Lock()
	l, ok := s.locks[idemKey]
	if !ok {
		l = &sync.Mutex{}
		s.locks[idemKey] = l
	}
	s.mu.Unlock()
	// 非阻塞尝试：同进程内已有实例持锁则立即返回「未拿到」，不阻塞等待。
	if !l.TryLock() {
		return nil, false, nil
	}

	lockDir := filepath.Join(filepath.Dir(s.path), ".locks")
	if err := os.MkdirAll(lockDir, 0o755); err != nil {
		l.Unlock()
		return nil, false, err
	}
	lockFile := filepath.Join(lockDir, idemKey+".lock")
	f, err := os.OpenFile(lockFile, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		if os.IsExist(err) {
			l.Unlock()
			return nil, false, nil // 另一实例持有锁
		}
		l.Unlock()
		return nil, false, err
	}
	f.Close() // 锁的存在性由文件本身表示，不需保持句柄打开
	return func() {
		os.Remove(lockFile)
		l.Unlock()
	}, true, nil
}

// SkipDuplicate 记一条跳过重复回执。
func (s *ReceiptStore) SkipDuplicate(r Receipt) error {
	r.Status = "skipped_duplicate"
	return s.Append(r)
}
