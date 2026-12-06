package runner

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"my-mcp/internal/env"
)

const (
	DefaultWaitSeconds       = 15
	MaxWaitSeconds           = 120
	DefaultMaxRuntimeSeconds = 1800 // 30 分钟
	MaxRetainedFinishedTasks = 50
)

type TaskStatus string

const (
	StatusRunning   TaskStatus = "running"
	StatusCompleted TaskStatus = "completed"
	StatusFailed    TaskStatus = "failed"
	StatusTimedOut  TaskStatus = "timed_out"
	StatusStopped   TaskStatus = "stopped"
)

type StartOptions struct {
	Command           string
	WorkingDir        string
	WaitSeconds       int
	MaxRuntimeSeconds int // 0 表示不设上限（最高仍受进程生命周期约束）
}

type TaskSnapshot struct {
	ID              string
	Command         string
	WorkingDir      string
	Status          TaskStatus
	ExitCode        *int
	StartedAt       time.Time
	EndedAt         *time.Time
	DurationMs      int64
	Stdout          string
	Stderr          string
	StdoutBytes     int64
	StderrBytes     int64
	StdoutTruncated bool
	StderrTruncated bool
	StdoutLogPath   string
	StderrLogPath   string
	ErrorMessage    string
}

type TaskSummary struct {
	ID         string
	Command    string
	WorkingDir string
	Status     TaskStatus
	ExitCode   *int
	DurationMs int64
	StartedAt  time.Time
}

type taskEntry struct {
	id         string
	command    string
	workingDir string
	startedAt  time.Time
	cmd        *exec.Cmd
	pgid       int
	stdinPipe  io.WriteCloser
	stdoutBuf  *HeadTailBuffer
	stderrBuf  *HeadTailBuffer
	doneCh     chan struct{}
	stopOnce   sync.Once

	mu       sync.RWMutex
	status   TaskStatus
	exitCode *int
	endedAt  *time.Time
	errMsg   string
}

type Manager struct {
	mu       sync.RWMutex
	tasks    map[string]*taskEntry
	seq      atomic.Uint64
	spillDir string
}

func NewManager() *Manager {
	spillDir := filepath.Join(os.TempDir(), "my-mcp-logs")
	cleanupOldSpillLogs(spillDir, 24*time.Hour)
	return &Manager{
		tasks:    make(map[string]*taskEntry),
		spillDir: spillDir,
	}
}

func cleanupOldSpillLogs(dir string, maxAge time.Duration) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-maxAge)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}

