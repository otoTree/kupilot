package agentcommands

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	agentv1 "github.com/kubepilot/kubepilot/gen/go/kupilot/agent/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type fakeReleaseApplier struct {
	calls int
}

type fakeReleaseLogReader struct {
	calls int
}

type fakeExposureApplier struct{ calls int }

type fakeVolumeApplier struct{ calls int }

func (a *fakeVolumeApplier) ApplyVolume(_ string, payload json.RawMessage) (json.RawMessage, error) {
	a.calls++
	var input applyVolumePayload
	_ = json.Unmarshal(payload, &input)
	result, _ := json.Marshal(map[string]any{"volume_id": input.VolumeID, "status": "bound", "capacity_bytes": input.Capacity, "access_mode": input.AccessMode, "claim_uid": uuid.NewString(), "execution_count": 1})
	return result, nil
}

func (a *fakeVolumeApplier) ExpandVolume(_ string, payload json.RawMessage) (json.RawMessage, error) {
	a.calls++
	var input expandVolumePayload
	_ = json.Unmarshal(payload, &input)
	result, _ := json.Marshal(map[string]any{"volume_id": input.VolumeID, "status": "expanded", "capacity_bytes": input.Capacity, "execution_count": 1})
	return result, nil
}

func (a *fakeVolumeApplier) DeleteVolume(_ string, payload json.RawMessage) (json.RawMessage, error) {
	a.calls++
	var input deleteVolumePayload
	_ = json.Unmarshal(payload, &input)
	result, _ := json.Marshal(map[string]any{"volume_id": input.VolumeID, "status": "deleted", "execution_count": 1})
	return result, nil
}

type fakeExistingVolumeBinder struct{ calls int }

func (b *fakeExistingVolumeBinder) BindExistingVolume(_ string, payload json.RawMessage) (json.RawMessage, error) {
	b.calls++
	var input bindExistingVolumePayload
	_ = json.Unmarshal(payload, &input)
	result, _ := json.Marshal(map[string]any{"volume_id": input.VolumeID, "status": "bound", "capacity_bytes": input.Capacity, "access_mode": input.AccessMode, "claim_uid": uuid.NewString(), "execution_count": 1})
	return result, nil
}

func (a *fakeExposureApplier) ApplyExposure(_ string, _ json.RawMessage) (json.RawMessage, error) {
	a.calls++
	return json.RawMessage(`{"service_applied":true,"route_applied":true,"execution_count":1}`), nil
}

func (r *fakeReleaseLogReader) ReadReleaseLogs(_ string, _ json.RawMessage) (json.RawMessage, error) {
	r.calls++
	return json.RawMessage(`{"pod_name":"demo-1","container":"application","logs":"ready","lines":1,"truncated":false,"execution_count":1}`), nil
}

func (a *fakeReleaseApplier) ApplyRelease(_ string, _ json.RawMessage) (json.RawMessage, error) {
	a.calls++
	return json.RawMessage(`{"applied":true,"execution_count":1}`), nil
}

func TestCommandLedgerPreventsExecutionAfterRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "commands.json")
	ledger, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	command := &agentv1.AgentCommand{CommandId: uuid.NewString(), Type: "ping.v1", PayloadJson: []byte(`{}`), Deadline: timestamppb.New(time.Now().Add(time.Minute))}
	first, replayed, err := ledger.Execute(command)
	if err != nil || replayed || first.Status != "succeeded" {
		t.Fatalf("first execution failed: %+v replayed=%v err=%v", first, replayed, err)
	}
	reloaded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	second, replayed, err := reloaded.Execute(command)
	if err != nil || !replayed || !reflect.DeepEqual(second, first) {
		t.Fatalf("command executed twice after restart: first=%+v second=%+v replayed=%v err=%v", first, second, replayed, err)
	}
}

