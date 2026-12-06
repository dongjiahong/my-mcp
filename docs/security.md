# 安全模型与策略文档 (Security)

## 1. 安全定位

本服务的内置安全策略属于**应用层护栏与审计体系**，旨在防止 AI 误操作、常见破坏性指令以及越权目录访问，**并非操作系统级别的强沙盒隔离**。建议同时配合 Gemini 客户端自身的授权确认机制使用。

## 2. 分层防护设计

### 第一层：工作目录白名单与路径规范化
- 可通过环境变量 `MY_MCP_ALLOWED_DIRS`（冒号分隔，如 `~/develop:/tmp`）或策略文件 `allowed_dirs` 限制允许的工作目录范围。
- 校验前会对路径执行 `filepath.Abs`、`filepath.Clean` 与 `filepath.EvalSymlinks`，防止通过 `../` 或软链接逃逸出白名单目录。

### 第二层：高危命令词法与规则拦截
- **复合命令拆解**：感知单双引号、反斜杠转义、管道/分号/逻辑连接符以及 `$(...)`/反引号命令替换，并穿透 `env`/`nohup`/`xargs`/`exec`/`command` 等包装器。
- **递归子 Shell 检查**：对 `sh`/`bash`/`zsh -c "..."` 与 `eval` 进行递归校验（最大深度 5 层）。
- **默认拦截范围**：
  - 提权：`sudo`、`su`、`doas`、`pkexec`、`visudo`、`osascript ... administrator privileges`
  - 系统与磁盘破坏：`shutdown`、`reboot`、`halt`、`poweroff`、`csrutil`、`fdisk`、`pdisk`、`mkfs*`、`newfs*`、`dd of=/dev/`、直接写入 `/dev/disk*`、`diskutil` 破坏性子命令、`spctl --disable`、修改 `nvram`
  - Fork 炸弹与根/主目录批量删除：`find / -delete`、`rm` / `chmod -R` / `chown -R` 对 `/`、`~`、`$HOME`、`.`/`..`、顶层系统目录、`/Users/<user>`、`/Volumes/<disk>` 的操作（对绝对路径执行 `filepath.Clean` 拦截 `/Users/alice/tmp/..` 类穿越）
  - 敏感配置文件覆写保护（Phase 2）：拦截直接通过 `>` / `>>` 重定向写入 `~/.zshrc`、`~/.zprofile`、`~/.bashrc`、`~/.ssh/authorized_keys` 等关键文件

### 第三层：自定义策略文件（Phase 2）
默认读取 `~/.config/my-mcp/policy.json`（可通过 `MY_MCP_POLICY_FILE` 覆盖），示例格式：

```json
{
  "allowed_dirs": ["~/develop", "/tmp"],
  "extra_blocked_commands": ["kubectl", "terraform"],
  "extra_blocked_patterns": [
    {
      "pattern": "(?i)git\\s+push\\s+.*--force",
      "reason": "禁止强制推送 git 仓库"
    }
  ]
}
```

### 第四层：轻量滚动审计日志（Phase 2）
- 默认写入 `~/.local/state/my-mcp/audit.jsonl`（可通过 `MY_MCP_AUDIT_LOG` 自定义路径，设为 `off` 可关闭）。
- 采用 JSON Lines 格式记录时间、工具名、命令摘要、工作目录、安全决策（`allowed` / `blocked`）、执行状态、退出码与耗时。
- 单文件达到 **2 MB** 自动轮转为 `audit.jsonl.1`（仅保留 1 份历史备份，总磁盘占用不超过 4 MB）。
