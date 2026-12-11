# my-mcp

专为 **Gemini 桌面客户端** 打造的 macOS 本地 Shell 命令与后台任务托管 MCP 服务器（`stdio` JSON-RPC 2.0）。

采用 **100% 纯 Go 标准库** 编写，零第三方依赖，编译后的单二进制体积仅 **~3.1 MB**，不占磁盘空间。

## 为什么做这个项目

传统的极简本地 Shell MCP 通常存在同步阻塞、长命令触发客户端超时、输出只留头部丢掉末尾报错、仅加载 `PATH` 丢失代理/SDK 变量、以及只读与写入共用一个确认弹窗等痛点。`my-mcp` 针对 Gemini 桌面客户端的工作流做了专门设计：

- **并发不阻塞**：读写分离的 `stdio` 事件循环，耗时命令不会阻塞 `ping`、`notifications/cancelled` 或并行只读查询。
- **短等同步 + 长跑自动转后台**：`run_command` 在 `wait_seconds`（默认 15 秒）内结束直接返回结果；超时仍在运行则**不杀进程**，自动转入后台托管并返回 `task_id`，彻底规避客户端单次调用超时。
- **实时进度上报**：支持 MCP `notifications/progress`，在同步等待窗口内每 2 秒推送进度与已输出字节数；收到 `notifications/cancelled` 或客户端关闭时自动清理所有子进程组，不留僵尸进程。
- **原生 macOS PTY 交互支持**：纯标准库调用 `/dev/ptmx`，在 `run_command` 中开启 `use_pty: true` 即可运行依赖 TTY 的交互式 CLI，配合 `send_input` 喂入确认或指令。
- **头尾双缓冲 + 延迟溢盘日志**：每个流在内存中保留 **前 16 KB + 末尾 64 KB**（确保编译/测试末尾报错堆栈不丢失，UTF-8 安全截断）；仅当超长时延迟写入 `/tmp/my-mcp-logs/`（单流上限 8 MB，自动清理 24 小时前旧日志），短命令零磁盘写入。
- **完整登录 Shell 环境 + 热重载**：启动时后台通过 `/bin/zsh -lic 'env -0'` 加载完整环境变量（`PATH`、代理、`GOPATH`、`JAVA_HOME`、`SSH_AUTH_SOCK` 等），新装工具或改了 `~/.zshrc` 后可直接调用 `reload_env` 热刷新。
- **权限按只读/写入拆分**：内置只读白名单命令工具 `run_readonly_command`，与轮询状态、查任务、翻日志、重载环境一并标为 `readOnlyHint: true, destructiveHint: false`，大幅减少日常排查时的授权弹窗；高危命令拦截、敏感配置文件写保护、目录白名单与滚动审计日志共同兜底。

## 快速开始

### 环境要求

- macOS（Darwin）
- Go 1.24+（仅编译时需要，运行时单二进制无任何外部依赖）

### 编译与安装

```bash
# 运行单元测试并编译安装到 ~/.local/bin/my-mcp
make test
make install

# 如需释放 Go 编译缓存节省磁盘空间
make clean
```

验证安装：

```bash
~/.local/bin/my-mcp --version
```

## 在 Gemini 客户端中配置

1. 打开 Gemini 客户端 **设置自定义的关联应用 -> 本地 MCP**。
2. 按如下信息填写：
   - **Name**：`Local Shell`（或任意名称）
   - **说明**：`在本地 macOS 终端执行命令与托管后台任务`
   - **命令**：`/Users/<你的用户名>/.local/bin/my-mcp`
   - **Allow full file access**：按需勾选（未勾选时受客户端目录授权限制）
3. 保存并启用即可。

## 工具清单与使用方式

服务端共暴露 **8 个工具**，并已在 MCP `initialize.instructions` 中内置工作流指引，Gemini 会自动按场景选用：

| 工具名 | 只读 | 典型用途 |
| :--- | :---: | :--- |
| `run_command` | 否 | 执行任意命令，支持 `wait_seconds` 自动转后台、`max_runtime_seconds` 与 `use_pty` |
| `run_readonly_command` | 是 | 免确认执行只读白名单命令（`git status/diff/log`、`ls`、`rg`、`grep`、`cat`、`find`、`lsof`、`ps`、`go list/env` 等），禁止重定向写文件与命令替换 |
| `get_task_output` | 是 | 查询后台任务状态、退出码与头尾输出快照（可设 `wait_seconds` 短等） |
| `list_tasks` | 是 | 列出当前托管的所有运行中与近期已结束任务 |
| `read_task_log` | 是 | 按行号分页查阅超长输出日志（支持 `stdout` / `stderr`） |
| `send_input` | 否 | 向运行中任务的 `stdin` / PTY 发送交互输入（如 `y\n`） |
| `stop_task` | 否 | 优雅终止后台任务的整个进程组（`SIGTERM` -> `SIGKILL`） |
| `reload_env` | 是 | 热重载本机 `~/.zprofile` / `~/.zshrc` 环境变量，无需重启 MCP |

