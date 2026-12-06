# 开发路线图 (Roadmap)

## Phase 1：核心闭环与并发基础（已完成）
- [x] Go 模块初始化（零外部依赖，单二进制 ~3 MB）
- [x] 并发读写分离的 JSON-RPC 2.0 `stdio` MCP 服务端与 `notifications/cancelled` 支持
- [x] macOS 完整登录 Shell 环境变量同步（`zsh -lic 'env -0'`）
- [x] 异步后台任务管理器（`wait_seconds` 智能转后台、独立进程组、优雅退出清理）
- [x] 头尾保留环形缓冲（16 KB + 64 KB）与 `/tmp` 延迟溢盘日志
- [x] 面向 Gemini 的工具注册与只读/写入权限标注
- [x] 基础高危命令拦截、路径规范化与单元测试

## Phase 2：安全加固、审计与工程化（已完成）
- [x] 项目整理：`docs/` 设计文档与 `Makefile`
- [x] Git 仓库初始化与基线保护提交
- [x] 轻量滚动审计日志（`internal/security/audit.go`，JSONL 格式、2 MB 轮转）
- [x] 自定义安全策略文件支持（`internal/security/config.go`）与敏感 dotfile 重定向覆写拦截
- [x] 将审计与自定义策略接入工具调用链路并补充单元测试

## Phase 3：交互式增强与可观测性（已完成）
- [x] 纯 Go 标准库实现 macOS 原生 PTY 伪终端（`internal/runner/pty_darwin.go`，零外部依赖），`run_command` 支持 `use_pty: true`
- [x] 接入 MCP `notifications/progress`（解析 `_meta.progressToken`），在同步等待期间定期上报长任务进度
- [x] 支持热重载本机环境变量工具（`reload_env`），修改 `~/.zshrc` 或新装工具无需重启 MCP 服务
