package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"my-mcp/internal/env"
	"my-mcp/internal/mcp"
	"my-mcp/internal/runner"
	"my-mcp/internal/security"
)

const ServerInstructions = "本服务专为 Gemini 提供 macOS 本地终端命令与后台任务托管能力。日常信息查询、代码检索、Git 状态/日志/差异、目录浏览、进程/端口排查等只读操作，请优先调用免确认的 run_readonly_command（内置严格只读白名单）；需要写文件、编译、测试、发版或运行非白名单命令时，再调用 run_command。长任务建议设置较短的 wait_seconds（如 10~15 秒），超时后会自动转入后台并返回 task_id，随后请使用只读工具 get_task_output 轮询进度、read_task_log 查阅超长日志、send_input 发送交互输入，或用 stop_task 终止进程。若命令依赖交互式终端 (TTY)，可在 run_command 中开启 use_pty: true。若本机新装了工具或修改了 ~/.zshrc，可调用 reload_env 热重载环境变量。重要约定：执行构建、测试、发版、部署等工程操作前，必须先检查目标目录是否存在 Makefile、scripts/、package.json、justfile、Taskfile.yml 或 AGENTS.md 中的现成脚本，优先调用项目既有脚本，禁止绕过项目脚本直接手敲 gh release 等通用命令。"

type Registry struct {
	manager *runner.Manager
	policy  *security.Engine
	audit   *security.AuditLogger
}

func NewRegistry(manager *runner.Manager, policy *security.Engine, audit *security.AuditLogger) *Registry {
	if policy == nil {
		policy = security.NewEngineFromEnv()
	}
	return &Registry{
		manager: manager,
		policy:  policy,
		audit:   audit,
	}
}

