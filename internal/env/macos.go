package env

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const probeTimeout = 8 * time.Second

var (
	envMu     sync.RWMutex
	envLoaded bool
	cachedEnv []string
)

// Prewarm 在后台异步预热本机登录 Shell 环境变量，避免首次调用工具时等待。
func Prewarm() {
	go func() {
		_ = GetEnv()
	}()
}

// GetEnv 返回合并后的本机完整环境变量副本，供 exec.Cmd.Env 使用。
func GetEnv() []string {
	envMu.RLock()
	if envLoaded {
		out := make([]string, len(cachedEnv))
		copy(out, cachedEnv)
		envMu.RUnlock()
		return out
	}
	envMu.RUnlock()

	resolved, _ := resolveLoginEnv()

	envMu.Lock()
	if !envLoaded {
		cachedEnv = resolved
		envLoaded = true
	}
	out := make([]string, len(cachedEnv))
	copy(out, cachedEnv)
	envMu.Unlock()
	return out
}

// Reload 强制重新探测本机登录 Shell 环境变量并刷新缓存，无需重启 MCP 服务。
func Reload() (count int, pathVal string, probeErr error) {
	resolved, err := resolveLoginEnv()

	envMu.Lock()
	cachedEnv = resolved
	envLoaded = true
	envMu.Unlock()

	for _, kv := range resolved {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			pathVal = v
			break
		}
	}
	return len(resolved), pathVal, err
}

// ExpandWorkingDir 解析并校验工作目录，支持 ~ 与 ~/ 前缀，并修正 GUI 默认 / 目录。
func ExpandWorkingDir(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	var target string

	switch {
	case trimmed == "":
		cwd, err := os.Getwd()
		if err == nil && cwd != "/" {
			target = cwd
		} else if home, herr := os.UserHomeDir(); herr == nil && home != "" {
			target = home
		} else {
			target = "/tmp"
		}
	case trimmed == "~":
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", fmt.Errorf("无法解析用户主目录 (~)")
		}
		target = home
	case strings.HasPrefix(trimmed, "~/"):
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", fmt.Errorf("无法解析用户主目录 (~)")
		}
		target = filepath.Join(home, trimmed[2:])
	default:
		target = trimmed
	}

	absPath, err := filepath.Abs(target)
	if err != nil {
		return "", fmt.Errorf("无法解析工作目录路径 %q: %w", raw, err)
	}
	absPath = filepath.Clean(absPath)

	info, err := os.Stat(absPath)
	if err != nil {
		return "", fmt.Errorf("指定的工作目录不存在或无权访问: %s", absPath)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("指定的工作路径不是目录: %s", absPath)
	}
	return absPath, nil
}

func resolveLoginEnv() ([]string, error) {
	envMap := make(map[string]string)

	// 1. 先加载当前进程已有环境
	for _, entry := range os.Environ() {
		if k, v, ok := strings.Cut(entry, "="); ok {
			envMap[k] = v
		}
	}

	// 2. 通过登录交互式 zsh 提取完整用户环境（含代理、GOPATH、JAVA_HOME、SSH_AUTH_SOCK 等）
	probed, probeErr := probeZshEnv()
	if probeErr != nil {
		fmt.Fprintf(os.Stderr, "[my-mcp] warning: zsh env probe failed (%v), using fallback PATH\n", probeErr)
	} else {
		skipKeys := map[string]bool{
			"PWD":    true,
			"OLDPWD": true,
			"SHLVL":  true,
			"_":      true,
		}
		for k, v := range probed {
			if skipKeys[k] || k == "" {
				continue
			}
			envMap[k] = v
		}
	}

	// 3. 合并并兜底补全 macOS 常见工具链 PATH
	envMap["PATH"] = mergeFallbackPaths(envMap["PATH"])

	if _, ok := envMap["LANG"]; !ok {
		envMap["LANG"] = "en_US.UTF-8"
	}
	envMap["TERM"] = "dumb"

	result := make([]string, 0, len(envMap))
	for k, v := range envMap {
		result = append(result, k+"="+v)
	}
	return result, probeErr
}

func probeZshEnv() (map[string]string, error) {
	const startMarker = "__MY_MCP_ENV_START__"
	const endMarker = "__MY_MCP_ENV_END__"

	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()

	script := fmt.Sprintf("printf '%s'; /usr/bin/env -0; printf '%s'", startMarker, endMarker)
	cmd := exec.Command("/bin/zsh", "-lic", script)
	cmd.Stdin = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = nil

	if err := cmd.Start(); err != nil {
		return nil, err
	}

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	select {
	case err := <-done:
		if err != nil {
			return nil, err
		}
	case <-ctx.Done():
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		<-done
		return nil, fmt.Errorf("timeout after %s", probeTimeout)
	}

	raw := stdout.Bytes()
	startIdx := bytes.Index(raw, []byte(startMarker))
	if startIdx < 0 {
		return nil, fmt.Errorf("missing start marker")
	}
	raw = raw[startIdx+len(startMarker):]
	endIdx := bytes.Index(raw, []byte(endMarker))
	if endIdx < 0 {
		return nil, fmt.Errorf("missing end marker")
	}
	raw = raw[:endIdx]

	parsed := make(map[string]string)
	for _, item := range bytes.Split(raw, []byte{0}) {
		if len(item) == 0 {
			continue
		}
		idx := bytes.IndexByte(item, '=')
		if idx <= 0 {
			continue
		}
		parsed[string(item[:idx])] = string(item[idx+1:])
	}
	return parsed, nil
}

func mergeFallbackPaths(current string) string {
	seen := make(map[string]bool)
	var parts []string

	add := func(p string) {
		p = strings.TrimSpace(p)
		if p != "" && !seen[p] {
			seen[p] = true
			parts = append(parts, p)
		}
	}

	for _, p := range strings.Split(current, ":") {
		add(p)
	}

	var fallbacks []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		fallbacks = append(fallbacks,
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, "go", "bin"),
			filepath.Join(home, ".cargo", "bin"),
			filepath.Join(home, ".orbstack", "bin"),
		)
	}
	fallbacks = append(fallbacks,
		"/opt/homebrew/bin",
		"/opt/homebrew/sbin",
		"/usr/local/go/bin",
		"/usr/local/bin",
		"/usr/local/sbin",
		"/usr/bin",
		"/bin",
		"/usr/sbin",
		"/sbin",
	)

	for _, fb := range fallbacks {
		if info, err := os.Stat(fb); err == nil && info.IsDir() {
			add(fb)
		}
	}
	return strings.Join(parts, ":")
}
