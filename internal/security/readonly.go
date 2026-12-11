package security

import (
	"fmt"
	"strings"
)

// pureReadOnlyCommands 为无需额外参数限制即可安全只读执行的命令白名单。
var pureReadOnlyCommands = map[string]bool{
	// 目录与文件元信息
	"ls":       true,
	"pwd":      true,
	"tree":     true,
	"stat":     true,
	"file":     true,
	"readlink": true,
	"realpath": true,
	"du":       true,
	"df":       true,
	"basename": true,
	"dirname":  true,

	// 文件内容读取与文本检索
	"cat":     true,
	"head":    true,
	"tail":    true,
	"wc":      true,
	"nl":      true,
	"strings": true,
	"hexdump": true,
	"xxd":     true,
	"od":      true,
	"grep":    true,
	"egrep":   true,
	"fgrep":   true,
	"rg":      true,
	"ag":      true,
	"ack":     true,
	"cut":     true,
	"tr":      true,
	"uniq":    true,
	"diff":    true,
	"cmp":     true,
	"comm":    true,
	"column":  true,
	"fold":    true,
	"rev":     true,
	"paste":   true,
	"jq":      true,
	"echo":    true,
	"printf":  true,
	"true":    true,
	"false":   true,
	"test":    true,
	"[":       true,

	// 校验与编码
	"shasum":    true,
	"sha256sum": true,
	"md5":       true,
	"md5sum":    true,
	"cksum":     true,
	"base64":    true,

	// 系统与进程只读查询
	"which":    true,
	"whereis":  true,
	"type":     true,
	"uname":    true,
	"sw_vers":  true,
	"hostname": true,
	"whoami":   true,
	"id":       true,
	"uptime":   true,
	"date":     true,
	"cal":      true,
	"arch":     true,
	"vm_stat":  true,
	"ps":       true,
	"pgrep":    true,
	"lsof":     true,
	"printenv": true,
	"locale":   true,
	"mdls":     true,
	"mdfind":   true,
	"otool":    true,
	"nm":       true,
}

// versionOnlyCommands 仅允许查询版本号的运行时/构建工具。
var versionOnlyCommands = map[string]bool{
	"node":       true,
	"python":     true,
	"python3":    true,
	"rustc":      true,
	"swift":      true,
	"java":       true,
	"javac":      true,
	"ruby":       true,
	"php":        true,
	"bun":        true,
	"deno":       true,
	"flutter":    true,
	"dart":       true,
	"xcodebuild": true,
	"cmake":      true,
	"make":       true,
}

// ValidateReadOnlyCommand 使用默认引擎校验命令是否符合只读白名单。
func ValidateReadOnlyCommand(command string) error {
	return (&Engine{}).ValidateReadOnlyCommand(command)
}

// ValidateReadOnlyCommand 严格校验命令是否属于只读白名单，禁止任何重定向写入、命令替换、子 Shell 与非白名单命令。
func (e *Engine) ValidateReadOnlyCommand(command string) error {
	trimmed := strings.TrimSpace(command)
	if trimmed == "" {
		return fmt.Errorf("命令不能为空")
	}

	// 先复用通用高危规则与自定义黑名单
	if err := e.ValidateCommand(trimmed); err != nil {
		return err
	}

	// 禁止只读模式下的危险 Shell 语法（重定向写文件、命令替换、进程替换、后台执行、子 Shell）
	if err := checkReadOnlySyntax(trimmed); err != nil {
		return err
	}

	segments := splitReadOnlySegments(trimmed)
	if len(segments) == 0 {
		return fmt.Errorf("命令不能为空")
	}

	for _, seg := range segments {
		if err := e.checkReadOnlySegment(seg); err != nil {
			return err
		}
	}
	return nil
}

