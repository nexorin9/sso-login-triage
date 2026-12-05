// Package gateway · 模型调用审计元数据（Task 15）。
//
// 每次调用落 out/<batch>/model_calls.jsonl，字段含 cluster_id、model、prompt_sha256、
// usage{input,output}、latency_ms、finish_reason、error_class、answer_source、degraded。
// 只增不改：同批次号重跑追加不覆盖历史。审计只存 prompt 哈希，不含原文与患者可识别内容。
package gateway

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// CallAudit 一次模型调用的审计记录。
type CallAudit struct {
	ClusterID    string `json:"cluster_id"`
	Model        string `json:"model"`
	PromptSHA256 string `json:"prompt_sha256"`
	Usage        Usage  `json:"usage"`
	LatencyMS    int64  `json:"latency_ms"`
	FinishReason string `json:"finish_reason"`
	ErrorClass   string `json:"error_class"`
	AnswerSource string `json:"answer_source"`
	Degraded     bool   `json:"degraded"`
	TS           string `json:"ts"`
}

// PromptHash 请求体哈希（不落原文）。
func PromptHash(reqBody []byte) string {
	sum := sha256.Sum256(reqBody)
	return hex.EncodeToString(sum[:])
}

// AuditWriter 追加写审计记录。
type AuditWriter struct {
	path string
}

// NewAuditWriter 在 out/<batch>/ 下建 model_calls.jsonl 写入器。
func NewAuditWriter(outDir, batchDate string) (*AuditWriter, error) {
	dir := filepath.Join(outDir, batchDate)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("创建审计目录失败：%w", err)
	}
	return &AuditWriter{path: filepath.Join(dir, "model_calls.jsonl")}, nil
}

// Append 追加一条 JSONL（只增不改）。
func (a *AuditWriter) Append(rec CallAudit) error {
	if rec.TS == "" {
		rec.TS = time.Now().UTC().Format(time.RFC3339Nano)
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(a.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("打开审计文件失败：%w", err)
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	if _, err := w.Write(append(b, '\n')); err != nil {
		return err
	}
	return w.Flush()
}

// Path 审计文件路径。
func (a *AuditWriter) Path() string { return a.path }

// ReadAll 读取全部审计记录（供测试与 doctor）。
func ReadAll(path string) ([]CallAudit, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := []CallAudit{}
	for _, line := range splitLines(string(b)) {
		if line == "" {
			continue
		}
		var r CallAudit
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			return nil, fmt.Errorf("审计行解析失败：%w", err)
		}
		out = append(out, r)
	}
	return out, nil
}

func splitLines(s string) []string {
	out := []string{}
	cur := ""
	for _, r := range s {
		if r == '\n' {
			out = append(out, cur)
			cur = ""
		} else {
			cur += string(r)
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

// NewDegradedAudit 模型不可达时的降级审计记录（answer_source=retrieval_only）。
func NewDegradedAudit(clusterID, model, promptHash, errClass string, latency time.Duration) CallAudit {
	return CallAudit{
		ClusterID: clusterID, Model: model, PromptSHA256: promptHash,
		LatencyMS: latency.Milliseconds(), ErrorClass: errClass,
		AnswerSource: "retrieval_only", Degraded: true,
	}
}
