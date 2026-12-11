package security

import "testing"

func TestValidateReadOnlyCommandAllowsSafe(t *testing.T) {
	allowed := []string{
		"ls -la",
		"pwd",
		"git status",
		"git -C /Users/lele/develop/vibe_coding/MyMcp status -sb",
		"git log -n 10 --oneline",
		"git diff --stat",
		"git branch -a",
		"git branch --show-current",
		"git tag -l 'v*'",
		"git remote -v",
		"git stash list",
		"git config --get user.name",
		"rg -n 'func Test' ./internal | head -n 30",
		"grep -rn 'foo' ./internal 2>/dev/null | wc -l",
		"cat go.mod && head -n 20 Makefile",
		"find ./internal -name '*.go' -maxdepth 3",
		"fd -e go internal",
		"ps aux | grep my-mcp",
		"lsof -i :3000 2>&1 | head -n 20",
		"go version && go env GOPATH",
		"go list ./...",
		"go mod why my-mcp/internal/mcp",
		"brew list --versions",
		"docker ps -a",
		"gh pr list",
		"node --version",
		"python3 --version",
		"defaults read com.apple.finder AppleShowAllFiles",
		"diskutil list",
		"plutil -lint Info.plist",
		"codesign -dv --verbose=4 /Applications/Safari.app",
		"MYGO=/Users/lele/Library/golang/pkg/mod/github.com/egoist/mygo@v1.0.0\ngrep -rn \"stringWithUTF8String|initWithUTF8String\" \"$MYGO/internal/darwin\" \"$MYGO/ui\" 2>/dev/null | head -n 20",
	}

	for _, cmd := range allowed {
		if err := ValidateReadOnlyCommand(cmd); err != nil {
			t.Errorf("expected read-only command to be allowed: %q, got error: %v", cmd, err)
		}
	}
}

func TestValidateReadOnlyCommandBlocksUnsafe(t *testing.T) {
	blocked := []string{
		// 非白名单写/修改命令
		"rm -rf ./tmp",
		"touch newfile.txt",
		"mkdir foo",
		"mv a b",
		"cp a b",
		"chmod +x script.sh",
		"curl https://example.com",
		"go test ./...",
		"go build ./...",
		"make install",
		"npm install",
		"brew install jq",
		"sh -c 'ls'",
		"zsh -c 'pwd'",
		"eval 'ls'",
		"xargs rm",
		"awk 'BEGIN{system(\"id\")}'",
		"sed -i '' 's/a/b/g' file.txt",
		"python3 -c 'import os; os.system(\"id\")'",
		"node -e 'console.log(1)'",

		// 危险 Shell 语法
		"ls > out.txt",
		"echo hi >> out.txt",
		"cat file 1> /tmp/x",
		"echo $(whoami)",
		"echo `whoami`",
		"diff <(ls) <(pwd)",
		"(ls -la)",
		"ls &",

		// 危险子命令或参数
		"git checkout main",
		"git commit -m 'test'",
		"git push origin main",
		"git branch new-branch",
		"git branch -D old-branch",
		"git tag v1.0.0",
		"git tag -d v1.0.0",
		"git -c alias.x=!id x",
		"git stash pop",
		"git config user.name foo",
		"find . -name '*.tmp' -delete",
		"find . -exec rm {} +",
		"fd -e tmp -x rm",
		"sort -o sorted.txt file.txt",
		"yq -i '.a = 1' config.yaml",
		"go env -w GOPROXY=direct",
		"sysctl -w kern.maxfiles=65536",
		"env rm -rf /tmp/foo",
		"PATH=/tmp/evil\nls",
		"DYLD_INSERT_LIBRARIES=/tmp/evil.dylib ls",
	}

	for _, cmd := range blocked {
		if err := ValidateReadOnlyCommand(cmd); err == nil {
			t.Errorf("expected read-only command to be blocked, but allowed: %q", cmd)
		}
	}
}

func TestCustomExtraReadOnlyCommands(t *testing.T) {
	eng := NewEngine(PolicyConfig{
		ExtraReadOnlyCommands: []string{"tokei", "bat", "go test", "npm run lint"},
		ExtraBlockedCommands:  []string{"bat"}, // 黑名单优先级高于只读白名单
	})

	if err := eng.ValidateReadOnlyCommand("tokei ./internal"); err != nil {
		t.Errorf("expected extra_readonly_commands 'tokei' to be allowed, got: %v", err)
	}
	if err := eng.ValidateReadOnlyCommand("bat README.md"); err == nil {
		t.Error("expected extra_blocked_commands to override extra_readonly_commands")
	}
	if err := eng.ValidateReadOnlyCommand("go test -v ./..."); err != nil {
		t.Errorf("expected subcommand prefix 'go test' to be allowed, got: %v", err)
	}
	if err := eng.ValidateReadOnlyCommand("go run ./cmd/my-mcp"); err == nil {
		t.Error("expected 'go run' to remain blocked when only 'go test' is whitelisted")
	}
	if err := eng.ValidateReadOnlyCommand("npm run lint -- --quiet"); err != nil {
		t.Errorf("expected multi-level prefix 'npm run lint' to be allowed, got: %v", err)
	}
	if err := eng.ValidateReadOnlyCommand("npm run build"); err == nil {
		t.Error("expected 'npm run build' to remain blocked when only 'npm run lint' is whitelisted")
	}
}