func checkReadOnlySyntax(input string) error {
	runes := []rune(input)
	inSingle := false
	inDouble := false
	escaped := false

	for i := 0; i < len(runes); i++ {
		c := runes[i]
		if escaped {
			escaped = false
			continue
		}
		if c == '\\' && !inSingle {
			escaped = true
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}

		// 单引号之外（含双引号内）禁止命令替换
		if !inSingle {
			if c == '`' {
				return fmt.Errorf("只读模式禁止使用反引号命令替换")
			}
			if c == '$' && i+1 < len(runes) && runes[i+1] == '(' {
				return fmt.Errorf("只读模式禁止使用 $(...) 命令替换")
			}
		}

		if inSingle || inDouble {
			continue
		}

		// 禁止子 Shell 与进程替换
		if c == '(' || c == ')' {
			return fmt.Errorf("只读模式禁止使用子 Shell 或进程替换语法")
		}
		if c == '<' && i+1 < len(runes) && runes[i+1] == '(' {
			return fmt.Errorf("只读模式禁止使用进程替换 <(...)")
		}
		if c == '<' && i+1 < len(runes) && runes[i+1] == '>' {
			return fmt.Errorf("只读模式禁止使用读写重定向 <>")
		}

		// 禁止输出重定向（仅放行 2>&1 与 2>/dev/null）
		if c == '>' {
			if isAllowedRedirection(runes, i) {
				continue
			}
			return fmt.Errorf("只读模式禁止使用输出重定向 '>'（仅允许 2>&1 或 2>/dev/null）")
		}

		// 禁止单个 & 后台执行（允许 && 与 2>&1）
		if c == '&' {
			prevIsAmp := i > 0 && runes[i-1] == '&'
			nextIsAmp := i+1 < len(runes) && runes[i+1] == '&'
			prevIsGt := i > 0 && runes[i-1] == '>'
			if !prevIsAmp && !nextIsAmp && !prevIsGt {
				return fmt.Errorf("只读模式禁止使用后台符号 '&'")
			}
		}
	}

	if inSingle || inDouble {
		return fmt.Errorf("命令存在未闭合的引号")
	}
	return nil
}

// isAllowedRedirection 检查位于 '>' 位置的重定向是否为安全的 2>&1 或 2>/dev/null。
func isAllowedRedirection(runes []rune, gtIdx int) bool {
	// 仅允许 fd 2 重定向（前一个字符必须是 '2'，且 '2' 前是空白或行首）
	if gtIdx == 0 || runes[gtIdx-1] != '2' {
		return false
	}
	if gtIdx >= 2 && runes[gtIdx-2] != ' ' && runes[gtIdx-2] != '\t' && runes[gtIdx-2] != ';' && runes[gtIdx-2] != '|' && runes[gtIdx-2] != '&' {
		return false
	}

	rest := string(runes[gtIdx+1:])
	if strings.HasPrefix(rest, "&1") {
		if len(rest) == 2 || isShellDelim(rest[2]) {
			return true
		}
	}
	restTrimmed := strings.TrimLeft(rest, " \t")
	if strings.HasPrefix(restTrimmed, "/dev/null") {
		after := restTrimmed[len("/dev/null"):]
		if len(after) == 0 || isShellDelim(after[0]) {
			return true
		}
	}
	return false
}

func isShellDelim(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == ';' || b == '|' || b == '&'
}

// splitReadOnlySegments 按 |、&&、||、;、换行拆分顶层命令段。
func splitReadOnlySegments(input string) []string {
	var segments []string
	var current strings.Builder
	runes := []rune(input)
	inSingle := false
	inDouble := false
	escaped := false

	for i := 0; i < len(runes); i++ {
		c := runes[i]
		if escaped {
			current.WriteRune(c)
			escaped = false
			continue
		}
		if c == '\\' && !inSingle {
			escaped = true
			current.WriteRune(c)
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			current.WriteRune(c)
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			current.WriteRune(c)
			continue
		}
		if !inSingle && !inDouble {
			if c == '|' || c == ';' || c == '\n' {
				if s := strings.TrimSpace(current.String()); s != "" {
					segments = append(segments, s)
				}
				current.Reset()
				if c == '|' && i+1 < len(runes) && runes[i+1] == '|' {
					i++
				}
				continue
			}
			if c == '&' && i+1 < len(runes) && runes[i+1] == '&' {
				if s := strings.TrimSpace(current.String()); s != "" {
					segments = append(segments, s)
				}
				current.Reset()
				i++
				continue
			}
		}
		current.WriteRune(c)
	}
	if s := strings.TrimSpace(current.String()); s != "" {
		segments = append(segments, s)
	}
	return segments
}

