package ingest

import (
	"encoding/csv"
	"errors"
	"os"
	"strings"
)

func readUTF8File(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func parseCSVRows(text string) [][]string {
	r := csv.NewReader(strings.NewReader(text))
	r.FieldsPerRecord = -1
	rows, _ := r.ReadAll()
	if len(rows) > 0 {
		rows = rows[1:] // 跳过表头
	}
	out := [][]string{}
	for _, row := range rows {
		if len(row) == 0 {
			continue
		}
		out = append(out, row)
	}
	return out
}

func errorsNew(msg string) error { return errors.New(msg) }

func writeTextFile(path, text string) error { return os.WriteFile(path, []byte(text), 0o644) }
