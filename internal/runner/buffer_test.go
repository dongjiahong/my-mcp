package runner

import (
	"os"
	"strings"
	"testing"
)

func TestHeadTailBufferSmallOutput(t *testing.T) {
	buf := NewHeadTailBuffer(64, 64, t.TempDir(), "small.log")
	defer buf.Close()

	_, _ = buf.Write([]byte("hello world\nline 2"))
	text, total, truncated, logPath := buf.Snapshot()

	if text != "hello world\nline 2" {
		t.Fatalf("unexpected text: %q", text)
	}
	if total != 18 || truncated || logPath != "" {
		t.Fatalf("unexpected metadata: total=%d truncated=%v logPath=%q", total, truncated, logPath)
	}
}

func TestHeadTailBufferRetainsTailAndSpills(t *testing.T) {
	dir := t.TempDir()
	buf := NewHeadTailBuffer(32, 32, dir, "large.log")

	headPart := "HEAD_START_0123456789_ABCDEFGHIJ" // 32 bytes
	midPart := strings.Repeat("MIDDLE_NOISE_", 20)
	tailPart := "FINAL_FATAL_ERROR_LINE_99999999!" // 32 bytes

	_, _ = buf.Write([]byte(headPart))
	_, _ = buf.Write([]byte(midPart))
	_, _ = buf.Write([]byte(tailPart))
	buf.Close()

	text, total, truncated, logPath := buf.Snapshot()
	if !truncated {
		t.Fatal("expected output to be truncated")
	}
	if total != int64(len(headPart)+len(midPart)+len(tailPart)) {
		t.Fatalf("unexpected total bytes: %d", total)
	}
	if !strings.HasPrefix(text, headPart) {
		t.Fatalf("expected head to be preserved, got: %q", text)
	}
	if !strings.HasSuffix(text, tailPart) {
		t.Fatalf("expected tail to be preserved, got: %q", text)
	}
	if logPath == "" {
		t.Fatal("expected spill log file to be created")
	}

	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("failed reading spill log: %v", err)
	}
	wantFull := headPart + midPart + tailPart
	if string(raw) != wantFull {
		t.Fatalf("spill log content mismatch: got len=%d want len=%d", len(raw), len(wantFull))
	}
}
