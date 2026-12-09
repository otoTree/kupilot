package provisioning

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/kubepilot/kubepilot/internal/identity"
)

func TestEmbeddedToolBundleChecksums(t *testing.T) {
	bundle, err := NewEmbeddedToolBundle()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"install-rke2", "install-k3s", "verify-rke2", "verify-k3s"} {
		content, err := bundle.Tool(name)
		if err != nil {
			t.Fatalf("load %s: %v", name, err)
		}
		if len(content) == 0 {
			t.Fatalf("%s is empty", name)
		}
	}
}

func TestToolBundleRejectsTampering(t *testing.T) {
	files := fstest.MapFS{}
	var lock strings.Builder
	for _, name := range []string{"install-rke2", "install-k3s", "verify-rke2", "verify-k3s"} {
		content := []byte("#!/bin/sh\nset -eu\necho " + name + "\n")
		checksum := fmt.Sprintf("%x", sha256.Sum256(content))
		if name == "verify-rke2" {
			checksum = strings.Repeat("0", 64)
		}
		path := "tools/" + name + ".sh"
		files[path] = &fstest.MapFile{Data: content}
		fmt.Fprintf(&lock, "%s %s %s\n", name, checksum, path)
	}
	files["lock"] = &fstest.MapFile{Data: []byte(lock.String())}
	if _, err := newToolBundle(files, "lock"); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("tampered tool bundle was not rejected: %v", err)
	}
}

type toolStageRecorder struct {
	events       []string
	stageCommand []string
	inputs       [][]byte
}

func (r *toolStageRecorder) Run(_ context.Context, _ identity.Principal, _ string, command string, _ map[string]string) (string, error) {
	r.events = append(r.events, "run:"+command)
	return "ok", nil
}

func (r *toolStageRecorder) RunInput(_ context.Context, _ identity.Principal, _ string, command string, _ map[string]string, input []byte) (string, error) {
	r.events = append(r.events, "stage")
	r.stageCommand = append(r.stageCommand, command)
	r.inputs = append(r.inputs, append([]byte(nil), input...))
	return "ok", nil
}

func TestToolStagingExecutorStagesAtomicallyBeforePlaybook(t *testing.T) {
	bundle, err := NewEmbeddedToolBundle()
	if err != nil {
		t.Fatal(err)
	}
	recorder := &toolStageRecorder{}
	executor := ToolStagingExecutor{Delegate: recorder, Stager: recorder, Bundle: bundle}
	for i := 0; i < 2; i++ {
		if _, err := executor.Run(context.Background(), identity.Principal{}, "host-1", "install-rke2-server", nil); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Join(recorder.events, ",") != "stage,run:install-rke2-server,stage,run:install-rke2-server" {
		t.Fatalf("unexpected staging order: %v", recorder.events)
	}
	if recorder.stageCommand[0] != recorder.stageCommand[1] || !strings.Contains(recorder.stageCommand[0], ".install-rke2.tmp.$$") || !strings.Contains(recorder.stageCommand[0], "mv \"$temporary\" /opt/kupilot/bin/install-rke2") {
		t.Fatalf("staging command is not deterministic and atomic: %q", recorder.stageCommand)
	}
	content, _ := bundle.Tool("install-rke2")
	if string(recorder.inputs[0]) != string(content) || !strings.Contains(recorder.stageCommand[0], digestBytes(content)) || strings.Contains(recorder.stageCommand[0], string(content)) || strings.Contains(recorder.stageCommand[0], "join-token") {
		t.Fatal("tool content or credential leaked into the staging command")
	}
}

func TestK3sOfflineInstallerAcceptsPinnedArtifact(t *testing.T) {
	dir := t.TempDir()
	artifact := filepath.Join(dir, "k3s-artifact")
	artifactContent := []byte("#!/bin/sh\nset -eu\nif [ \"${1:-}\" = kubectl ]; then printf ok; fi\n")
	if err := os.WriteFile(artifact, artifactContent, 0o700); err != nil {
		t.Fatal(err)
	}
	output, err := runEmbeddedTool(t, "install-k3s", []string{"server", "v1.32.0+k3s1"}, map[string]string{
		"KUPILOT_K3S_ARTIFACT_PATH":   artifact,
		"KUPILOT_K3S_ARTIFACT_SHA256": digestBytes(artifactContent),
		"KUPILOT_ROOT_DIR":            dir,
	})
	if err != nil {
		t.Fatalf("install k3s: %v: %s", err, output)
	}
	installed, err := os.ReadFile(filepath.Join(dir, "usr/local/bin/k3s"))
	if err != nil || string(installed) != string(artifactContent) {
		t.Fatalf("pinned k3s artifact was not installed: %v", err)
	}
	assertFakeSystemctl(t, dir, "k3s.service")
}

func TestK3sOfflineInstallerRejectsChecksumBeforeMutation(t *testing.T) {
	dir := t.TempDir()
	artifact := filepath.Join(dir, "k3s-artifact")
	if err := os.WriteFile(artifact, []byte("not trusted"), 0o700); err != nil {
		t.Fatal(err)
	}
	output, err := runEmbeddedTool(t, "install-k3s", []string{"server", "v1.32.0+k3s1"}, map[string]string{
		"KUPILOT_K3S_ARTIFACT_PATH":   artifact,
		"KUPILOT_K3S_ARTIFACT_SHA256": strings.Repeat("0", 64),
		"KUPILOT_ROOT_DIR":            dir,
	})
	if err == nil || !strings.Contains(string(output), "checksum mismatch") {
		t.Fatalf("bad checksum was accepted: %v: %s", err, output)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "systemctl.log")); !os.IsNotExist(statErr) {
		t.Fatalf("systemctl was invoked after checksum rejection: %v", statErr)
	}
}

