package security

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAuditLoggerRotation(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "audit.jsonl")
	logger := NewAuditLogger(logPath, 200)

	for i := 0; i < 6; i++ {
		logger.Log(AuditEvent{
			Tool:       "run_command",
			Decision:   "allowed",
			WorkingDir: "/tmp",
			Command:    "echo hello world testing rotation",
			Status:     "completed",
		})
	}

	if _, err := os.Stat(logPath); err != nil {
		t.Fatalf("expected active audit log to exist: %v", err)
	}
	if _, err := os.Stat(logPath + ".1"); err != nil {
		t.Fatalf("expected rotated backup audit.jsonl.1 to exist: %v", err)
	}

	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("failed reading active audit log: %v", err)
	}
	if !strings.Contains(string(raw), `"tool":"run_command"`) {
		t.Fatalf("unexpected audit log content: %s", string(raw))
	}
}
