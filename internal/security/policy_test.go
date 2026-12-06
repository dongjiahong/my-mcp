package security

import "testing"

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
	}

	for _, cmd := range allowed {
		if err := ValidateCommand(cmd); err != nil {
			t.Errorf("expected command to be allowed: %q, got error: %v", cmd, err)
		}
	}
}
