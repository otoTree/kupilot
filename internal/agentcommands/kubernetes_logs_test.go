package agentcommands

import (
	"strings"
	"testing"
)

func TestRedactReleaseLogsRemovesSensitiveLinesAndBoundsOutput(t *testing.T) {
	raw := []byte("2026-01-01 ready\nAuthorization: Bearer must-not-persist\npassword=must-not-persist\n" + strings.Repeat("x", maxReleaseLogLineBytes+100))
	logs, lines, truncated := redactReleaseLogs(raw, maxReleaseLogBytes)
	if lines != 4 || !truncated || strings.Contains(logs, "must-not-persist") || strings.Count(logs, "[REDACTED SENSITIVE LOG LINE]") != 2 {
		t.Fatalf("log redaction failed: lines=%d truncated=%v logs=%q", lines, truncated, logs)
	}
}

func TestReleaseLogPayloadRejectsUnboundedOrCrossNamespaceInputs(t *testing.T) {
	valid := releaseLogPayload{ReleaseID: "00000000-0000-0000-0000-000000000001", PodName: "app-1", TailLines: 100, SinceSeconds: 3600, MaxBytes: 64 * 1024}
	if !validReleaseLogPayload(valid) {
		t.Fatal("valid bounded log request was rejected")
	}
	valid.MaxBytes = maxReleaseLogBytes + 1
	if validReleaseLogPayload(valid) {
		t.Fatal("oversized log request was accepted")
	}
	valid.MaxBytes = 64 * 1024
	valid.PodName = "../kube-system"
	if validReleaseLogPayload(valid) {
		t.Fatal("unsafe Pod name was accepted")
	}
}