func TestApplyReleaseUsesExecutorOnceAndReplaysReceipt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "commands.json")
	applier := &fakeReleaseApplier{}
	ledger, err := OpenWithReleaseApplier(path, applier)
	if err != nil {
		t.Fatal(err)
	}
	payload := `{"release_id":"` + uuid.NewString() + `","application_id":"` + uuid.NewString() + `","environment_id":"` + uuid.NewString() + `","name":"demo","workload_kind":"Deployment","image":"registry.test/demo@sha256:` + strings.Repeat("a", 64) + `","replicas":1,"cpu_millis":100,"memory_bytes":134217728,"snapshot_checksum":"` + strings.Repeat("b", 64) + `","volumes":[]}`
	command := &agentv1.AgentCommand{CommandId: uuid.NewString(), Type: "apply_release.v1", Namespace: "kupilot-test", PayloadJson: []byte(payload), Deadline: timestamppb.New(time.Now().Add(time.Minute))}
	first, replayed, err := ledger.Execute(command)
	if err != nil || replayed || first.Status != "succeeded" || applier.calls != 1 {
		t.Fatalf("apply release failed: %+v replayed=%v calls=%d err=%v", first, replayed, applier.calls, err)
	}
	reloaded, err := OpenWithReleaseApplier(path, applier)
	if err != nil {
		t.Fatal(err)
	}
	second, replayed, err := reloaded.Execute(command)
	if err != nil || !replayed || second.Status != "succeeded" || applier.calls != 1 {
		t.Fatalf("apply release replay executed twice: %+v replayed=%v calls=%d err=%v", second, replayed, applier.calls, err)
	}
}

func TestCommandLedgerRejectsUnsafeCommandsDeterministically(t *testing.T) {
	ledger, err := Open(filepath.Join(t.TempDir(), "commands.json"))
	if err != nil {
		t.Fatal(err)
	}
	command := &agentv1.AgentCommand{CommandId: uuid.NewString(), Type: "run_shell.v1", PayloadJson: []byte(`{"command":"id"}`), Deadline: timestamppb.New(time.Now().Add(time.Minute))}
	receipt, replayed, err := ledger.Execute(command)
	if err != nil || replayed || receipt.Status != "failed" || receipt.ErrorCode != "COMMAND_TYPE_NOT_ALLOWED" {
		t.Fatalf("unsafe command was not rejected: %+v replayed=%v err=%v", receipt, replayed, err)
	}
}

func TestReleaseLogCommandUsesBoundedReaderOnceAndReplaysReceipt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "commands.json")
	reader := &fakeReleaseLogReader{}
	ledger, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ledger.SetReleaseLogReader(reader)
	payload, _ := json.Marshal(releaseLogPayload{ReleaseID: uuid.NewString(), PodName: "demo-1", TailLines: 100, SinceSeconds: 3600, MaxBytes: 64 * 1024})
	command := &agentv1.AgentCommand{CommandId: uuid.NewString(), Type: "get_release_logs.v1", Namespace: "kupilot-test", PayloadJson: payload, Deadline: timestamppb.New(time.Now().Add(time.Minute))}
	first, replayed, err := ledger.Execute(command)
	if err != nil || replayed || first.Status != "succeeded" || reader.calls != 1 {
		t.Fatalf("release logs failed: %+v replayed=%v calls=%d err=%v", first, replayed, reader.calls, err)
	}
	reloaded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	reloaded.SetReleaseLogReader(reader)
	second, replayed, err := reloaded.Execute(command)
	if err != nil || !replayed || second.Status != "succeeded" || reader.calls != 1 {
		t.Fatalf("release log replay executed twice: %+v replayed=%v calls=%d err=%v", second, replayed, reader.calls, err)
	}
}

func TestExposureCommandUsesExecutorOnceAndReplaysReceipt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "commands.json")
	applier := &fakeExposureApplier{}
	ledger, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ledger.SetExposureApplier(applier)
	command := &agentv1.AgentCommand{CommandId: uuid.NewString(), Type: "apply_exposure.v1", Namespace: "kupilot-test", PayloadJson: exposurePayloadFixture(), Deadline: timestamppb.New(time.Now().Add(time.Minute))}
	first, replayed, err := ledger.Execute(command)
	if err != nil || replayed || first.Status != "succeeded" || applier.calls != 1 {
		t.Fatalf("exposure apply failed: %+v replayed=%v calls=%d err=%v", first, replayed, applier.calls, err)
	}
	reloaded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	reloaded.SetExposureApplier(applier)
	second, replayed, err := reloaded.Execute(command)
	if err != nil || !replayed || second.Status != "succeeded" || applier.calls != 1 {
		t.Fatalf("exposure replay executed twice: %+v replayed=%v calls=%d err=%v", second, replayed, applier.calls, err)
	}
}