// StartTask 启动命令；在 WaitSeconds 内结束则同步返回，否则自动转入后台托管。
func (m *Manager) StartTask(ctx context.Context, opts StartOptions) (*TaskSnapshot, error) {
	waitSecs := opts.WaitSeconds
	if waitSecs < 0 {
		waitSecs = DefaultWaitSeconds
	}
	if waitSecs > MaxWaitSeconds {
		waitSecs = MaxWaitSeconds
	}

	maxRuntime := opts.MaxRuntimeSeconds
	if maxRuntime < 0 {
		maxRuntime = DefaultMaxRuntimeSeconds
	}

	idNum := m.seq.Add(1)
	taskID := fmt.Sprintf("task_%d_%d", time.Now().Unix()%100000, idNum)

	cmd := exec.Command("/bin/zsh", "-c", opts.Command)
	cmd.Dir = opts.WorkingDir
	cmd.Env = env.GetEnv()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("创建 stdin 管道失败: %w", err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdinPipe.Close()
		return nil, fmt.Errorf("创建 stdout 管道失败: %w", err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		_ = stdinPipe.Close()
		return nil, fmt.Errorf("创建 stderr 管道失败: %w", err)
	}

	stdoutBuf := NewHeadTailBuffer(DefaultHeadLimit, DefaultTailLimit, m.spillDir, taskID+"_stdout.log")
	stderrBuf := NewHeadTailBuffer(DefaultHeadLimit, DefaultTailLimit, m.spillDir, taskID+"_stderr.log")

	if err := cmd.Start(); err != nil {
		_ = stdinPipe.Close()
		stdoutBuf.Close()
		stderrBuf.Close()
		return nil, fmt.Errorf("启动 /bin/zsh 失败: %w", err)
	}

	entry := &taskEntry{
		id:         taskID,
		command:    opts.Command,
		workingDir: opts.WorkingDir,
		startedAt:  time.Now(),
		cmd:        cmd,
		pgid:       cmd.Process.Pid,
		stdinPipe:  stdinPipe,
		stdoutBuf:  stdoutBuf,
		stderrBuf:  stderrBuf,
		doneCh:     make(chan struct{}),
		status:     StatusRunning,
	}

	m.mu.Lock()
	m.tasks[taskID] = entry
	m.evictOldFinishedLocked()
	m.mu.Unlock()

	var ioWg sync.WaitGroup
	ioWg.Add(2)
	go func() {
		defer ioWg.Done()
		_, _ = io.Copy(stdoutBuf, stdoutPipe)
	}()
	go func() {
		defer ioWg.Done()
		_, _ = io.Copy(stderrBuf, stderrPipe)
	}()

	// 监控子进程退出与最大运行时长
	go func() {
		var timeoutTimer *time.Timer
		var timeoutCh <-chan time.Time
		if maxRuntime > 0 {
			timeoutTimer = time.NewTimer(time.Duration(maxRuntime) * time.Second)
			timeoutCh = timeoutTimer.C
		}

		waitErrCh := make(chan error, 1)
		go func() {
			ioWg.Wait()
			waitErrCh <- cmd.Wait()
		}()

		var waitErr error
		timedOut := false
		select {
		case waitErr = <-waitErrCh:
		case <-timeoutCh:
			timedOut = true
			entry.killProcessGroup()
			waitErr = <-waitErrCh
		}

		if timeoutTimer != nil {
			timeoutTimer.Stop()
		}

		_ = stdinPipe.Close()
		stdoutBuf.Close()
		stderrBuf.Close()

		now := time.Now()
		entry.mu.Lock()
		entry.endedAt = &now
		if entry.status == StatusStopped {
			// 已被人工终止，保留 StatusStopped
		} else if timedOut {
			entry.status = StatusTimedOut
			entry.errMsg = fmt.Sprintf("超过最大运行时间 (%d 秒) 已自动终止", maxRuntime)
		} else if waitErr == nil {
			code := 0
			entry.exitCode = &code
			entry.status = StatusCompleted
		} else if exitErr, ok := waitErr.(*exec.ExitError); ok {
			code := exitErr.ExitCode()
			entry.exitCode = &code
			entry.status = StatusFailed
		} else {
			entry.status = StatusFailed
			entry.errMsg = waitErr.Error()
		}
		entry.mu.Unlock()
		close(entry.doneCh)
	}()

	// 短等待窗口：若客户端取消请求则终止任务；若超短等待窗口则转后台继续运行
	if waitSecs == 0 {
		return entry.snapshot(), nil
	}

	waitTimer := time.NewTimer(time.Duration(waitSecs) * time.Second)
	defer waitTimer.Stop()

	select {
	case <-entry.doneCh:
		return entry.snapshot(), nil
	case <-ctx.Done():
		entry.markStoppedAndKill()
		<-entry.doneCh
		return entry.snapshot(), nil
	case <-waitTimer.C:
		return entry.snapshot(), nil
	}
}

// GetTaskOutput 获取任务当前快照，可选等待最多 30 秒以等待任务结束。
func (m *Manager) GetTaskOutput(ctx context.Context, taskID string, waitSeconds int) (*TaskSnapshot, error) {
	entry, err := m.getTask(taskID)
	if err != nil {
		return nil, err
	}

	if waitSeconds > 30 {
		waitSeconds = 30
	}
	if waitSeconds > 0 {
		timer := time.NewTimer(time.Duration(waitSeconds) * time.Second)
		defer timer.Stop()
		select {
		case <-entry.doneCh:
		case <-ctx.Done():
		case <-timer.C:
		}
	}
	return entry.snapshot(), nil
}

// ListTasks 按启动时间倒序返回当前托管任务列表。
func (m *Manager) ListTasks() []TaskSummary {
	m.mu.RLock()
	defer m.mu.RUnlock()

	list := make([]TaskSummary, 0, len(m.tasks))
	for _, t := range m.tasks {
		t.mu.RLock()
		end := time.Now()
		if t.endedAt != nil {
			end = *t.endedAt
		}
		var codeCopy *int
		if t.exitCode != nil {
			c := *t.exitCode
			codeCopy = &c
		}
		list = append(list, TaskSummary{
			ID:         t.id,
			Command:    t.command,
			WorkingDir: t.workingDir,
			Status:     t.status,
			ExitCode:   codeCopy,
			DurationMs: end.Sub(t.startedAt).Milliseconds(),
			StartedAt:  t.startedAt,
		})
		t.mu.RUnlock()
	}

	sort.Slice(list, func(i, j int) bool {
		return list[i].StartedAt.After(list[j].StartedAt)
	})
	return list
}

// SendInput 向运行中的任务写入标准输入，可选关闭 stdin（EOF）。
func (m *Manager) SendInput(taskID string, input string, closeStdin bool) error {
	entry, err := m.getTask(taskID)
	if err != nil {
		return err
	}

	entry.mu.RLock()
	running := entry.status == StatusRunning
	entry.mu.RUnlock()
	if !running {
		return fmt.Errorf("任务 %s 已结束，无法写入输入", taskID)
	}

	if input != "" {
		if _, err := io.WriteString(entry.stdinPipe, input); err != nil {
			return fmt.Errorf("写入 stdin 失败: %w", err)
		}
	}
	if closeStdin {
		_ = entry.stdinPipe.Close()
	}
	return nil
}

// StopTask 优雅终止指定任务的整个进程组。
func (m *Manager) StopTask(taskID string) (*TaskSnapshot, error) {
	entry, err := m.getTask(taskID)
	if err != nil {
		return nil, err
	}

	entry.markStoppedAndKill()
	select {
	case <-entry.doneCh:
	case <-time.After(3 * time.Second):
	}
	return entry.snapshot(), nil
}

// ReadTaskLog 按行范围读取任务输出（优先读取溢盘日志文件，未溢盘时读取内存快照）。
func (m *Manager) ReadTaskLog(taskID, stream string, startLine, maxLines int) (string, error) {
	entry, err := m.getTask(taskID)
	if err != nil {
		return "", err
	}
	if startLine <= 0 {
		startLine = 1
	}
	if maxLines <= 0 {
		maxLines = 200
	}
	if maxLines > 500 {
		maxLines = 500
	}

	snap := entry.snapshot()
	var logPath, memText string
	switch strings.ToLower(strings.TrimSpace(stream)) {
	case "", "stdout":
		logPath = snap.StdoutLogPath
		memText = snap.Stdout
	case "stderr":
		logPath = snap.StderrLogPath
		memText = snap.Stderr
	default:
		return "", fmt.Errorf("stream 参数仅支持 stdout 或 stderr")
	}

	var reader io.Reader
	var closer io.Closer
	if logPath != "" {
		f, err := os.Open(logPath)
		if err != nil {
			return "", fmt.Errorf("打开日志文件失败: %w", err)
		}
		reader = f
		closer = f
	} else {
		reader = strings.NewReader(memText)
	}
	if closer != nil {
		defer closer.Close()
	}

	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)

	var out strings.Builder
	lineNo := 0
	collected := 0
	endLine := startLine + maxLines - 1
	hasMore := false

	for scanner.Scan() {
		lineNo++
		if lineNo < startLine {
			continue
		}
		if lineNo > endLine {
			hasMore = true
			break
		}
		fmt.Fprintf(&out, "%d: %s\n", lineNo, scanner.Text())
		collected++
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("读取日志失败: %w", err)
	}
	if collected == 0 {
		return fmt.Sprintf("(第 %d 行起无内容，总行数: %d)", startLine, lineNo), nil
	}
	if hasMore {
		fmt.Fprintf(&out, "\n... (还有后续行，可从 start_line=%d 继续读取)", endLine+1)
	}
	return strings.TrimRight(out.String(), "\n"), nil
}

