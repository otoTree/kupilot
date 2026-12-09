package provisioning

import (
	"context"
	"encoding/base64"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/kubepilot/kubepilot/internal/identity"
)

func TestEmbeddedPlaybookBundleChecksumsAndIdempotence(t *testing.T) {
	bundle, err := NewEmbeddedPlaybookBundle()
	if err != nil {
		t.Fatal(err)
	}
	script, err := bundle.Script("install-rke2-server")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	countFile := filepath.Join(dir, "installer-count")
	installer := filepath.Join(dir, "install-rke2")
	installerScript := "#!/bin/sh\nset -eu\nprintf 'run\\n' >>\"$KUPILOT_TEST_COUNT_FILE\"\n"
	if err := os.WriteFile(installer, []byte(installerScript), 0o700); err != nil {
		t.Fatal(err)
	}
	environment := append(os.Environ(),
		"KUPILOT_ROOT_DIR="+dir,
		"KUPILOT_RKE2_INSTALLER_PATH="+installer,
		"KUPILOT_TEST_COUNT_FILE="+countFile,
		"KUPILOT_PLAYBOOK_VERSION="+RKE2PlaybookVersion,
		"KUPILOT_KUBERNETES_VERSION=v1.32.0+rke2r1",
	)
	for i := 0; i < 2; i++ {
		command := exec.Command("/bin/sh", "-c", string(script))
		command.Env = environment
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("playbook run %d failed: %v: %s", i+1, err, output)
		}
	}
	runs, err := os.ReadFile(countFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(runs) != "run\n" {
		t.Fatalf("idempotent playbook invoked installer more than once: %q", runs)
	}
}

func TestPlaybookBundleRejectsTampering(t *testing.T) {
	files := fstest.MapFS{
		"lock":                             {Data: []byte("install-rke2-server " + strings.Repeat("0", 64) + " playbooks/install-rke2-server.sh\n")},
		"playbooks/install-rke2-server.sh": {Data: []byte("#!/bin/sh\nset -eu\necho tampered\n")},
	}
	if _, err := newPlaybookBundle(files, "lock"); err == nil {
		t.Fatal("tampered or incomplete playbook bundle was accepted")
	}
}

type playbookDelegate struct {
	command string
}

func (d *playbookDelegate) Run(_ context.Context, _ identity.Principal, _ string, command string, _ map[string]string) (string, error) {
	d.command = command
	return "ok", nil
}

func TestPlaybookExecutorExpandsOnlyVerifiedLogicalCommands(t *testing.T) {
	bundle, err := NewEmbeddedPlaybookBundle()
	if err != nil {
		t.Fatal(err)
	}
	delegate := &playbookDelegate{}
	executor := PlaybookExecutor{Delegate: delegate, Bundle: bundle}
	if _, err := executor.Run(context.Background(), identity.Principal{}, "host-1", "install-rke2-server", nil); err != nil {
		t.Fatal(err)
	}
	prefix := "printf '%s' '"
	suffix := "' | base64 -d | /bin/sh"
	if !strings.HasPrefix(delegate.command, prefix) || !strings.HasSuffix(delegate.command, suffix) {
		t.Fatalf("logical playbook was not safely encoded: %s", delegate.command)
	}
	encoded := strings.TrimSuffix(strings.TrimPrefix(delegate.command, prefix), suffix)
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	expected, _ := bundle.Script("install-rke2-server")
	if string(decoded) != string(expected) {
		t.Fatal("expanded playbook did not match verified bundle")
	}
	if _, err := executor.Run(context.Background(), identity.Principal{}, "host-1", "arbitrary-command", nil); err == nil {
		t.Fatal("unpackaged command was accepted")
	}
	if _, err := fs.Stat(embeddedPlaybooks, "playbooks/checksums.lock"); err != nil {
		t.Fatal(err)
	}
}
