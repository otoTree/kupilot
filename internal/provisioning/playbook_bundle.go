package provisioning

import (
	"bufio"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/kubepilot/kubepilot/internal/identity"
)

//go:embed playbooks/*.sh playbooks/checksums.lock
var embeddedPlaybooks embed.FS

type playbookEntry struct {
	path     string
	checksum string
}

type PlaybookBundle struct {
	files   fs.FS
	entries map[string]playbookEntry
}

func NewEmbeddedPlaybookBundle() (*PlaybookBundle, error) {
	return newPlaybookBundle(embeddedPlaybooks, "playbooks/checksums.lock")
}

func newPlaybookBundle(files fs.FS, lockPath string) (*PlaybookBundle, error) {
	lock, err := fs.ReadFile(files, lockPath)
	if err != nil {
		return nil, fmt.Errorf("read playbook checksum lock: %w", err)
	}
	bundle := &PlaybookBundle{files: files, entries: map[string]playbookEntry{}}
	scanner := bufio.NewScanner(strings.NewReader(string(lock)))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) != 3 || !allowedProvisioningCommand(fields[0]) || fields[0] == HostPreflightCommand || len(fields[1]) != 64 || !strings.HasPrefix(fields[2], "playbooks/") || !strings.HasSuffix(fields[2], ".sh") {
			return nil, fmt.Errorf("invalid playbook checksum lock")
		}
		if _, exists := bundle.entries[fields[0]]; exists {
			return nil, fmt.Errorf("duplicate playbook command %q", fields[0])
		}
		bundle.entries[fields[0]] = playbookEntry{path: fields[2], checksum: fields[1]}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(bundle.entries) != 6 {
		return nil, fmt.Errorf("playbook checksum lock must contain six commands")
	}
	for command := range bundle.entries {
		if _, err := bundle.Script(command); err != nil {
			return nil, err
		}
	}
	return bundle, nil
}

func (b *PlaybookBundle) Script(command string) ([]byte, error) {
	if b == nil {
		return nil, fmt.Errorf("playbook bundle is not configured")
	}
	entry, ok := b.entries[command]
	if !ok {
		return nil, fmt.Errorf("playbook command is not packaged")
	}
	content, err := fs.ReadFile(b.files, entry.path)
	if err != nil {
		return nil, fmt.Errorf("read packaged playbook: %w", err)
	}
	if len(content) == 0 || len(content) > 128*1024 || !strings.HasPrefix(string(content), "#!/bin/sh\nset -eu\n") || strings.Contains(string(content), "\r") {
		return nil, fmt.Errorf("packaged playbook content rejected")
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(content))
	if !strings.EqualFold(digest, entry.checksum) {
		return nil, fmt.Errorf("packaged playbook checksum mismatch")
	}
	return append([]byte(nil), content...), nil
}

type PlaybookExecutor struct {
	Delegate HostExecutor
	Bundle   *PlaybookBundle
}

func (e PlaybookExecutor) Run(ctx context.Context, principal identity.Principal, hostID, command string, env map[string]string) (string, error) {
	if e.Delegate == nil || e.Bundle == nil {
		return "", fmt.Errorf("playbook executor is not configured")
	}
	if command == HostPreflightCommand {
		return e.Delegate.Run(ctx, principal, hostID, command, env)
	}
	script, err := e.Bundle.Script(command)
	if err != nil {
		return "", err
	}
	encoded := base64.StdEncoding.EncodeToString(script)
	if strings.Contains(encoded, "'") {
		return "", errors.New("encoded playbook rejected")
	}
	remoteCommand := "printf '%s' '" + encoded + "' | base64 -d | /bin/sh"
	return e.Delegate.Run(ctx, principal, hostID, remoteCommand, env)
}