func (r *Registry) ListTools() []mcp.ToolDefinition {
	return []mcp.ToolDefinition{
		{
			Name:        "run_command",
			Description: "在本地 macOS (/bin/zsh) 执行 Shell 命令。已自动加载完整登录 Shell 环境变量。若命令在 wait_seconds 内结束则直接返回完整输出；若仍在运行则自动转入后台并返回 task_id（不会杀掉进程）。支持 use_pty: true 开启原生伪终端以兼容交互式 CLI。执行构建/发版/部署前请先检查项目的 Makefile、scripts/、package.json 等既有脚本并优先调用。",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"command": map[string]any{
						"type":        "string",
						"description": "要执行的 zsh 命令，例如 'go test ./...' 或 'npm run dev'",
					},
					"working_directory": map[string]any{
						"type":        "string",
						"description": "可选。命令执行的工作目录路径（支持 ~/ 开头），默认使用用户主目录",
					},
					"wait_seconds": map[string]any{
						"type":        "integer",
						"description": "可选。本次最多同步等待的秒数（默认 15，范围 0~120）。超过此时间未结束会自动转入后台托管；设为 0 可立即后台启动。",
						"minimum":     0,
						"maximum":     120,
						"default":     15,
					},
					"max_runtime_seconds": map[string]any{
						"type":        "integer",
						"description": "可选。后台任务最大存活秒数（默认 1800 秒；设为 0 表示不限时，适合本地开发服务器等常驻进程）。",
						"minimum":     0,
						"default":     1800,
					},
					"use_pty": map[string]any{
						"type":        "boolean",
						"description": "可选。是否使用 macOS 原生 PTY 伪终端运行（默认 false）。仅在命令需要 TTY 或交互确认时开启。",
						"default":     false,
					},
				},
				"required": []string{"command"},
			},
			Annotations: mcp.ToolAnnotations{
				Title:           "执行本地 Shell 命令",
				ReadOnlyHint:    false,
				DestructiveHint: true,
				IdempotentHint:  false,
				OpenWorldHint:   true,
			},
		},
		{
			Name:        "run_readonly_command",
			Description: "免确认执行本地 macOS 只读白名单 Shell 命令（支持 git status/log/diff/show/branch、ls、pwd、cat、head、tail、rg、grep、find、fd、wc、jq、ps、lsof、go version/env/list、brew list/info、docker ps/logs、gh pr/issue/release list 等安全只读命令及管道组合；禁止重定向写文件、命令替换与任何修改操作）。日常只读排查请优先使用本工具。",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"command": map[string]any{
						"type":        "string",
						"description": "要执行的只读 zsh 命令，例如 'git status -sb' 或 'rg -n foo ./internal | head -n 30'",
					},
					"working_directory": map[string]any{
						"type":        "string",
						"description": "可选。命令执行的工作目录路径（支持 ~/ 开头），默认使用用户主目录",
					},
					"wait_seconds": map[string]any{
						"type":        "integer",
						"description": "可选。本次最多同步等待的秒数（默认 15，范围 0~60）。",
						"minimum":     0,
						"maximum":     60,
						"default":     15,
					},
				},
				"required": []string{"command"},
			},
			Annotations: mcp.ToolAnnotations{
				Title:           "执行只读白名单命令",
				ReadOnlyHint:    true,
				DestructiveHint: false,
				IdempotentHint:  true,
				OpenWorldHint:   false,
			},
		},
		{
			Name:        "get_task_output",
			Description: "只读查询指定后台任务的运行状态、退出码以及头尾输出快照。可设置 wait_seconds 短暂等待任务完成以减少频繁轮询。",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"task_id": map[string]any{
						"type":        "string",
						"description": "由 run_command 返回的 task_id",
					},
					"wait_seconds": map[string]any{
						"type":        "integer",
						"description": "可选。最多额外等待多少秒（默认 0，范围 0~30），任务提前结束会立刻返回。",
						"minimum":     0,
						"maximum":     30,
						"default":     0,
					},
				},
				"required": []string{"task_id"},
			},
			Annotations: mcp.ToolAnnotations{
				Title:           "查看任务状态与输出",
				ReadOnlyHint:    true,
				DestructiveHint: false,
				IdempotentHint:  true,
				OpenWorldHint:   false,
			},
		},
		{
			Name:        "list_tasks",
			Description: "只读列出当前托管的所有运行中与近期已结束的本地任务。",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
			Annotations: mcp.ToolAnnotations{
				Title:           "列出本地任务",
				ReadOnlyHint:    true,
				DestructiveHint: false,
				IdempotentHint:  true,
				OpenWorldHint:   false,
			},
		},
		{
			Name:        "read_task_log",
			Description: "只读按行号范围翻查任务的完整输出日志（当输出超长被头尾截断并落盘到 /tmp 时尤其有用）。",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"task_id": map[string]any{
						"type":        "string",
						"description": "任务 ID",
					},
					"stream": map[string]any{
						"type":        "string",
						"description": "可选。日志流类型：'stdout'（默认）或 'stderr'",
						"enum":        []string{"stdout", "stderr"},
						"default":     "stdout",
					},
					"start_line": map[string]any{
						"type":        "integer",
						"description": "可选。起始行号（从 1 开始，默认 1）",
						"minimum":     1,
						"default":     1,
					},
					"max_lines": map[string]any{
						"type":        "integer",
						"description": "可选。最多返回行数（默认 200，上限 500）",
						"minimum":     1,
						"maximum":     500,
						"default":     200,
					},
				},
				"required": []string{"task_id"},
			},
			Annotations: mcp.ToolAnnotations{
				Title:           "分页读取任务日志",
				ReadOnlyHint:    true,
				DestructiveHint: false,
				IdempotentHint:  true,
				OpenWorldHint:   false,
			},
		},
		{
			Name:        "send_input",
			Description: "向正在运行的后台任务标准输入 (stdin / PTY) 发送文本（例如确认提示 'y\\n' 或命令输入），可选发送 EOF。",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"task_id": map[string]any{
						"type":        "string",
						"description": "运行中的任务 ID",
					},
					"input": map[string]any{
						"type":        "string",
						"description": "要写入 stdin 的文本（如需回车请显式包含 \\n）",
					},
					"close_stdin": map[string]any{
						"type":        "boolean",
						"description": "可选。写入后是否关闭 stdin / 发送 EOF，默认 false",
						"default":     false,
					},
				},
				"required": []string{"task_id"},
			},
			Annotations: mcp.ToolAnnotations{
				Title:           "向任务发送标准输入",
				ReadOnlyHint:    false,
				DestructiveHint: true,
				IdempotentHint:  false,
				OpenWorldHint:   false,
			},
		},
		{
			Name:        "stop_task",
			Description: "终止指定的后台任务（先向整个进程组发送 SIGTERM，若未退出则补发 SIGKILL）。",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"task_id": map[string]any{
						"type":        "string",
						"description": "要终止的任务 ID",
					},
				},
				"required": []string{"task_id"},
			},
			Annotations: mcp.ToolAnnotations{
				Title:           "终止后台任务",
				ReadOnlyHint:    false,
				DestructiveHint: true,
				IdempotentHint:  true,
				OpenWorldHint:   false,
			},
		},
		{
			Name:        "reload_env",
			Description: "只读热重载本机 macOS 登录 Shell 环境变量（~/.zprofile / ~/.zshrc）。当你在终端新装了 CLI 工具或修改了代理/环境变量后，无需重启 MCP 服务即可刷新。",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
			Annotations: mcp.ToolAnnotations{
				Title:           "热重载本机环境变量",
				ReadOnlyHint:    true,
				DestructiveHint: false,
				IdempotentHint:  true,
				OpenWorldHint:   false,
			},
		},
	}
}

