package runner

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"my-mcp/internal/mcp"
)

func TestPTYExecutionAndSendInput(t *testing.T) {
	mgr := NewManager()
	defer mgr.ShutdownAll()

	snap, err := mgr.StartTask(context.Background(), StartOptions{
		Command:           `printf "PROMPT>"; read -r ans; echo "GOT:$ans"`,
		WorkingDir:        t.TempDir(),
		WaitSeconds:       0,
		MaxRuntimeSeconds: 30,
		UsePTY:            true,
	})
	if err != nil {
		t.Fatalf("failed to start PTY task: %v", err)
	}
	if !snap.UsePTY {
		t.Fatal("expected UsePTY to be true")
	}

	// 等待子进程进入 read 等待输入
	time.Sleep(150 * time.Millisecond)

	if err := mgr.SendInput(snap.ID, "hello_pty\n", false); err != nil {
		t.Fatalf("failed to send input to PTY: %v", err)
	}

	finalSnap, err := mgr.GetTaskOutput(context.Background(), snap.ID, 5)
	if err != nil {
		t.Fatalf("failed to get PTY task output: %v", err)
	}
	if finalSnap.Status != StatusCompleted {
		t.Fatalf("expected PTY task completed, got status=%s stdout=%q stderr=%q", finalSnap.Status, finalSnap.Stdout, finalSnap.Stderr)
	}
	if !strings.Contains(finalSnap.Stdout, "GOT:hello_pty") {
		t.Fatalf("expected PTY stdout to contain GOT:hello_pty, got: %q", finalSnap.Stdout)
	}
}

func TestAutoBackgroundAndProgressCallback(t *testing.T) {
	mgr := NewManager()
	defer mgr.ShutdownAll()

	var progressCount atomic.Int32
	ctx := mcp.WithProgress(context.Background(), func(progress float64, total *float64, message string) {
		progressCount.Add(1)
	})

	snap, err := mgr.StartTask(ctx, StartOptions{
		Command:           "echo started; sleep 10; echo finished",
		WorkingDir:        t.TempDir(),
		WaitSeconds:       3,
		MaxRuntimeSeconds: 30,
	})
	if err != nil {
		t.Fatalf("StartTask failed: %v", err)
	}
	if snap.Status != StatusRunning {
		t.Fatalf("expected running status after short wait, got: %s", snap.Status)
	}
	if progressCount.Load() < 2 {
		t.Fatalf("expected at least 2 progress callbacks during 3s wait, got: %d", progressCount.Load())
	}

	stopped, err := mgr.StopTask(snap.ID)
	if err != nil {
		t.Fatalf("StopTask failed: %v", err)
	}
	if stopped.Status != StatusStopped {
		t.Fatalf("expected stopped status, got: %s", stopped.Status)
	}
}
