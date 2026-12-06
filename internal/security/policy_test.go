package security

import (
	"path/filepath"
	"testing"
)

func TestValidateCommandBlocksHighRisk(t *testing.T) {
	blocked := []string{
		"sudo ls",
		"/usr/bin/sudo rm -rf /tmp/foo",
		"echo hello && sudo whoami",
		"echo $(sudo id)",
		"zsh -c 'sudo ls'",
		"eval 'rm -rf /'",
		"rm -rf /",
		"rm -rf /*",
		"rm -rf ~",
		"rm -rf ~/*",
		"rm -rf $HOME",
		"rm -rf /Users/alice",
		"rm -rf /Users/alice/tmp/..",
		"rm -rf /Volumes/ExternalDisk",
		"rm -rf ..",
		"rm -rf .",
		"mkfs.ext4 /dev/disk2",
		"diskutil eraseDisk APFS Test /dev/disk2",
		"dd if=/dev/zero of=/dev/disk2 bs=1m",
		"shutdown -h now",
		"reboot",
		"csrutil disable",
		"chmod -R 777 /",
		":(){ :|:& };:",
		"osascript -e 'do shell script \"id\" with administrator privileges'",
		"echo 'malicious' >> ~/.zshrc",
		"cat key.pub >> ~/.ssh/authorized_keys",
		"echo test > /etc/hosts",
	}

	for _, cmd := range blocked {
		if err := ValidateCommand(cmd); err == nil {
			t.Errorf("expected command to be blocked, but allowed: %q", cmd)
		}
	}
}

func TestValidateCommandAllowsNormal(t *testing.T) {
	allowed := []string{
		"ls -la",
		"pwd && git status",
		"go test ./...",
		"rm -rf ./dist",
		"rm -rf /Users/alice/Downloads/temp_folder",
		"rm -rf /Volumes/ExternalDisk/projects/my-mcp/bin",
		"diskutil list",
		"nvram -p",
		"chmod +x ./scripts/build.sh",
		"chmod -R 755 ./dist",
		"echo 'sudo is just text inside single quotes'",
		"echo ok > ./output.txt",
	}

	for _, cmd := range allowed {
		if err := ValidateCommand(cmd); err != nil {
			t.Errorf("expected command to be allowed: %q, got error: %v", cmd, err)
		}
	}
}

func TestCustomPolicyEngine(t *testing.T) {
	allowedRoot := t.TempDir()
	eng := NewEngine(PolicyConfig{
		AllowedDirs:          []string{allowedRoot},
		ExtraBlockedCommands: []string{"kubectl"},
		ExtraBlockedPatterns: []CustomPatternConfig{
			{Pattern: `(?i)git\s+push\s+.*--force`, Reason: "禁止强制推送"},
		},
	})

	if err := eng.ValidateCommand("kubectl delete pod foo"); err == nil {
		t.Error("expected extra blocked command kubectl to be rejected")
	}
	if err := eng.ValidateCommand("git push origin main --force"); err == nil {
		t.Error("expected custom pattern git push --force to be rejected")
	}
	if err := eng.ValidateCommand("git push origin main"); err != nil {
		t.Errorf("expected normal git push to be allowed, got: %v", err)
	}

	if err := eng.ValidateWorkingDir(filepath.Join(allowedRoot, "sub")); err != nil {
		t.Errorf("expected child dir under allowed root to pass, got: %v", err)
	}
	if err := eng.ValidateWorkingDir("/var"); err == nil {
		t.Error("expected /var outside allowed root to be blocked")
	}
}