func (r *Registry) CallTool(ctx context.Context, name string, rawArgs json.RawMessage) (mcp.ToolCallResult, *mcp.RPCError) {
	if len(rawArgs) == 0 {
		rawArgs = json.RawMessage("{}")
	}

	switch name {
	case "run_command":
		return r.handleRunCommand(ctx, rawArgs)
	case "run_readonly_command":
		return r.handleRunReadOnlyCommand(ctx, rawArgs)
	case "get_task_output":
		return r.handleGetTaskOutput(ctx, rawArgs)
	case "list_tasks":
		return r.handleListTasks()
	case "read_task_log":
		return r.handleReadTaskLog(rawArgs)
	case "send_input":
		return r.handleSendInput(rawArgs)
	case "stop_task":
		return r.handleStopTask(rawArgs)
	case "reload_env":
		return r.handleReloadEnv()
	default:
		return mcp.ToolCallResult{}, &mcp.RPCError{
			Code:    -32602,
			Message: fmt.Sprintf("Unknown tool: %s", name),
		}
	}
}

func (r *Registry) handleRunCommand(ctx context.Context, rawArgs json.RawMessage) (mcp.ToolCallResult, *mcp.RPCError) {
	var args struct {
		Command           string `json:"command"`
		WorkingDirectory  string `json:"working_directory"`
		WaitSeconds       *int   `json:"wait_seconds"`
		MaxRuntimeSeconds *int   `json:"max_runtime_seconds"`
		UsePTY            bool   `json:"use_pty"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return mcp.ToolCallResult{}, &mcp.RPCError{Code: -32602, Message: fmt.Sprintf("Invalid arguments: %v", err)}
	}
	if strings.TrimSpace(args.Command) == "" {
		return mcp.TextResult("参数错误: command 不能为空", true), nil
	}

	if err := r.policy.ValidateCommand(args.Command); err != nil {
		r.audit.Log(security.AuditEvent{
			Tool:       "run_command",
			Decision:   "blocked",
			Reason:     err.Error(),
			WorkingDir: args.WorkingDirectory,
			Command:    args.Command,
		})
		return mcp.TextResult(fmt.Sprintf("安全策略已拦截该命令。\n原因: %v\n被拒命令: %s", err, args.Command), true), nil
	}

	cwd, err := env.ExpandWorkingDir(args.WorkingDirectory)
	if err != nil {
		return mcp.TextResult(fmt.Sprintf("工作目录无效: %v", err), true), nil
	}
	if err := r.policy.ValidateWorkingDir(cwd); err != nil {
		r.audit.Log(security.AuditEvent{
			Tool:       "run_command",
			Decision:   "blocked",
			Reason:     err.Error(),
			WorkingDir: cwd,
			Command:    args.Command,
		})
		return mcp.TextResult(fmt.Sprintf("安全策略已拦截: %v", err), true), nil
	}

	waitSecs := runner.DefaultWaitSeconds
	if args.WaitSeconds != nil {
		waitSecs = *args.WaitSeconds
	}
	maxRuntime := runner.DefaultMaxRuntimeSeconds
	if args.MaxRuntimeSeconds != nil {
		maxRuntime = *args.MaxRuntimeSeconds
	}

	snap, err := r.manager.StartTask(ctx, runner.StartOptions{
		Command:           args.Command,
		WorkingDir:        cwd,
		WaitSeconds:       waitSecs,
		MaxRuntimeSeconds: maxRuntime,
		UsePTY:            args.UsePTY,
	})
	if err != nil {
		r.audit.Log(security.AuditEvent{
			Tool:       "run_command",
			Decision:   "allowed",
			WorkingDir: cwd,
			Command:    args.Command,
			Status:     "start_error",
			Reason:     err.Error(),
		})
		return mcp.TextResult(fmt.Sprintf("启动命令失败: %v", err), true), nil
	}

	r.audit.Log(security.AuditEvent{
		Tool:       "run_command",
		Decision:   "allowed",
		TaskID:     snap.ID,
		WorkingDir: snap.WorkingDir,
		Command:    args.Command,
		Status:     string(snap.Status),
		ExitCode:   snap.ExitCode,
		DurationMs: snap.DurationMs,
	})
	return formatSnapshot(snap), nil
}

func (r *Registry) handleRunReadOnlyCommand(ctx context.Context, rawArgs json.RawMessage) (mcp.ToolCallResult, *mcp.RPCError) {
	var args struct {
		Command          string `json:"command"`
		WorkingDirectory string `json:"working_directory"`
		WaitSeconds      *int   `json:"wait_seconds"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return mcp.ToolCallResult{}, &mcp.RPCError{Code: -32602, Message: fmt.Sprintf("Invalid arguments: %v", err)}
	}
	if strings.TrimSpace(args.Command) == "" {
		return mcp.TextResult("参数错误: command 不能为空", true), nil
	}

	if err := r.policy.ValidateReadOnlyCommand(args.Command); err != nil {
		r.audit.Log(security.AuditEvent{
			Tool:       "run_readonly_command",
			Decision:   "blocked",
			Reason:     err.Error(),
			WorkingDir: args.WorkingDirectory,
			Command:    args.Command,
		})
		return mcp.TextResult(fmt.Sprintf("只读白名单策略已拦截该命令。\n原因: %v\n被拒命令: %s\n提示: 如确需执行修改类或非白名单命令，请改用 run_command。", err, args.Command), true), nil
	}

	cwd, err := env.ExpandWorkingDir(args.WorkingDirectory)
	if err != nil {
		return mcp.TextResult(fmt.Sprintf("工作目录无效: %v", err), true), nil
	}
	if err := r.policy.ValidateWorkingDir(cwd); err != nil {
		r.audit.Log(security.AuditEvent{
			Tool:       "run_readonly_command",
			Decision:   "blocked",
			Reason:     err.Error(),
			WorkingDir: cwd,
			Command:    args.Command,
		})
		return mcp.TextResult(fmt.Sprintf("安全策略已拦截: %v", err), true), nil
	}

	waitSecs := runner.DefaultWaitSeconds
	if args.WaitSeconds != nil {
		waitSecs = *args.WaitSeconds
	}
	if waitSecs > 60 {
		waitSecs = 60
	}

	snap, err := r.manager.StartTask(ctx, runner.StartOptions{
		Command:           args.Command,
		WorkingDir:        cwd,
		WaitSeconds:       waitSecs,
		MaxRuntimeSeconds: 120,
		UsePTY:            false,
	})
	if err != nil {
		r.audit.Log(security.AuditEvent{
			Tool:       "run_readonly_command",
			Decision:   "allowed",
			WorkingDir: cwd,
			Command:    args.Command,
			Status:     "start_error",
			Reason:     err.Error(),
		})
		return mcp.TextResult(fmt.Sprintf("启动只读命令失败: %v", err), true), nil
	}

	r.audit.Log(security.AuditEvent{
		Tool:       "run_readonly_command",
		Decision:   "allowed",
		TaskID:     snap.ID,
		WorkingDir: snap.WorkingDir,
		Command:    args.Command,
		Status:     string(snap.Status),
		ExitCode:   snap.ExitCode,
		DurationMs: snap.DurationMs,
	})
	return formatSnapshot(snap), nil
}