// ShutdownAll 在 MCP 退出时清理所有仍在运行的子进程组，防止残留僵尸进程。
func (m *Manager) ShutdownAll() {
	m.mu.RLock()
	var running []*taskEntry
	for _, t := range m.tasks {
		t.mu.RLock()
		if t.status == StatusRunning {
			running = append(running, t)
		}
		t.mu.RUnlock()
	}
	m.mu.RUnlock()

	for _, t := range running {
		t.markStoppedAndKill()
	}
}

func (m *Manager) getTask(taskID string) (*taskEntry, error) {
	m.mu.RLock()
	entry, ok := m.tasks[taskID]
	m.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("未找到任务: %s", taskID)
	}
	return entry, nil
}

func (m *Manager) evictOldFinishedLocked() {
	var finished []*taskEntry
	for _, t := range m.tasks {
		t.mu.RLock()
		isDone := t.status != StatusRunning
		t.mu.RUnlock()
		if isDone {
			finished = append(finished, t)
		}
	}
	if len(finished) <= MaxRetainedFinishedTasks {
		return
	}
	sort.Slice(finished, func(i, j int) bool {
		return finished[i].startedAt.Before(finished[j].startedAt)
	})
	toRemove := len(finished) - MaxRetainedFinishedTasks
	for i := 0; i < toRemove; i++ {
		delete(m.tasks, finished[i].id)
	}
}