func TestRKE2OfflineInstallerExtractsPinnedTarball(t *testing.T) {
	dir := t.TempDir()
	artifact := filepath.Join(dir, "rke2.tar.gz")
	writeTarGz(t, artifact, "bin/rke2", []byte("#!/bin/sh\nexit 0\n"), 0o755)
	content, err := os.ReadFile(artifact)
	if err != nil {
		t.Fatal(err)
	}
	output, err := runEmbeddedTool(t, "install-rke2", []string{"server", "v1.32.0+rke2r1"}, map[string]string{
		"KUPILOT_RKE2_ARTIFACT_PATH":   artifact,
		"KUPILOT_RKE2_ARTIFACT_SHA256": digestBytes(content),
		"KUPILOT_ROOT_DIR":             dir,
	})
	if err != nil {
		t.Fatalf("install RKE2: %v: %s", err, output)
	}
	if _, err := os.Stat(filepath.Join(dir, "usr/local/bin/rke2")); err != nil {
		t.Fatalf("RKE2 artifact was not extracted: %v", err)
	}
	assertFakeSystemctl(t, dir, "rke2-server.service")
}

func TestK3sAgentReadsCredentialFileWithoutOutput(t *testing.T) {
	dir := t.TempDir()
	artifact := filepath.Join(dir, "k3s-artifact")
	artifactContent := []byte("#!/bin/sh\nexit 0\n")
	if err := os.WriteFile(artifact, artifactContent, 0o700); err != nil {
		t.Fatal(err)
	}
	credential := filepath.Join(dir, "join-credential")
	secret := "K10fixture::server:private-value"
	if err := os.WriteFile(credential, []byte(secret), 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := runEmbeddedTool(t, "install-k3s", []string{"agent", "v1.32.0+k3s1", "10.0.0.1", credential}, map[string]string{
		"KUPILOT_K3S_ARTIFACT_PATH":   artifact,
		"KUPILOT_K3S_ARTIFACT_SHA256": digestBytes(artifactContent),
		"KUPILOT_ROOT_DIR":            dir,
	})
	if err != nil {
		t.Fatalf("install k3s agent: %v: %s", err, output)
	}
	if strings.Contains(string(output), secret) {
		t.Fatal("join credential was written to command output")
	}
	config, err := os.ReadFile(filepath.Join(dir, "etc/rancher/k3s/config.yaml"))
	if err != nil || !strings.Contains(string(config), secret) {
		t.Fatalf("join credential file was not consumed: %v", err)
	}
}

func runEmbeddedTool(t *testing.T, name string, arguments []string, environment map[string]string) ([]byte, error) {
	t.Helper()
	bundle, err := NewEmbeddedToolBundle()
	if err != nil {
		t.Fatal(err)
	}
	content, err := bundle.Tool(name)
	if err != nil {
		t.Fatal(err)
	}
	dir := environment["KUPILOT_ROOT_DIR"]
	tool := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(tool, content, 0o700); err != nil {
		t.Fatal(err)
	}
	systemctl := filepath.Join(t.TempDir(), "systemctl")
	systemctlScript := "#!/bin/sh\nset -eu\nprintf '%s\\n' \"$*\" >>\"$KUPILOT_SYSTEMCTL_LOG\"\n"
	if err := os.WriteFile(systemctl, []byte(systemctlScript), 0o700); err != nil {
		t.Fatal(err)
	}
	environment["KUPILOT_SYSTEMCTL_PATH"] = systemctl
	environment["KUPILOT_SYSTEMCTL_LOG"] = filepath.Join(dir, "systemctl.log")
	command := exec.Command("/bin/sh", append([]string{tool}, arguments...)...)
	command.Env = os.Environ()
	for key, value := range environment {
		command.Env = append(command.Env, key+"="+value)
	}
	return command.CombinedOutput()
}

func assertFakeSystemctl(t *testing.T, dir, service string) {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(dir, "systemctl.log"))
	if err != nil {
		t.Fatal(err)
	}
	log := string(content)
	if !strings.Contains(log, "daemon-reload") || !strings.Contains(log, "enable --now "+service) {
		t.Fatalf("unexpected systemctl calls: %q", log)
	}
}

func digestBytes(content []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(content))
}

func writeTarGz(t *testing.T, path, name string, content []byte, mode int64) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	gzipWriter := gzip.NewWriter(file)
	tarWriter := tar.NewWriter(gzipWriter)
	if err := tarWriter.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(content))}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(tarWriter, strings.NewReader(string(content))); err != nil {
		t.Fatal(err)
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}
