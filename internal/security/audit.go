package security

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const DefaultAuditMaxBytes int64 = 2 * 1024 * 1024 // 单文件上限 2 MB，最多保留 1 份 .1 备份（总计 <= 4 MB）

type AuditEvent struct {
	Timestamp  string `json:"ts"`
	Tool       string `json:"tool"`
	Decision   string `json:"decision"` // "allowed" | "blocked"
	Reason     string `json:"reason,omitempty"`
	TaskID     string `json:"task_id,omitempty"`
	WorkingDir string `json:"working_dir,omitempty"`
	Command    string `json:"command,omitempty"`
	Status     string `json:"status,omitempty"`
	ExitCode   *int   `json:"exit_code,omitempty"`
	DurationMs int64  `json:"duration_ms,omitempty"`
}

// AuditLogger 将工具调用记录写入固定大小上限的滚动 JSONL 文件。
type AuditLogger struct {
	mu       sync.Mutex
	path     string
	maxBytes int64
	disabled bool
}

// NewAuditLoggerFromEnv 根据 MY_MCP_AUDIT_LOG 创建审计日志记录器。
// 设为 "off" / "false" / "0" 可关闭；留空默认写入 ~/.local/state/my-mcp/audit.jsonl。
func NewAuditLoggerFromEnv() *AuditLogger {
	raw := strings.TrimSpace(os.Getenv("MY_MCP_AUDIT_LOG"))
	switch strings.ToLower(raw) {
	case "off", "false", "0", "none":
		return &AuditLogger{disabled: true}
	}

	path := raw
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			path = filepath.Join(os.TempDir(), "my-mcp-audit.jsonl")
		} else {
			path = filepath.Join(home, ".local", "state", "my-mcp", "audit.jsonl")
		}
	} else if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			path = filepath.Join(home, path[2:])
		}
	}

	return NewAuditLogger(path, DefaultAuditMaxBytes)
}

func NewAuditLogger(path string, maxBytes int64) *AuditLogger {
	if maxBytes <= 0 {
		maxBytes = DefaultAuditMaxBytes
	}
	return &AuditLogger{
		path:     path,
		maxBytes: maxBytes,
	}
}

func (l *AuditLogger) Path() string {
	if l == nil || l.disabled {
		return ""
	}
	return l.path
}

func (l *AuditLogger) Log(ev AuditEvent) {
	if l == nil || l.disabled || l.path == "" {
		return
	}
	if ev.Timestamp == "" {
		ev.Timestamp = time.Now().Format(time.RFC3339)
	}
	if len(ev.Command) > 512 {
		ev.Command = ev.Command[:512] + "...[truncated]"
	}

	data, err := json.Marshal(ev)
	if err != nil {
		return
	}
	data = append(data, '\n')

	l.mu.Lock()
	defer l.mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(l.path), 0o700); err != nil {
		fmt.Fprintf(os.Stderr, "[my-mcp] audit mkdir failed: %v\n", err)
		return
	}

	if info, err := os.Stat(l.path); err == nil && info.Size()+int64(len(data)) > l.maxBytes {
		backup := l.path + ".1"
		_ = os.Remove(backup)
		_ = os.Rename(l.path, backup)
	}

	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[my-mcp] audit open failed: %v\n", err)
		return
	}
	_, _ = f.Write(data)
	_ = f.Close()
}
