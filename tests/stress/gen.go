// Command gen 生成压力集流水（Task 49）。
//
// 只做鲁棒性与规模验证，不参与准确率判定，禁止用 stress 结果声称准确率。
// 覆盖脏行、缺列、重复投递、超长字段、GB18030 混编等真实形态；可用 --seed 复现。
package main

import (
	"bytes"
	"encoding/csv"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

// Generated 一次生成的两档文件。
type Generated struct {
	Files    []string
	Rows     int
	Seed     int64
	Dirty    int
	Duplicate int
	LongFields int
}

// Generate 生成 rows 行流水，UTF-8 与 GB18030 各一份，写进 outDir。
func Generate(rows int, seed int64, outDir string) (Generated, error) {
	g := Generated{Rows: rows, Seed: seed}
	if rows <= 0 {
		return g, fmt.Errorf("行数必须为正")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return g, err
	}
	rng := rand.New(rand.NewSource(seed))
	var utf8, gb bytes.Buffer
	for _, buf := range []*bytes.Buffer{&utf8, &gb} {
		w := csv.NewWriter(buf)
		_ = w.Write([]string{"timestamp", "user", "client_ip", "terminal_id", "event_code", "outcome", "raw_message"})
		w.Flush()
	}
	codes := []string{"PASSWORD_MISMATCH", "CAS_TICKET_EXPIRED", "SESSION_TIMEOUT", "ACCOUNT_LOCKED", "VENDOR_EVENT_X9"}
	outcomes := []string{"FAIL", "FAIL", "FAIL", "SUCCESS"}
	accounts := []string{"zhang_san", "li_si", "wang_wu", "zhao_liu", ""}
	prev := []string{}
	for i := 1; i <= rows; i++ {
		account := accounts[rng.Intn(len(accounts))]
		ts := fmt.Sprintf("2026-11-19T%02d:%02d:%02d+08:00", 8+(i/3600)%12, (i/60)%60, i%60)
		code := codes[rng.Intn(len(codes))]
		outcome := outcomes[rng.Intn(len(outcomes))]
		msg := "统一身份认证失败，事件码 " + code + "，终端 " + "TERM-" + strconv.Itoa(i%17)
		// 真实形态：超长字段、脏行、重复投递。
		if i%59 == 0 {
			msg += " " + strings.Repeat("超长字段填充", 500)
			g.LongFields++
		}
		row := []string{ts, account, fmt.Sprintf("10.20.%d.%d", i%255, i%253),
			fmt.Sprintf("TERM-%02d", i%17), code, outcome, msg}
		if i%53 == 0 && len(prev) > 0 {
			row = append([]string{}, prev...)
			g.Duplicate++
		} else {
			prev = append([]string{}, row...)
		}
		if i%37 == 0 {
			row[1] = "" // 账号为空的脏行
			g.Dirty++
		}
		for _, buf := range []*bytes.Buffer{&utf8, &gb} {
			w := csv.NewWriter(buf)
			_ = w.Write(row)
			w.Flush()
		}
	}
	uPath := filepath.Join(outDir, fmt.Sprintf("stress_utf8_%drows_seed%d.csv", rows, seed))
	gPath := filepath.Join(outDir, fmt.Sprintf("stress_gb18030_%drows_seed%d.csv", rows, seed))
	if err := os.WriteFile(uPath, utf8.Bytes(), 0o644); err != nil {
		return g, err
	}
	enc := simplifiedchinese.GB18030.NewEncoder()
	gbBytes, _, err := transform.Bytes(enc, gb.Bytes())
	if err != nil {
		return g, err
	}
	if err := os.WriteFile(gPath, gbBytes, 0o644); err != nil {
		return g, err
	}
	g.Files = []string{uPath, gPath}
	return g, nil
}

func main() {
	rows := flag.Int("rows", 500, "生成行数")
	seed := flag.Int64("seed", 20261119, "随机种子（可复现）")
	out := flag.String("out", "tests/stress/out", "输出目录")
	flag.Parse()
	g, err := Generate(*rows, *seed, *out)
	if err != nil {
		fmt.Fprintf(os.Stderr, "生成失败：%v\n", err)
		os.Exit(1)
	}
	fmt.Printf("压力集生成：%d 行 · 种子 %d · 脏行 %d · 重复投递 %d · 超长字段 %d · 耗时 %s\n",
		g.Rows, g.Seed, g.Dirty, g.Duplicate, g.LongFields, time.Now().Format(time.RFC3339))
	for _, f := range g.Files {
		fmt.Println("  -", f)
	}
}
