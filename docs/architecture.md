# 架构设计文档 (Architecture)

## 1. 设计目标与定位

`my-mcp` 是专为 **Gemini 桌面客户端** 设计的 macOS 本地命令执行与后台任务托管 MCP 服务器，采用 **Go 标准库优先** 策略：

- **低磁盘占用**：零重型外部依赖，无庞大的构建缓存目录，剥离符号后的单二进制文件约 3 MB。
- **高并发不阻塞**：读写分离的 JSON-RPC 2.0 事件循环，避免长耗时命令阻塞客户端 `ping`、取消信号或其他只读查询。
- **面向 Gemini 能力互补**：不重复造文件管理轮子，将工具收敛在 6 个高频终端与任务管理能力上，并通过 MCP `annotations` 区分只读与写入操作。

## 2. 模块划分

```text
MyMcp/
├── cmd/my-mcp/main.go          # 程序入口、CLI 参数、信号监听、优雅清理
├── docs/                       # 架构、安全与路线图文档
├── internal/
│   ├── env/macos.go            # 登录 Shell 完整环境变量探测与工作目录解析
│   ├── mcp/
│   │   ├── protocol.go         # JSON-RPC 2.0 与 MCP 工具数据结构
│   │   └── server.go           # 并发 stdio 服务端与请求取消管理
│   ├── runner/
│   │   ├── buffer.go           # 头尾双缓冲 (16KB + 64KB) 与延迟溢盘日志
│   │   └── manager.go          # 后台任务生命周期、独立进程组与超时控制
│   ├── security/
│   │   ├── policy.go           # 高危命令拦截、路径规范化与目录白名单
│   │   ├── config.go           # 自定义策略文件加载（Phase 2）
│   │   └── audit.go            # 轻量滚动审计日志（Phase 2）
│   └── tools/registry.go       # 6 个核心 MCP 工具注册、校验与输出格式化
├── Makefile
└── go.mod
```

## 3. 核心机制

### 3.1 并发 stdio MCP 通信 (`internal/mcp`)
- 主 goroutine 使用 `bufio.Reader.ReadBytes('\n')` 持续读取 `stdin`（无 64 KB 行长限制）。
- 每条单请求派生独立 goroutine 处理，响应通过带 `sync.Mutex` 的 `bufio.Writer` 串行刷写到 `stdout`。
- 服务端严格保证 `stdout` 仅输出合法 JSON-RPC 报文，所有诊断日志全部写往 `stderr`。
- 维护 `inFlight map[string]context.CancelFunc`，收到 `notifications/cancelled` 时立即取消对应请求上下文。

### 3.2 短等同步 + 长跑自动转后台 (`internal/runner`)
- `run_command` 启动 `/bin/zsh -c <command>`，配置 `SysProcAttr{Setpgid: true}` 创建独立进程组。
- 在 `wait_seconds`（默认 15s，范围 0~120s）窗口内：
  - 若命令结束，直接同步返回完整结果；
  - 若客户端取消请求（`ctx.Done()`），立刻向进程组发送终止信号；
  - 若超过 `wait_seconds` 仍在运行，**不终止进程**，立刻返回 `status: running` 与 `task_id`，转入后台托管。
- 后台任务受 `max_runtime_seconds` 约束（默认 1800s，0 表示常驻不限时）；当 MCP 服务收到 `stdin` EOF 或 `SIGINT`/`SIGTERM` 时，调用 `ShutdownAll()` 统一清理所有活跃进程组（先 `SIGTERM`，1.5s 后补发 `SIGKILL`）。

### 3.3 头尾保留缓冲与延迟溢盘 (`internal/runner/buffer.go`)
- 内存中每个流（`stdout`/`stderr`）保留 **前 16 KB**（启动上下文）+ **末尾 64 KB 环形缓冲**（确保编译/测试报错堆栈不丢失），截断时按 UTF-8 rune 边界对齐。
- 仅当单流总输出超过 80 KB 时，才延迟在 `/tmp/my-mcp-logs/` 创建完整日志文件（单文件上限 8 MB，服务启动时自动清理 24 小时前旧日志），短命令零磁盘写入。

### 3.4 macOS 登录环境同步 (`internal/env/macos.go`)
- 启动时在后台通过 `/bin/zsh -lic 'env -0'`（8 秒超时保护）一次性拉取用户完整环境变量（含 `PATH`、代理、`GOPATH`、`JAVA_HOME`、`SSH_AUTH_SOCK` 等），过滤 `PWD`/`OLDPWD`/`SHLVL`/`_` 等瞬态变量并兜底补全常见工具链路径。
- 当 GUI 客户端启动导致 `cwd` 为 `/` 时，默认工作目录自动回退至 `$HOME`。

## 4. 工具清单与权限分级

| 工具名 | `readOnlyHint` | `destructiveHint` | 用途 |
| :--- | :---: | :---: | :--- |
| `run_command` | `false` | `true` | 执行命令，支持 `wait_seconds` 自动转后台 |
| `get_task_output` | `true` | `false` | 轮询任务状态与头尾输出快照（可选短等待） |
| `list_tasks` | `true` | `false` | 列出当前托管任务 |
| `read_task_log` | `true` | `false` | 分页查阅完整或溢盘日志 |
| `send_input` | `false` | `true` | 向运行中任务写入 `stdin` |
| `stop_task` | `false` | `true` | 终止指定后台任务进程组 |