func (e *Engine) checkReadOnlySegment(segment string) error {
	tokens := tokenize(segment)
	// 过滤掉已放行的 2>&1 / 2>/dev/null 尾部 token
	tokens = stripAllowedRedirTokens(tokens)
	if len(tokens) == 0 {
		return nil
	}

	idx := 0
	for idx < len(tokens) && isEnvAssignment(tokens[idx]) {
		if err := checkSafeReadOnlyEnvAssignment(tokens[idx]); err != nil {
			return err
		}
		idx++
	}
	if idx >= len(tokens) {
		// 允许安全的临时局部变量赋值行（例如 MYGO=/path/to/pkg 后接 grep ... "$MYGO/..."）
		return nil
	}

	cmd := baseName(tokens[idx])
	cmdLower := strings.ToLower(cmd)
	args := tokens[idx+1:]

	// 自定义黑名单优先级高于任何白名单
	if e != nil && e.extraBlockedCommands[cmdLower] {
		return fmt.Errorf("自定义安全策略禁止执行命令: %s", cmd)
	}

	// 纯只读内置白名单
	if pureReadOnlyCommands[cmd] {
		return nil
	}

	// 用户在 policy.json 中追加的自定义只读白名单（支持单命令如 "tokei"，也支持多级子命令前缀如 "go test"、"npm run lint"）
	if e != nil {
		if e.extraReadOnlyCommands[cmdLower] {
			return nil
		}
		if e.matchesExtraReadOnlyPrefix(cmdLower, args) {
			return nil
		}
	}

	// 仅允许查版本的工具
	if versionOnlyCommands[cmd] {
		return checkVersionOnly(cmd, args)
	}

	// 需要参数级校验的常用命令
	switch cmd {
	case "git":
		return checkReadOnlyGit(args)
	case "find":
		return checkReadOnlyFind(args)
	case "fd":
		return checkReadOnlyFD(args)
	case "sort":
		return checkReadOnlySort(args)
	case "yq":
		return checkReadOnlyYQ(args)
	case "env":
		if len(args) == 0 {
			return nil
		}
		return fmt.Errorf("只读模式下 env 仅允许无参数查看环境变量")
	case "sysctl":
		return checkReadOnlySysctl(args)
	case "defaults":
		return checkReadOnlySubcommand(cmd, args, map[string]bool{
			"read": true, "read-type": true, "domains": true, "find": true,
		})
	case "plutil":
		return checkReadOnlyPlutil(args)
	case "diskutil":
		return checkReadOnlyDiskutil(args)
	case "codesign":
		return checkReadOnlyCodesign(args)
	case "lipo":
		return checkReadOnlyLipo(args)
	case "xcode-select":
		return checkReadOnlyXcodeSelect(args)
	case "go":
		return checkReadOnlyGo(args)
	case "cargo":
		return checkReadOnlySubcommand(cmd, args, map[string]bool{
			"version": true, "--version": true, "-V": true,
			"metadata": true, "tree": true, "pkgid": true, "locate-project": true,
		})
	case "npm", "pnpm", "yarn":
		return checkReadOnlyNodePM(cmd, args)
	case "brew":
		return checkReadOnlyBrew(args)
	case "docker":
		return checkReadOnlyDocker(args)
	case "gh":
		return checkReadOnlyGH(args)
	case "adb":
		return checkReadOnlySubcommand(cmd, args, map[string]bool{
			"devices": true, "version": true, "get-state": true, "get-serialno": true,
		})
	}

	return fmt.Errorf("命令 %q 不在只读白名单中（如需执行请改用 run_command，或在 ~/.config/my-mcp/policy.json 的 extra_readonly_commands 中添加）", cmd)
}

func stripAllowedRedirTokens(tokens []string) []string {
	out := make([]string, 0, len(tokens))
	for i := 0; i < len(tokens); i++ {
		t := tokens[i]
		if t == "2>&1" || t == "2>/dev/null" {
			continue
		}
		if t == "2>" && i+1 < len(tokens) && tokens[i+1] == "/dev/null" {
			i++
			continue
		}
		out = append(out, t)
	}
	return out
}

func checkVersionOnly(cmd string, args []string) error {
	if len(args) == 1 {
		switch args[0] {
		case "--version", "-version", "-v", "-V", "version":
			return nil
		}
	}
	return fmt.Errorf("只读模式下 %s 仅允许查询版本号（如 %s --version）", cmd, cmd)
}