### `run_command` 参数说明

| 参数 | 类型 | 必填 | 默认值 | 说明 |
| :--- | :--- | :---: | :---: | :--- |
| `command` | `string` | 是 | - | 要在 `/bin/zsh -c` 中执行的命令 |
| `working_directory` | `string` | 否 | `$HOME` | 工作目录（支持 `~/`，自动修正 GUI 默认 `/`） |
| `wait_seconds` | `integer` | 否 | `15` | 同步等待上限（`0~120` 秒），超时未完自动转后台；`0` 表示立即后台启动 |
| `max_runtime_seconds` | `integer` | 否 | `1800` | 任务最大存活秒数；设为 `0` 表示不限时（适合 `npm run dev` 等常驻服务） |
| `use_pty` | `boolean` | 否 | `false` | 是否开启 macOS 原生 PTY 伪终端（交互式 CLI 按需开启） |

### `run_readonly_command` 参数与只读白名单说明

| 参数 | 类型 | 必填 | 默认值 | 说明 |
| :--- | :--- | :---: | :---: | :--- |
| `command` | `string` | 是 | - | 要执行的只读 zsh 命令（支持管道、逻辑连接符与临时变量） |
| `working_directory` | `string` | 否 | `$HOME` | 工作目录（支持 `~/`，自动修正 GUI 默认 `/`） |
| `wait_seconds` | `integer` | 否 | `15` | 同步等待上限（`0~60` 秒），单次任务最大存活 `120` 秒 |

**内置只读白名单覆盖范围：**
- **文件与文本检索**：`ls`、`pwd`、`tree`、`stat`、`file`、`du`、`df`、`cat`、`head`、`tail`、`wc`、`rg`、`grep`、`diff`、`jq`、`shasum`、`md5` 等。
- **系统与进程查询**：`ps`、`pgrep`、`lsof`、`which`、`uname`、`sw_vers`、`whoami`、`uptime`、`printenv`、`mdfind`、`otool`、`nm` 等。
- **带子命令/参数护栏的开发工具**：
  - `git`：仅放行 `status`、`log`、`diff`、`show`、`branch`（禁增删改）、`tag`（仅列表/校验）、`remote -v/show`、`stash list/show`、`config --list/--get`、`blame`、`grep`、`rev-parse` 等（禁止 `git -c`）。
  - `find` / `fd`：禁止 `-delete`、`-exec`、`-x`/`-X` 等执行或删除参数。
  - `go` / `cargo` / `npm` / `pnpm` / `yarn` / `brew` / `docker` / `gh`：仅放行查询类子命令（如 `go version/env/list/doc/vet/mod why`、`brew list/info/search`、`docker ps/images/logs`、`gh pr/issue/release list/view`）。
  - macOS 工具：`diskutil list/info`、`plutil -p/-lint`、`defaults read`、`codesign -dv`、`lipo -info`、`xcode-select -p`。
  - 常见运行时（`node`、`python3`、`rustc`、`swift`、`java`、`make` 等）：仅放行查版本号（如 `--version`）。

**语法护栏：**
- 允许管道 `|`、`&&`、`||`、`;`、`2>&1`、`2>/dev/null`，以及无害的临时变量赋值（例如先定义 `DIR=/path/to/pkg` 再执行 `grep ... "$DIR" 2>/dev/null | head -n 20`）。
- 禁止输出重定向写文件（`>`、`>>`）、命令替换（`$(...)`、反引号）、进程替换（`<(...)`）、子 Shell、`sort -o`、`yq -i`、`awk`/`sed`，以及覆写 `PATH`/`DYLD_*`/`LD_*`/`GIT_*` 等敏感环境变量。

### 常见使用场景

- **高频只读排查（免确认）**（如 `git status`、`git diff`、`rg` 搜代码、`lsof` 查端口）：Gemini 会优先调用 `run_readonly_command`，无需反复点确认弹窗。
- **构建、测试与修改类命令**（如 `go test ./...`、`make install`、`git commit`）：默认走 `run_command` 弹确认框；如果希望把 `go test` 等高频命令也设为免确认，可加入下方的 `extra_readonly_commands`。
- **耗时构建 / 本地开发服务**（如 `npm run dev`、大项目编译）：超时后自动转入后台并返回 `task_id`，Gemini 可静默调用 `get_task_output` 跟踪进度，完成后用 `stop_task` 关掉服务。
- **超长日志定位**：输出超过 80 KB 时，结果会保留前 16 KB + 末尾 64 KB 并给出 `/tmp/my-mcp-logs/...` 路径，Gemini 可用 `read_task_log(task_id, start_line, max_lines)` 精确翻查中间日志。
- **交互式确认**：需要输入 `[y/N]` 或命令行交互时，开启 `use_pty: true` 并配合 `send_input` 发送输入。

