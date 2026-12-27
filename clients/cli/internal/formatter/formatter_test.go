package formatter

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestParseFormat(t *testing.T) {
	if f, err := ParseFormat("JSON"); err != nil || f != JSON {
		t.Fatalf("got %q, %v", f, err)
	}
	if _, err := ParseFormat("yaml"); err == nil {
		t.Fatal("yaml must be rejected")
	}
}

func TestWriteTableAligns(t *testing.T) {
	var buf bytes.Buffer
	_ = WriteTable(&buf, []string{"NAME", "STATE"}, [][]string{{"a", "running"}, {"long-name", "exited"}})
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("lines = %q", lines)
	}
	// Вторая колонка начинается в одной и той же позиции во всех строках.
	col := strings.Index(lines[0], "STATE")
	if strings.Index(lines[1], "running") != col || strings.Index(lines[2], "exited") != col {
		t.Fatalf("columns not aligned:\n%s", buf.String())
	}
}

func TestUntil(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if got := Until(now.Add(90*time.Second), now); got != "1m30s" {
		t.Errorf("got %q", got)
	}
	if got := Until(now.Add(-time.Second), now); got != "expired" {
		t.Errorf("got %q", got)
	}
}

func TestBytes(t *testing.T) {
	cases := map[uint64]string{0: "0 B", 1023: "1023 B", 1536: "1.5 KiB", 5 << 20: "5.0 MiB", 3 << 30: "3.0 GiB"}
	for in, want := range cases {
		if got := Bytes(in); got != want {
			t.Errorf("Bytes(%d) = %q, want %q", in, got, want)
		}
	}
}
