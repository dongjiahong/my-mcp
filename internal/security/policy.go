package security

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

type rawRule struct {
	re     *regexp.Regexp
	reason string
}

var rawPatterns = []rawRule{
	{
		re:     regexp.MustCompile(`:\s*\(\s*\)\s*\{\s*:\s*\|\s*:\s*&\s*\}\s*;?\s*:`),
		reason: "检测到疑似 Fork 炸弹",
	},
	{
		re:     regexp.MustCompile(`(?i)osascript\b.*administrator\s+privileges`),
		reason: "禁止通过 osascript 请求管理员提权",
	},
	{
		re:     regexp.MustCompile(`>\s*/dev/r?disk\d*`),
		reason: "禁止直接向原始磁盘设备写入数据",
	},
	{
		re:     regexp.MustCompile(`(?i)\bdd\b[^\n;|]*\bof=/dev/`),
		reason: "禁止使用 dd 写入 /dev 设备",
	},
	{
		re:     regexp.MustCompile(`(?i)\bfind\s+(/\s+|~\s+|\$HOME\b)[^\n;|]*\s-(delete|exec\s+rm)\b`),
		reason: "禁止从根目录或主目录执行批量删除",
	},
	{
		re:     regexp.MustCompile(`>{1,2}\s*(?:~|\$HOME|\$\{HOME\}|/Users/[^/\s]+)/(?:\.zshrc|\.zprofile|\.zshenv|\.bashrc|\.bash_profile|\.profile|\.ssh/authorized_keys|\.ssh/config)\b`),
		reason: "禁止直接通过重定向覆写敏感 Shell 或 SSH 配置文件",
	},
	{
		re:     regexp.MustCompile(`>{1,2}\s*/etc/`),
		reason: "禁止直接通过重定向写入 /etc 系统配置目录",
	},
}

// ValidateWorkingDir 使用默认策略引擎校验工作目录。
func ValidateWorkingDir(absDir string) error {
	return NewEngineFromEnv().ValidateWorkingDir(absDir)
}

// ValidateWorkingDir 校验工作目录是否在白名单范围内（未配置白名单时放行）。
func (e *Engine) ValidateWorkingDir(absDir string) error {
	if e == nil || len(e.allowedDirs) == 0 {
		return nil
	}

	resolvedDir := resolvePathBestEffort(absDir)
	for _, allowedResolved := range e.allowedDirs {
		if resolvedDir == allowedResolved || strings.HasPrefix(resolvedDir, allowedResolved+string(filepath.Separator)) {
			return nil
		}
	}
	return fmt.Errorf("工作目录 %s 不在允许的白名单范围内", absDir)
}

func resolvePathBestEffort(p string) string {
	cleaned := filepath.Clean(p)
	if evaluated, err := filepath.EvalSymlinks(cleaned); err == nil {
		return filepath.Clean(evaluated)
	}
	// 若目标尚不存在，向上寻找最近存在的祖先目录解析软链接（解决 macOS /var -> /private/var）
	cur := cleaned
	var suffix []string
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return cleaned
		}
		suffix = append([]string{filepath.Base(cur)}, suffix...)
		cur = parent
		if evaluated, err := filepath.EvalSymlinks(cur); err == nil {
			parts := append([]string{filepath.Clean(evaluated)}, suffix...)
			return filepath.Join(parts...)
		}
	}
}

// ValidateCommand 使用内置规则检查高危破坏性命令。
func ValidateCommand(command string) error {
	return (&Engine{}).ValidateCommand(command)
}

// ValidateCommand 使用内置规则与自定义策略检查高危命令。
func (e *Engine) ValidateCommand(command string) error {
	return e.validateCommandDepth(command, 0)
}

func (e *Engine) validateCommandDepth(command string, depth int) error {
	if depth > 5 {
		return fmt.Errorf("命令嵌套层级过深，已拒绝执行")
	}
	trimmed := strings.TrimSpace(command)
	if trimmed == "" {
		return fmt.Errorf("命令不能为空")
	}

	for _, rule := range rawPatterns {
		if rule.re.MatchString(trimmed) {
			return fmt.Errorf("%s", rule.reason)
		}
	}
	if e != nil {
		for _, rule := range e.extraBlockedPatterns {
			if rule.re.MatchString(trimmed) {
				return fmt.Errorf("%s", rule.reason)
			}
		}
	}

	for _, seg := range splitShellSegments(trimmed) {
		if err := e.checkSegment(seg, depth); err != nil {
			return err
		}
	}
	return nil
}