## 安全策略与审计日志

> 内置安全机制属于应用层护栏与审计，并非操作系统级强沙盒隔离，请结合客户端的授权确认机制一起使用。

### 1. 内置防护
- 自动拦截提权命令（`sudo`/`su`/`doas`/`pkexec`/`osascript ... administrator privileges`）、关机与磁盘破坏（`shutdown`/`reboot`/`mkfs*`/`dd of=/dev/`/`diskutil erase*`/`csrutil`/`spctl --disable`/非只读 `nvram`）、Fork 炸弹。
- 递归校验 `sh`/`bash`/`zsh -c` 与 `eval` 子命令（最深 5 层）。
- 禁止 `rm`/`chmod -R`/`chown -R` 操作根目录、主目录、系统顶层目录、整块 `/Volumes/<Disk>`（对绝对路径执行规范化，拦截 `../` 路径穿越）。
- 禁止直接通过 `>`/`>>` 覆写 `~/.zshrc`、`~/.zprofile`、`~/.bashrc`、`~/.ssh/authorized_keys`、`/etc/*` 等敏感配置。

### 2. 环境变量与自定义策略文件

| 环境变量 | 说明 |
| :--- | :--- |
| `MY_MCP_ALLOWED_DIRS` | 冒号分隔的允许工作目录白名单，例如 `~/develop:/tmp`（自动解析软链接） |
| `MY_MCP_POLICY_FILE` | 自定义安全策略 JSON 路径（默认自动读取 `~/.config/my-mcp/policy.json`） |
| `MY_MCP_AUDIT_LOG` | 滚动审计日志路径（默认 `~/.local/state/my-mcp/audit.jsonl`，设为 `off` 关闭） |

`~/.config/my-mcp/policy.json` 示例：

```json
{
  "allowed_dirs": ["~/develop", "/tmp"],
  "extra_blocked_commands": ["kubectl", "terraform"],
  "extra_readonly_commands": ["tokei", "go test", "npm run lint"],
  "extra_blocked_patterns": [
    {
      "pattern": "(?i)git\\s+push\\s+.*--force",
      "reason": "禁止强制推送 git 仓库"
    }
  ]
}
```

**`extra_readonly_commands` 自定义白名单写法：**
- **单命令**（如 `"tokei"`、`"btop"`）：放行该命令的任意参数。
- **二级/多级子命令前缀**（如 `"go test"`、`"npm run lint"`）：按空格逐词前缀匹配——配置 `"go test"` 后，`go test -v ./...` 会自动放行，而 `go run ...` 仍会被拦截。
- **优先级与生效方式**：`extra_blocked_commands` 黑名单优先级始终高于白名单，且只读语法护栏（禁 `>` 写文件、禁 `$(...)` 等）依然生效。修改 `policy.json` 后，在 Gemini 客户端重连一次 MCP 即可生效。

### 3. 滚动审计日志
每次 `run_command`、`run_readonly_command`、`send_input`、`stop_task` 的放行与拦截都会以 JSONL 格式记录到 `~/.local/state/my-mcp/audit.jsonl`。单文件达到 **2 MB** 自动轮转为 `audit.jsonl.1`（总磁盘占用上限 4 MB），排查最近执行记录可直接运行：

```bash
tail -n 20 ~/.local/state/my-mcp/audit.jsonl
```

## 项目结构与文档

```text
MyMcp/
├── cmd/my-mcp/main.go            # 入口、CLI 参数、优雅退出清理
├── docs/
│   ├── architecture.md           # 架构设计文档
│   ├── security.md               # 安全模型与策略规范
│   └── roadmap.md                # 三阶段开发路线图（已全部完成）
├── internal/
│   ├── env/macos.go              # macOS 完整登录环境同步与热重载
│   ├── mcp/                      # 并发 stdio JSON-RPC 2.0 服务端与进度通知
│   ├── runner/                   # 后台任务托管、原生 PTY、头尾双缓冲与溢盘日志
│   ├── security/                 # 高危命令拦截、只读白名单校验、自定义策略与滚动审计日志
│   └── tools/registry.go         # 面向 Gemini 的 8 个工具注册与格式化
├── Makefile
└── go.mod
```

## 开发与测试

```bash
make test    # 运行全部单元测试
make build   # 在当前目录构建 ./my-mcp
make smoke   # 运行 stdio JSON-RPC 端到端冒烟测试
make install # 安装到 ~/.local/bin/my-mcp
make clean   # 清理编译产物与 Go 构建缓存
```