func TestVolumeCommandUsesExecutorOnceAndReplaysReceipt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "commands.json")
	applier := &fakeVolumeApplier{}
	ledger, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ledger.SetVolumeApplier(applier)
	payload, _ := json.Marshal(applyVolumePayload{VolumeID: uuid.NewString(), PVCName: "data", StorageClass: "standard", Capacity: 1 << 30, AccessMode: "RWO"})
	command := &agentv1.AgentCommand{CommandId: uuid.NewString(), Type: "apply_volume.v1", Namespace: "kupilot-test", PayloadJson: payload, Deadline: timestamppb.New(time.Now().Add(time.Minute))}
	first, replayed, err := ledger.Execute(command)
	if err != nil || replayed || first.Status != "succeeded" || applier.calls != 1 {
		t.Fatalf("volume apply failed: %+v replayed=%v calls=%d err=%v", first, replayed, applier.calls, err)
	}
	reloaded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	reloaded.SetVolumeApplier(applier)
	second, replayed, err := reloaded.Execute(command)
	if err != nil || !replayed || second.Status != "succeeded" || applier.calls != 1 {
		t.Fatalf("volume replay executed twice: %+v replayed=%v calls=%d err=%v", second, replayed, applier.calls, err)
	}
}

func TestExistingVolumeCommandUsesBinderOnceAndReplaysReceipt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "commands.json")
	binder := &fakeExistingVolumeBinder{}
	ledger, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ledger.SetExistingVolumeBinder(binder)
	payload, _ := json.Marshal(bindExistingVolumePayload{VolumeID: uuid.NewString(), PVCName: "shared-data", Capacity: 1 << 30, AccessMode: "RWO"})
	command := &agentv1.AgentCommand{CommandId: uuid.NewString(), Type: "bind_existing_volume.v1", Namespace: "kupilot-test", PayloadJson: payload, Deadline: timestamppb.New(time.Now().Add(time.Minute))}
	first, replayed, err := ledger.Execute(command)
	if err != nil || replayed || first.Status != "succeeded" || binder.calls != 1 {
		t.Fatalf("existing volume bind failed: %+v replayed=%v calls=%d err=%v", first, replayed, binder.calls, err)
	}
	reloaded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	reloaded.SetExistingVolumeBinder(binder)
	second, replayed, err := reloaded.Execute(command)
	if err != nil || !replayed || second.Status != "succeeded" || binder.calls != 1 {
		t.Fatalf("existing volume replay executed twice: %+v replayed=%v calls=%d err=%v", second, replayed, binder.calls, err)
	}
}

func TestVolumeExpansionCommandUsesExecutorOnceAndReplaysReceipt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "commands.json")
	expander := &fakeVolumeApplier{}
	ledger, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ledger.SetVolumeExpander(expander)
	payload, _ := json.Marshal(expandVolumePayload{VolumeID: uuid.NewString(), PVCName: "data", Capacity: 2 << 30})
	command := &agentv1.AgentCommand{CommandId: uuid.NewString(), Type: "expand_volume.v1", Namespace: "kupilot-test", PayloadJson: payload, Deadline: timestamppb.New(time.Now().Add(time.Minute))}
	first, replayed, err := ledger.Execute(command)
	if err != nil || replayed || first.Status != "succeeded" || expander.calls != 1 {
		t.Fatalf("volume expansion failed: %+v replayed=%v calls=%d err=%v", first, replayed, expander.calls, err)
	}
	reloaded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	reloaded.SetVolumeExpander(expander)
	second, replayed, err := reloaded.Execute(command)
	if err != nil || !replayed || second.Status != "succeeded" || expander.calls != 1 {
		t.Fatalf("volume expansion replay executed twice: %+v replayed=%v calls=%d err=%v", second, replayed, expander.calls, err)
	}
}

func TestVolumeDeletionCommandUsesExecutorOnceAndReplaysReceipt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "commands.json")
	deleter := &fakeVolumeApplier{}
	ledger, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ledger.SetVolumeDeleter(deleter)
	payload, _ := json.Marshal(deleteVolumePayload{VolumeID: uuid.NewString(), PVCName: "data", ClaimUID: uuid.NewString()})
	command := &agentv1.AgentCommand{CommandId: uuid.NewString(), Type: "delete_volume.v1", Namespace: "kupilot-test", PayloadJson: payload, Deadline: timestamppb.New(time.Now().Add(time.Minute))}
	first, replayed, err := ledger.Execute(command)
	if err != nil || replayed || first.Status != "succeeded" || deleter.calls != 1 {
		t.Fatalf("volume deletion failed: %+v replayed=%v calls=%d err=%v", first, replayed, deleter.calls, err)
	}
	reloaded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	reloaded.SetVolumeDeleter(deleter)
	second, replayed, err := reloaded.Execute(command)
	if err != nil || !replayed || second.Status != "succeeded" || deleter.calls != 1 {
		t.Fatalf("volume deletion replay executed twice: %+v replayed=%v calls=%d err=%v", second, replayed, deleter.calls, err)
	}
}