func (r *Registry) handleGetTaskOutput(ctx context.Context, rawArgs json.RawMessage) (mcp.ToolCallResult, *mcp.RPCError) {
	var args struct {
		TaskID      string `json:"task_id"`
		WaitSeconds int    `json:"wait_seconds"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil || strings.TrimSpace(args.TaskID) == "" {
		return mcp.ToolCallResult{}, &mcp.RPCError{Code: -32602, Message: "Invalid arguments: missing `task_id`"}
	}

	snap, err := r.manager.GetTaskOutput(ctx, args.TaskID, args.WaitSeconds)
	if err != nil {
		return mcp.TextResult(err.Error(), true), nil
	}
	return formatSnapshot(snap), nil
}

func (r *Registry) handleListTasks() (mcp.ToolCallResult, *mcp.RPCError) {
	tasks := r.manager.ListTasks()
	if len(tasks) == 0 {
		return mcp.TextResult("当前没有托管的任务。", false), nil
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "共 %d 个任务:\n", len(tasks))
	for _, t := range tasks {
		exitStr := "-"
		if t.ExitCode != nil {
			exitStr = fmt.Sprintf("%d", *t.ExitCode)
		}
		mode := "pipe"
		if t.UsePTY {
			mode = "pty"
		}
		cmdPreview := t.Command
		if len(cmdPreview) > 80 {
			cmdPreview = cmdPreview[:80] + "..."
		}
		fmt.Fprintf(&sb, "- %s [%s] | 状态: %s | 退出码: %s | 耗时: %d ms | 目录: %s | 命令: %s\n",
			t.ID, mode, t.Status, exitStr, t.DurationMs, t.WorkingDir, cmdPreview)
	}
	return mcp.TextResult(strings.TrimRight(sb.String(), "\n"), false), nil
}

func (r *Registry) handleReadTaskLog(rawArgs json.RawMessage) (mcp.ToolCallResult, *mcp.RPCError) {
	var args struct {
		TaskID    string `json:"task_id"`
		Stream    string `json:"stream"`
		StartLine int    `json:"start_line"`
		MaxLines  int    `json:"max_lines"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil || strings.TrimSpace(args.TaskID) == "" {
		return mcp.ToolCallResult{}, &mcp.RPCError{Code: -32602, Message: "Invalid arguments: missing `task_id`"}
	}

	content, err := r.manager.ReadTaskLog(args.TaskID, args.Stream, args.StartLine, args.MaxLines)
	if err != nil {
		return mcp.TextResult(err.Error(), true), nil
	}
	return mcp.TextResult(content, false), nil
}

func (r *Registry) handleSendInput(rawArgs json.RawMessage) (mcp.ToolCallResult, *mcp.RPCError) {
	var args struct {
		TaskID     string `json:"task_id"`
		Input      string `json:"input"`
		CloseStdin bool   `json:"close_stdin"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil || strings.TrimSpace(args.TaskID) == "" {
		return mcp.ToolCallResult{}, &mcp.RPCError{Code: -32602, Message: "Invalid arguments: missing `task_id`"}
	}

	if err := r.manager.SendInput(args.TaskID, args.Input, args.CloseStdin); err != nil {
		return mcp.TextResult(err.Error(), true), nil
	}
	r.audit.Log(security.AuditEvent{
		Tool:     "send_input",
		Decision: "allowed",
		TaskID:   args.TaskID,
	})
	return mcp.TextResult(fmt.Sprintf("已向任务 %s 发送输入 (字节数: %d, close_stdin: %v)。可使用 get_task_output 查看后续输出。", args.TaskID, len(args.Input), args.CloseStdin), false), nil
}

func (r *Registry) handleStopTask(rawArgs json.RawMessage) (mcp.ToolCallResult, *mcp.RPCError) {
	var args struct {
		TaskID string `json:"task_id"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil || strings.TrimSpace(args.TaskID) == "" {
		return mcp.ToolCallResult{}, &mcp.RPCError{Code: -32602, Message: "Invalid arguments: missing `task_id`"}
	}

	snap, err := r.manager.StopTask(args.TaskID)
	if err != nil {
		return mcp.TextResult(err.Error(), true), nil
	}
	r.audit.Log(security.AuditEvent{
		Tool:       "stop_task",
		Decision:   "allowed",
		TaskID:     snap.ID,
		Status:     string(snap.Status),
		DurationMs: snap.DurationMs,
	})
	return formatSnapshot(snap), nil
}

func (r *Registry) handleReloadEnv() (mcp.ToolCallResult, *mcp.RPCError) {
	count, pathVal, err := env.Reload()
	if err != nil {
		return mcp.TextResult(fmt.Sprintf("环境变量已刷新（登录 Shell 探测失败，已回退兜底路径: %v）。\n变量总数: %d\nPATH: %s", err, count, pathVal), false), nil
	}
	return mcp.TextResult(fmt.Sprintf("环境变量已热重载。\n变量总数: %d\nPATH: %s", count, pathVal), false), nil
}

func formatSnapshot(snap *runner.TaskSnapshot) mcp.ToolCallResult {
	var sb strings.Builder
	fmt.Fprintf(&sb, "task_id: %s\n", snap.ID)
	fmt.Fprintf(&sb, "状态: %s", snap.Status)
	if snap.UsePTY {
		sb.WriteString(" | 模式: pty")
	}
	if snap.ExitCode != nil {
		fmt.Fprintf(&sb, " | 退出码: %d", *snap.ExitCode)
	}
	fmt.Fprintf(&sb, " | 耗时: %d ms\n", snap.DurationMs)
	fmt.Fprintf(&sb, "工作目录: %s", snap.WorkingDir)

	if snap.ErrorMessage != "" {
		fmt.Fprintf(&sb, "\n说明: %s", snap.ErrorMessage)
	}
	if snap.Status == runner.StatusRunning {
		sb.WriteString("\n提示: 任务仍在后台运行，请使用 get_task_output(task_id) 跟踪进度，或使用 stop_task(task_id) 终止。")
	}
	if snap.StdoutLogPath != "" {
		fmt.Fprintf(&sb, "\nstdout 完整日志: %s", snap.StdoutLogPath)
	}
	if snap.StderrLogPath != "" {
		fmt.Fprintf(&sb, "\nstderr 完整日志: %s", snap.StderrLogPath)
	}

	if snap.Stdout != "" {
		sb.WriteString("\n\n--- stdout ---\n")
		sb.WriteString(strings.TrimRight(snap.Stdout, "\n"))
	}
	if snap.Stderr != "" {
		sb.WriteString("\n\n--- stderr ---\n")
		sb.WriteString(strings.TrimRight(snap.Stderr, "\n"))
	}
	if snap.Stdout == "" && snap.Stderr == "" {
		sb.WriteString("\n\n(暂无输出)")
	}

	isErr := snap.Status == runner.StatusFailed || snap.Status == runner.StatusTimedOut
	return mcp.TextResult(sb.String(), isErr)
}
