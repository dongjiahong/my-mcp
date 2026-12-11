package security

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type CustomPatternConfig struct {
	Pattern string `json:"pattern"`
	Reason  string `json:"reason"`
}

type PolicyConfig struct {
	AllowedDirs           []string              `json:"allowed_dirs"`
	ExtraBlockedCommands  []string              `json:"extra_blocked_commands"`
	ExtraBlockedPatterns  []CustomPatternConfig `json:"extra_blocked_patterns"`
	ExtraReadOnlyCommands []string              `json:"extra_readonly_commands"`
}

// Engine 封装内置安全规则与可选的自定义策略配置。
type Engine struct {
	allowedDirs           []string
	extraBlockedCommands  map[string]bool
	extraBlockedPatterns  []rawRule
	extraReadOnlyCommands map[string]bool
	extraReadOnlyPrefixes [][]string
}

// NewEngineFromEnv 读取 MY_MCP_ALLOWED_DIRS 与可选策略文件（MY_MCP_POLICY_FILE 或 ~/.config/my-mcp/policy.json）。
func NewEngineFromEnv() *Engine {
	var cfg PolicyConfig

	policyPath := strings.TrimSpace(os.Getenv("MY_MCP_POLICY_FILE"))
	explicit := policyPath != ""
	if policyPath == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			policyPath = filepath.Join(home, ".config", "my-mcp", "policy.json")
		}
	} else if strings.HasPrefix(policyPath, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			policyPath = filepath.Join(home, policyPath[2:])
		}
	}

	if policyPath != "" {
		raw, err := os.ReadFile(policyPath)
		if err == nil {
			if jerr := json.Unmarshal(raw, &cfg); jerr != nil {
				fmt.Fprintf(os.Stderr, "[my-mcp] warning: failed to parse policy file %s: %v\n", policyPath, jerr)
			}
		} else if explicit {
			fmt.Fprintf(os.Stderr, "[my-mcp] warning: failed to read MY_MCP_POLICY_FILE %s: %v\n", policyPath, err)
		}
	}

	// 合并环境变量 MY_MCP_ALLOWED_DIRS
	if envDirs := strings.TrimSpace(os.Getenv("MY_MCP_ALLOWED_DIRS")); envDirs != "" {
		for _, item := range strings.Split(envDirs, ":") {
			if trimmed := strings.TrimSpace(item); trimmed != "" {
				cfg.AllowedDirs = append(cfg.AllowedDirs, trimmed)
			}
		}
	}

	return NewEngine(cfg)
}

func NewEngine(cfg PolicyConfig) *Engine {
	eng := &Engine{
		extraBlockedCommands:  make(map[string]bool),
		extraReadOnlyCommands: make(map[string]bool),
	}

	for _, dir := range cfg.AllowedDirs {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		if strings.HasPrefix(dir, "~/") {
			if home, err := os.UserHomeDir(); err == nil && home != "" {
				dir = filepath.Join(home, dir[2:])
			}
		} else if dir == "~" {
			if home, err := os.UserHomeDir(); err == nil && home != "" {
				dir = home
			}
		}
		if abs, err := filepath.Abs(dir); err == nil {
			eng.allowedDirs = append(eng.allowedDirs, resolvePathBestEffort(abs))
		}
	}

	for _, cmd := range cfg.ExtraBlockedCommands {
		if c := strings.ToLower(strings.TrimSpace(cmd)); c != "" {
			eng.extraBlockedCommands[c] = true
		}
	}

	for _, cmd := range cfg.ExtraReadOnlyCommands {
		parts := strings.Fields(strings.TrimSpace(cmd))
		if len(parts) == 0 {
			continue
		}
		for i := range parts {
			parts[i] = strings.ToLower(parts[i])
		}
		if len(parts) == 1 {
			eng.extraReadOnlyCommands[parts[0]] = true
		} else {
			eng.extraReadOnlyPrefixes = append(eng.extraReadOnlyPrefixes, parts)
		}
	}

	for _, p := range cfg.ExtraBlockedPatterns {
		if strings.TrimSpace(p.Pattern) == "" {
			continue
		}
		re, err := regexp.Compile(p.Pattern)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[my-mcp] warning: invalid custom regex %q: %v\n", p.Pattern, err)
			continue
		}
		reason := strings.TrimSpace(p.Reason)
		if reason == "" {
			reason = fmt.Sprintf("命中自定义拦截规则: %s", p.Pattern)
		}
		eng.extraBlockedPatterns = append(eng.extraBlockedPatterns, rawRule{
			re:     re,
			reason: reason,
		})
	}

	return eng
}
