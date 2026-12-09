package provisioning

import (
	"bufio"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"strings"

	"github.com/kubepilot/kubepilot/internal/identity"
)

//go:embed tools/*.sh tools/checksums.lock
var embeddedProvisioningTools embed.FS

type ToolBundle struct {
	files   fs.FS
	entries map[string]playbookEntry
}

func NewEmbeddedToolBundle() (*ToolBundle, error) {
	return newToolBundle(embeddedProvisioningTools, "tools/checksums.lock")
}

func newToolBundle(files fs.FS, lockPath string) (*ToolBundle, error) {
	lock, err := fs.ReadFile(files, lockPath)
	if err != nil {
		return nil, fmt.Errorf("read provisioning tool lock: %w", err)
	}
	bundle := &ToolBundle{files: files, entries: map[string]playbookEntry{}}
	scanner := bufio.NewScanner(strings.NewReader(string(lock)))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) != 3 || !allowedTool(fields[0]) || len(fields[1]) != 64 || fields[2] != "tools/"+fields[0]+".sh" {
			return nil, fmt.Errorf("invalid provisioning tool lock")
		}
		if _, err := hex.DecodeString(fields[1]); err != nil {
			return nil, fmt.Errorf("invalid provisioning tool checksum")
		}
		if _, exists := bundle.entries[fields[0]]; exists {
			return nil, fmt.Errorf("duplicate provisioning tool %q", fields[0])
		}
		bundle.entries[fields[0]] = playbookEntry{path: fields[2], checksum: fields[1]}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(bundle.entries) != 4 {
		return nil, fmt.Errorf("provisioning tool lock must contain four tools")
	}
	for name := range bundle.entries {
		if _, err := bundle.Tool(name); err != nil {
			return nil, err
		}
	}
	return bundle, nil
}

func (b *ToolBundle) Tool(name string) ([]byte, error) {
	if b == nil {
		return nil, fmt.Errorf("provisioning tool bundle is not configured")
	}
	entry, ok := b.entries[name]
	if !ok {
		return nil, fmt.Errorf("provisioning tool is not packaged")
	}
	content, err := fs.ReadFile(b.files, entry.path)
	if err != nil {
		return nil, err
	}
	if len(content) == 0 || len(content) > 128*1024 || !strings.HasPrefix(string(content), "#!/bin/sh\nset -eu\n") || strings.Contains(string(content), "\r") {
		return nil, fmt.Errorf("provisioning tool content rejected")
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(content))
	if !strings.EqualFold(digest, entry.checksum) {
		return nil, fmt.Errorf("provisioning tool checksum mismatch")
	}
	return append([]byte(nil), content...), nil
}

type ToolStagingExecutor struct {
	Delegate HostExecutor
	Stager   SSHInputExecutor
	Bundle   *ToolBundle
}

func (e ToolStagingExecutor) Run(ctx context.Context, principal identity.Principal, hostID, command string, env map[string]string) (string, error) {
	if e.Delegate == nil || e.Stager == nil || e.Bundle == nil {
		return "", fmt.Errorf("tool staging executor is not configured")
	}
	tool := toolForCommand(command)
	if tool != "" {
		content, err := e.Bundle.Tool(tool)
		if err != nil {
			return "", err
		}
		defer clear(content)
		path := "/opt/kupilot/bin/" + tool
		temporary := "/opt/kupilot/bin/." + tool + ".tmp.$$"
		checksum := fmt.Sprintf("%x", sha256.Sum256(content))
		stageCommand := "set -eu; install -d -m 0755 /opt/kupilot/bin; temporary=" + temporary + "; trap 'rm -f \"$temporary\"' 0 1 2 15; umask 077; cat > \"$temporary\"; actual=$(sha256sum \"$temporary\" | awk '{print $1}'); [ \"$actual\" = " + checksum + " ]; chmod 0755 \"$temporary\"; mv \"$temporary\" " + path + "; trap - 0 1 2 15"
		if _, err := e.Stager.RunInput(ctx, principal, hostID, stageCommand, nil, content); err != nil {
			return "", err
		}
	}
	return e.Delegate.Run(ctx, principal, hostID, command, env)
}

func allowedTool(name string) bool {
	switch name {
	case "install-rke2", "install-k3s", "verify-rke2", "verify-k3s":
		return true
	default:
		return false
	}
}

func toolForCommand(command string) string {
	switch command {
	case "install-rke2-server", "install-rke2-agent":
		return "install-rke2"
	case "verify-rke2-cluster":
		return "verify-rke2"
	case "install-k3s-server", "install-k3s-agent":
		return "install-k3s"
	case "verify-k3s-cluster":
		return "verify-k3s"
	default:
		return ""
	}
}