func checkReadOnlySubcommand(cmd string, args []string, allowed map[string]bool) error {
	if len(args) == 0 {
		return fmt.Errorf("只读模式下 %s 需要指定只读子命令", cmd)
	}
	if allowed[args[0]] {
		return nil
	}
	return fmt.Errorf("只读模式不允许执行 %s %s", cmd, args[0])
}

func checkReadOnlyGit(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("git 需要指定只读子命令")
	}

	// 解析 git 全局选项，严格禁止 -c / --config-env（可能通过 alias 或 fsmonitor 执行任意命令）
	i := 0
	for i < len(args) {
		a := args[i]
		if a == "--version" || a == "-v" || a == "--help" || a == "-h" {
			return nil
		}
		if a == "-C" || a == "--git-dir" || a == "--work-tree" || a == "--namespace" {
			i += 2
			continue
		}
		if strings.HasPrefix(a, "--git-dir=") || strings.HasPrefix(a, "--work-tree=") ||
			a == "--no-pager" || a == "-P" || a == "--bare" || a == "--literal-pathspecs" || a == "--no-optional-locks" {
			i++
			continue
		}
		if a == "-c" || strings.HasPrefix(a, "-c") || strings.HasPrefix(a, "--config-env") {
			return fmt.Errorf("只读模式禁止使用 git -c 覆盖配置")
		}
		if strings.HasPrefix(a, "-") {
			return fmt.Errorf("只读模式不支持 git 全局选项: %s", a)
		}
		break
	}
	if i >= len(args) {
		return fmt.Errorf("git 缺少子命令")
	}

	sub := args[i]
	subArgs := args[i+1:]

	switch sub {
	case "status", "log", "diff", "show", "rev-parse", "rev-list",
		"ls-files", "ls-tree", "cat-file", "describe", "shortlog",
		"blame", "grep", "merge-base", "check-ignore", "for-each-ref",
		"name-rev", "count-objects", "version", "help":
		return nil

	case "branch":
		for _, a := range subArgs {
			switch a {
			case "-d", "-D", "--delete", "-m", "-M", "--move", "-c", "-C", "--copy",
				"-f", "--force", "-u", "--set-upstream-to", "--unset-upstream", "--edit-description":
				return fmt.Errorf("只读模式禁止修改或删除分支: git branch %s", a)
			}
			if strings.HasPrefix(a, "--set-upstream-to=") {
				return fmt.Errorf("只读模式禁止修改分支上游配置")
			}
			// 裸位置参数（不带 --list/-l/--contains/--merged/--no-merged）会创建新分支
			if !strings.HasPrefix(a, "-") {
				if !hasAnyFlag(subArgs, "-l", "--list", "--contains", "--no-contains", "--merged", "--no-merged", "--points-at") {
					return fmt.Errorf("只读模式禁止使用 git branch 创建分支（查询请加 --list）")
				}
			}
		}
		return nil

	case "tag":
		if len(subArgs) == 0 {
			return nil
		}
		for _, a := range subArgs {
			switch a {
			case "-d", "--delete", "-a", "--annotate", "-s", "--sign", "-u", "-f", "--force", "-m", "-F":
				return fmt.Errorf("只读模式禁止创建或删除标签: git tag %s", a)
			}
		}
		if !hasAnyFlag(subArgs, "-l", "--list", "-v", "--verify", "--contains", "--no-contains", "--merged", "--no-merged", "--points-at") {
			return fmt.Errorf("只读模式禁止创建标签（查看标签请使用 git tag 或 git tag -l）")
		}
		return nil

	case "remote":
		if len(subArgs) == 0 || subArgs[0] == "-v" || subArgs[0] == "--verbose" || subArgs[0] == "show" || subArgs[0] == "get-url" {
			return nil
		}
		return fmt.Errorf("只读模式仅允许查看远程仓库: git remote %s", subArgs[0])

	case "config":
		if hasAnyFlag(subArgs, "-l", "--list", "--get", "--get-all", "--get-regexp") {
			return nil
		}
		return fmt.Errorf("只读模式仅允许查询 git config（请加 --list 或 --get）")

	case "stash":
		if len(subArgs) > 0 && (subArgs[0] == "list" || subArgs[0] == "show") {
			return nil
		}
		return fmt.Errorf("只读模式仅允许 git stash list / show")

	case "reflog":
		if len(subArgs) == 0 || subArgs[0] == "show" || strings.HasPrefix(subArgs[0], "-") {
			return nil
		}
		return fmt.Errorf("只读模式仅允许查看 git reflog")

	case "worktree":
		if len(subArgs) > 0 && subArgs[0] == "list" {
			return nil
		}
		return fmt.Errorf("只读模式仅允许 git worktree list")

	case "submodule":
		if len(subArgs) == 0 || subArgs[0] == "status" {
			return nil
		}
		return fmt.Errorf("只读模式仅允许 git submodule status")
	}

	return fmt.Errorf("只读模式不允许执行 git %s", sub)
}