func splitShellSegments(input string) []string {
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
		if !inSingle && c == '$' && i+1 < len(runes) && runes[i+1] == '(' {
			i += 2
			sub, nextIdx := collectBalanced(runes, i, '(', ')')
			i = nextIdx
			if strings.TrimSpace(sub) != "" {
				segments = append(segments, splitShellSegments(sub)...)
			}
			continue
		}
		if !inSingle && c == '`' {
			i++
			var sub strings.Builder
			for ; i < len(runes); i++ {
				if runes[i] == '\\' && i+1 < len(runes) {
					i++
					sub.WriteRune(runes[i])
					continue
				}
				if runes[i] == '`' {
					break
				}
				sub.WriteRune(runes[i])
			}
			if strings.TrimSpace(sub.String()) != "" {
				segments = append(segments, splitShellSegments(sub.String())...)
			}
			continue
		}
		if !inSingle && !inDouble {
			if c == ';' || c == '|' || c == '&' || c == '\n' || c == '(' || c == ')' {
				if s := strings.TrimSpace(current.String()); s != "" {
					segments = append(segments, s)
				}
				current.Reset()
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

func collectBalanced(runes []rune, start int, open, closeCh rune) (string, int) {
	var out strings.Builder
	depth := 1
	inSingle := false
	inDouble := false
	escaped := false

	i := start
	for ; i < len(runes); i++ {
		c := runes[i]
		if escaped {
			out.WriteRune(c)
			escaped = false
			continue
		}
		if c == '\\' && !inSingle {
			escaped = true
			out.WriteRune(c)
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			out.WriteRune(c)
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			out.WriteRune(c)
			continue
		}
		if !inSingle && !inDouble {
			if c == open {
				depth++
			} else if c == closeCh {
				depth--
				if depth == 0 {
					return out.String(), i
				}
			}
		}
		out.WriteRune(c)
	}
	return out.String(), i
}

func tokenize(segment string) []string {
	var tokens []string
	var current strings.Builder
	inSingle := false
	inDouble := false
	escaped := false

	for _, c := range segment {
		if escaped {
			current.WriteRune(c)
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
		if (c == ' ' || c == '\t' || c == '\r' || c == '\n') && !inSingle && !inDouble {
			if current.Len() > 0 {
				tokens = append(tokens, current.String())
				current.Reset()
			}
			continue
		}
		current.WriteRune(c)
	}
	if current.Len() > 0 {
		tokens = append(tokens, current.String())
	}
	return tokens
}

func (e *Engine) checkSegment(segment string, depth int) error {
	tokens := tokenize(segment)
	if len(tokens) == 0 {
		return nil
	}

	idx := 0
	for idx < len(tokens) {
		t := tokens[idx]
		if isEnvAssignment(t) {
			idx++
			continue
		}
		base := baseName(t)
		switch base {
		case "command", "builtin", "exec", "nohup", "env", "nice", "time", "xargs":
			idx++
			for idx < len(tokens) && strings.HasPrefix(tokens[idx], "-") && base != "xargs" {
				idx++
			}
			continue
		}
		break
	}
	if idx >= len(tokens) {
		return nil
	}

	cmd := baseName(tokens[idx])
	args := tokens[idx+1:]

	if e != nil && e.extraBlockedCommands[strings.ToLower(cmd)] {
		return fmt.Errorf("自定义安全策略禁止执行命令: %s", cmd)
	}

	switch cmd {
	case "sudo", "su", "doas", "pkexec", "visudo":
		return fmt.Errorf("禁止执行提权命令: %s", cmd)
	case "shutdown", "reboot", "halt", "poweroff", "csrutil", "fdisk", "pdisk":
		return fmt.Errorf("禁止执行高危系统/磁盘命令: %s", cmd)
	}

	if strings.HasPrefix(cmd, "mkfs") || strings.HasPrefix(cmd, "newfs") {
		return fmt.Errorf("禁止执行磁盘格式化命令: %s", cmd)
	}

	if cmd == "diskutil" {
		if err := checkDiskutil(args); err != nil {
			return err
		}
	}

	if cmd == "spctl" {
		for _, a := range args {
			if strings.Contains(strings.ToLower(a), "disable") {
				return fmt.Errorf("禁止关闭 Gatekeeper 安全策略 (spctl)")
			}
		}
	}

	if cmd == "nvram" {
		for _, a := range args {
			if a != "-p" && a != "-xp" {
				return fmt.Errorf("禁止修改 NVRAM 启动参数（仅允许 nvram -p 查看）")
			}
		}
	}

	if cmd == "eval" && len(args) > 0 {
		return e.validateCommandDepth(strings.Join(args, " "), depth+1)
	}

	switch cmd {
	case "sh", "bash", "zsh", "dash", "ksh":
		for i, a := range args {
			if (a == "-c" || (strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.HasSuffix(a, "c"))) &&
				i+1 < len(args) {
				if err := e.validateCommandDepth(args[i+1], depth+1); err != nil {
					return err
				}
			}
		}
	}

	if cmd == "rm" {
		return checkRM(args)
	}
	if cmd == "chmod" || cmd == "chown" || cmd == "chgrp" {
		return checkChmodChown(cmd, args)
	}
	return nil
}

func checkDiskutil(args []string) error {
	joined := strings.ToLower(strings.Join(args, " "))
	dangerous := []string{
		"erasedisk", "erasevolume", "eraseoptical", "reformat",
		"partitiondisk", "zerodisk", "randomdisk", "secureerase",
		"deletecontainer", "deletevolume", "erase", "raiddelete", "destroy",
	}
	for _, kw := range dangerous {
		if strings.Contains(joined, kw) {
			return fmt.Errorf("禁止执行破坏性磁盘操作: diskutil %s", kw)
		}
	}
	return nil
}

func checkRM(args []string) error {
	hasRecursive := false
	afterDoubleDash := false
	var targets []string

	for _, arg := range args {
		if afterDoubleDash {
			targets = append(targets, arg)
			continue
		}
		if arg == "--" {
			afterDoubleDash = true
			continue
		}
		if arg == "--no-preserve-root" {
			return fmt.Errorf("禁止使用 rm --no-preserve-root")
		}
		if arg == "--recursive" {
			hasRecursive = true
			continue
		}
		if strings.HasPrefix(arg, "-") && len(arg) > 1 && !strings.HasPrefix(arg, "--") {
			if strings.ContainsAny(arg, "rR") {
				hasRecursive = true
			}
			continue
		}
		if strings.HasPrefix(arg, "--") {
			continue
		}
		targets = append(targets, arg)
	}

	for _, rawTarget := range targets {
		if isCriticalPath(rawTarget, hasRecursive) {
			return fmt.Errorf("禁止删除受保护的关键路径: %s", rawTarget)
		}
	}
	return nil
}

func checkChmodChown(cmd string, args []string) error {
	recursive := false
	for _, a := range args {
		if a == "-R" || a == "--recursive" || (strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a, "R")) {
			recursive = true
			break
		}
	}
	if !recursive {
		return nil
	}
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			continue
		}
		if isCriticalPath(a, true) {
			return fmt.Errorf("禁止对关键系统或主目录递归执行 %s: %s", cmd, a)
		}
	}
	return nil
}

func isCriticalPath(raw string, recursive bool) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}

	stripped := strings.TrimRight(strings.TrimRight(trimmed, "*"), "/")
	norm := stripped
	if stripped == "" && strings.HasPrefix(trimmed, "/") {
		norm = "/"
	} else if stripped == "" {
		norm = trimmed
	}

	switch norm {
	case "/", "*", "~", "$HOME", "${HOME}", "$USER":
		return true
	}
	if trimmed == "~/*" || trimmed == "$HOME/*" || trimmed == "${HOME}/*" {
		return true
	}

	if recursive {
		allDots := true
		for _, p := range strings.Split(norm, "/") {
			if p != "." && p != ".." {
				allDots = false
				break
			}
		}
		if allDots {
			return true
		}
	}

	// 对绝对路径做 filepath.Clean 规范化，防止 /Users/alice/tmp/../.. 这类路径穿越
	if strings.HasPrefix(norm, "/") {
		cleaned := filepath.Clean(norm)
		if cleaned == "/" {
			return true
		}
		parts := strings.Split(strings.TrimPrefix(cleaned, "/"), "/")
		if len(parts) == 0 || parts[0] == "" {
			return true
		}
		top := parts[0]
		protectedRoots := map[string]bool{
			"System": true, "Library": true, "Applications": true,
			"bin": true, "sbin": true, "usr": true, "etc": true,
			"var": true, "private": true, "dev": true, "cores": true, "opt": true,
		}
		if len(parts) == 1 && protectedRoots[top] {
			return true
		}
		if top == "System" {
			return true
		}
		if (top == "Users" || top == "Volumes") && len(parts) <= 2 {
			return true
		}
	}
	return false
}

func isEnvAssignment(token string) bool {
	k, _, ok := strings.Cut(token, "=")
	if !ok || k == "" {
		return false
	}
	for i, c := range k {
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if c != '_' && !(i == 0 && isAlpha) && !(i > 0 && (isAlpha || isDigit)) {
			return false
		}
	}
	return true
}

func baseName(path string) string {
	idx := strings.LastIndexByte(path, '/')
	if idx < 0 {
		return path
	}
	return path[idx+1:]
}