func (t *taskEntry) markStoppedAndKill() {
	t.mu.Lock()
	if t.status == StatusRunning {
		t.status = StatusStopped
	}
	t.mu.Unlock()
	t.killProcessGroup()
}

func (t *taskEntry) killProcessGroup() {
	t.stopOnce.Do(func() {
		if t.pgid <= 0 {
			return
		}
		_ = syscall.Kill(-t.pgid, syscall.SIGTERM)
		go func(pgid int) {
			select {
			case <-t.doneCh:
				return
			case <-time.After(1500 * time.Millisecond):
				_ = syscall.Kill(-pgid, syscall.SIGKILL)
			}
		}(t.pgid)
	})
}

func (t *taskEntry) snapshot() *TaskSnapshot {
	t.mu.RLock()
	status := t.status
	var codeCopy *int
	if t.exitCode != nil {
		c := *t.exitCode
		codeCopy = &c
	}
	var endedCopy *time.Time
	end := time.Now()
	if t.endedAt != nil {
		et := *t.endedAt
		endedCopy = &et
		end = et
	}
	errMsg := t.errMsg
	t.mu.RUnlock()

	stdout, outBytes, outTrunc, outLog := t.stdoutBuf.Snapshot()
	stderr, errBytes, errTrunc, errLog := t.stderrBuf.Snapshot()

	return &TaskSnapshot{
		ID:              t.id,
		Command:         t.command,
		WorkingDir:      t.workingDir,
		Status:          status,
		ExitCode:        codeCopy,
		StartedAt:       t.startedAt,
		EndedAt:         endedCopy,
		DurationMs:      end.Sub(t.startedAt).Milliseconds(),
		Stdout:          stdout,
		Stderr:          stderr,
		StdoutBytes:     outBytes,
		StderrBytes:     errBytes,
		StdoutTruncated: outTrunc,
		StderrTruncated: errTrunc,
		StdoutLogPath:   outLog,
		StderrLogPath:   errLog,
		ErrorMessage:    errMsg,
	}
}