func checkReadOnlyFind(args []string) error {
	blocked := map[string]bool{
		"-delete": true, "-exec": true, "-execdir": true,
		"-ok": true, "-okdir": true, "-fls": true,
		"-fprint": true, "-fprint0": true, "-fprintf": true,
	}
	for _, a := range args {
		if blocked[a] {
			return fmt.Errorf("只读模式禁止在 find 中使用 %s", a)
		}
	}
	return nil
}

func checkReadOnlyFD(args []string) error {
	for _, a := range args {
		if a == "-x" || a == "--exec" || a == "-X" || a == "--exec-batch" ||
			strings.HasPrefix(a, "--exec=") || strings.HasPrefix(a, "--exec-batch=") {
			return fmt.Errorf("只读模式禁止在 fd 中使用命令执行选项 %s", a)
		}
	}
	return nil
}

func checkReadOnlySort(args []string) error {
	for _, a := range args {
		if a == "-o" || a == "--output" || strings.HasPrefix(a, "--output=") ||
			(strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a, "o")) {
			return fmt.Errorf("只读模式禁止在 sort 中使用输出文件选项 %s", a)
		}
	}
	return nil
}

func checkReadOnlyYQ(args []string) error {
	for _, a := range args {
		if a == "-i" || a == "--inplace" || strings.HasPrefix(a, "--inplace=") {
			return fmt.Errorf("只读模式禁止在 yq 中使用原地修改选项 %s", a)
		}
	}
	return nil
}

func checkReadOnlySysctl(args []string) error {
	for _, a := range args {
		if a == "-w" || strings.Contains(a, "=") {
			return fmt.Errorf("只读模式禁止使用 sysctl 修改内核参数")
		}
	}
	return nil
}

func checkReadOnlyPlutil(args []string) error {
	if len(args) > 0 && (args[0] == "-p" || args[0] == "-lint") {
		return nil
	}
	return fmt.Errorf("只读模式下 plutil 仅允许 -p 或 -lint")
}

func checkReadOnlyDiskutil(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("diskutil 需要指定只读子命令")
	}
	switch strings.ToLower(args[0]) {
	case "list", "info":
		return nil
	case "apfs":
		if len(args) > 1 && strings.ToLower(args[1]) == "list" {
			return nil
		}
	}
	return fmt.Errorf("只读模式下 diskutil 仅允许 list / info / apfs list")
}

func checkReadOnlyCodesign(args []string) error {
	hasReadFlag := false
	for _, a := range args {
		if a == "-s" || a == "--sign" || strings.HasPrefix(a, "--sign=") || a == "--remove-signature" {
			return fmt.Errorf("只读模式禁止使用 codesign 签名或移除签名")
		}
		if a == "--display" || a == "--verify" {
			hasReadFlag = true
			continue
		}
		if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") {
			if strings.Contains(a, "s") {
				return fmt.Errorf("只读模式禁止使用 codesign 签名选项 %s", a)
			}
			if strings.ContainsAny(a, "dv") {
				hasReadFlag = true
			}
		}
	}
	if hasReadFlag {
		return nil
	}
	return fmt.Errorf("只读模式下 codesign 仅允许 -d/--display 或 -v/--verify")
}

func checkReadOnlyLipo(args []string) error {
	if hasAnyFlag(args, "-info", "-archs", "-detailed_info") {
		return nil
	}
	return fmt.Errorf("只读模式下 lipo 仅允许 -info / -archs / -detailed_info")
}

func checkReadOnlyXcodeSelect(args []string) error {
	if len(args) == 1 && (args[0] == "-p" || args[0] == "--print-path" || args[0] == "-v" || args[0] == "--version") {
		return nil
	}
	return fmt.Errorf("只读模式下 xcode-select 仅允许 -p / --version")
}

