# my-mcp (Go)

专为 **Gemini 桌面客户端** 设计的 macOS 本地 Shell 命令与后台任务托管 MCP 服务器，纯 Go 标准库实现（零外部依赖，体积约 3 MB，磁盘占用极低）。

## 核心特性

- **并发异步 MCP 服务**：`stdin` 读取与任务执行完全解耦，耗时命令不会阻塞 `ping`、`notifications/cancelled` 或并行只读查询。
- **短等同步 + 长跑自动转后台**：`run_command` 在 `wait_seconds`（默认 15 秒）内结束则直接返回结果；超时仍在运行则自动转入后台托管并返回 `task_id`（不杀进程），规避客户端单次调用超时限制。
- **权限按只读/写入拆分**：`get_task_output`、`list_tasks`、`read_task_log` 标注为 `readOnlyHint: true, destructiveHint: false`，轮询构建进度不反复打扰确认。
- **头尾双缓冲 + 延迟溢盘日志**：内存中同时保留前 16 KB 与末尾 64 KB（确保编译/测试末尾报错不丢失），超长时自动流式写入 `/tmp/my-mcp-logs/`（单任务上限 8 MB），可用 `read_task_log` 按行翻查。
- **完整 macOS 环境变量加载**：后台通过 `/bin/zsh -lic 'env -0'` 提取用户完整环境变量（含 `PATH`、代理、`GOPATH`、`JAVA_HOME` 等），并自动修正 GUI 默认 `/` 工作目录。
- **分层安全与滚动审计**：内置高危命令拦截、路径规范化、`MY_MCP_ALLOWED_DIRS` 目录白名单、自定义策略文件与轻量滚动审计日志。

## 项目文档

- [架构设计](./docs/architecture.md)
- [安全模型与策略](./docs/security.md)
- [开发路线图](./docs/roadmap.md)

## 编译与安装

```bash
make test
make install
```

二进制会安装到 `~/.local/bin/my-mcp`。如需清理编译缓存释放磁盘空间：

```bash
make clean
```

## 在 Gemini 客户端中配置

打开 **设置自定义的关联应用 -> 本地 MCP**：

- **Name**：`Local Shell`
- **说明**：`在本地 macOS 终端执行命令与托管后台任务`
- **命令**：`/Users/<你的用户名>/.local/bin/my-mcp`
- **Allow full file access**：按需勾选

### 可选环境变量

| 变量 | 说明 |
| :--- | :--- |
| `MY_MCP_ALLOWED_DIRS` | 冒号分隔的允许工作目录白名单，例如 `~/develop:/tmp` |
| `MY_MCP_POLICY_FILE` | 自定义安全策略 JSON 路径（默认 `~/.config/my-mcp/policy.json`） |
| `MY_MCP_AUDIT_LOG` | 审计日志路径（默认 `~/.local/state/my-mcp/audit.jsonl`，设为 `off` 关闭） |

## 暴露的工具

| 工具名 | 只读 | 说明 |
| :--- | :---: | :--- |
| `run_command` | 否 | 执行命令，支持 `wait_seconds` 智能转后台、`max_runtime_seconds` 与 `use_pty` 原生伪终端 |
| `get_task_output` | 是 | 查询任务状态、退出码与头尾输出快照（可选短等待并推送进度通知） |
| `list_tasks` | 是 | 列出当前托管的所有运行中与近期已结束任务 |
| `read_task_log` | 是 | 按行号分页查阅完整日志（支持 `stdout` / `stderr`） |
| `send_input` | 否 | 向运行中任务的 `stdin` / PTY 发送交互输入 |
| `stop_task` | 否 | 优雅终止任务所属的整个进程组 |
| `reload_env` | 是 | 热重载本机 macOS 登录 Shell 环境变量，无需重启 MCP |
