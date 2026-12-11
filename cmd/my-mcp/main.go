package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"my-mcp/internal/env"
	"my-mcp/internal/mcp"
	"my-mcp/internal/runner"
	"my-mcp/internal/security"
	"my-mcp/internal/tools"
)

const version = "0.4.0"

func main() {
	for _, arg := range os.Args[1:] {
		switch arg {
		case "-v", "-V", "--version":
			fmt.Printf("my-mcp %s\n", version)
			return
		case "-h", "--help":
			fmt.Printf("my-mcp %s - 面向 Gemini 桌面端的 macOS 本地命令与后台任务 MCP 服务器 (stdio)\n", version)
			fmt.Println("用法: 将编译后的二进制绝对路径填入 Gemini 客户端的本地 MCP 启动命令中。")
			fmt.Println("可选环境变量:")
			fmt.Println("  MY_MCP_ALLOWED_DIRS  冒号分隔的允许工作目录白名单，例如 ~/develop:/tmp")
			fmt.Println("  MY_MCP_POLICY_FILE   自定义安全策略 JSON 文件路径（默认 ~/.config/my-mcp/policy.json）")
			fmt.Println("  MY_MCP_AUDIT_LOG     滚动审计日志路径（默认 ~/.local/state/my-mcp/audit.jsonl，设为 off 关闭）")
			return
		}
	}

	// 后台预热完整 macOS 登录环境变量
	env.Prewarm()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	policyEngine := security.NewEngineFromEnv()
	auditLogger := security.NewAuditLoggerFromEnv()

	manager := runner.NewManager()
	defer manager.ShutdownAll()

	registry := tools.NewRegistry(manager, policyEngine, auditLogger)
	server := mcp.NewServer("my-mcp", version, tools.ServerInstructions, registry)

	if err := server.ServeStdio(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "[my-mcp] fatal error: %v\n", err)
		os.Exit(1)
	}
}
