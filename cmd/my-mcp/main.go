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
	"my-mcp/internal/tools"
)

const version = "0.1.0"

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
			return
		}
	}

	// 后台预热完整 macOS 登录环境变量
	env.Prewarm()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	manager := runner.NewManager()
	defer manager.ShutdownAll()

	registry := tools.NewRegistry(manager)
	server := mcp.NewServer("my-mcp", version, tools.ServerInstructions, registry)

	if err := server.ServeStdio(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "[my-mcp] fatal error: %v\n", err)
		os.Exit(1)
	}
}