func checkReadOnlyGo(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("go 需要指定只读子命令")
	}
	switch args[0] {
	case "version", "env", "list", "doc", "vet":
		if args[0] == "env" && hasAnyFlag(args[1:], "-w", "-u") {
			return fmt.Errorf("只读模式禁止使用 go env -w/-u 修改配置")
		}
		return nil
	case "mod":
		if len(args) > 1 && (args[1] == "graph" || args[1] == "why" || args[1] == "verify") {
			return nil
		}
		return fmt.Errorf("只读模式下 go mod 仅允许 graph / why / verify")
	}
	return fmt.Errorf("只读模式不允许执行 go %s", args[0])
}

func checkReadOnlyNodePM(cmd string, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("%s 需要指定只读子命令", cmd)
	}
	switch args[0] {
	case "--version", "-v", "ls", "list", "outdated", "why", "info", "view", "root", "prefix":
		return nil
	case "config":
		if len(args) > 1 && (args[1] == "list" || args[1] == "get") {
			return nil
		}
	}
	return fmt.Errorf("只读模式不允许执行 %s %s", cmd, args[0])
}

func checkReadOnlyBrew(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("brew 需要指定只读子命令")
	}
	switch args[0] {
	case "--version", "-v", "list", "ls", "info", "search", "outdated", "deps", "uses", "leaves", "config", "--prefix", "--cellar", "--repository":
		return nil
	case "services":
		if len(args) > 1 && (args[1] == "list" || args[1] == "info") {
			return nil
		}
	}
	return fmt.Errorf("只读模式不允许执行 brew %s", args[0])
}

func checkReadOnlyDocker(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("docker 需要指定只读子命令")
	}
	switch args[0] {
	case "ps", "images", "info", "version", "--version", "inspect", "logs":
		return nil
	case "network", "volume":
		if len(args) > 1 && (args[1] == "ls" || args[1] == "inspect") {
			return nil
		}
	case "compose":
		if len(args) > 1 && (args[1] == "ps" || args[1] == "config" || args[1] == "logs" || args[1] == "images") {
			return nil
		}
	}
	return fmt.Errorf("只读模式不允许执行 docker %s", args[0])
}

func checkReadOnlyGH(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("gh 需要指定只读子命令")
	}
	switch args[0] {
	case "--version", "version", "status":
		return nil
	case "auth":
		if len(args) > 1 && args[1] == "status" {
			return nil
		}
	case "repo", "issue", "release", "run", "workflow":
		if len(args) > 1 && (args[1] == "list" || args[1] == "view") {
			return nil
		}
	case "pr":
		if len(args) > 1 && (args[1] == "list" || args[1] == "view" || args[1] == "status" || args[1] == "diff" || args[1] == "checks") {
			return nil
		}
	}
	return fmt.Errorf("只读模式不允许执行 gh %s", args[0])
}

func checkSafeReadOnlyEnvAssignment(token string) error {
	key, _, ok := strings.Cut(token, "=")
	if !ok {
		return nil
	}
	upper := strings.ToUpper(key)
	switch upper {
	case "PATH", "IFS", "HOME", "ZDOTDIR", "ENV", "BASH_ENV", "FPATH", "CDPATH", "PROMPT_COMMAND", "SHELL":
		return fmt.Errorf("只读模式禁止覆盖敏感环境变量: %s", key)
	}
	if strings.HasPrefix(upper, "LD_") || strings.HasPrefix(upper, "DYLD_") || strings.HasPrefix(upper, "GIT_") {
		return fmt.Errorf("只读模式禁止覆盖敏感环境变量: %s", key)
	}
	return nil
}

func (e *Engine) matchesExtraReadOnlyPrefix(cmdLower string, args []string) bool {
	for _, prefix := range e.extraReadOnlyPrefixes {
		if len(prefix) < 2 || prefix[0] != cmdLower {
			continue
		}
		if len(args) < len(prefix)-1 {
			continue
		}
		matched := true
		for i := 1; i < len(prefix); i++ {
			if strings.ToLower(args[i-1]) != prefix[i] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func hasAnyFlag(args []string, flags ...string) bool {
	for _, a := range args {
		for _, f := range flags {
			if a == f {
				return true
			}
		}
	}
	return false
}
