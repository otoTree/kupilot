package agentcommands

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	agentv1 "github.com/kubepilot/kubepilot/gen/go/kupilot/agent/v1"
)

type Receipt struct {
	CommandID  string          `json:"command_id"`
	Status     string          `json:"status"`
	Result     json.RawMessage `json:"result,omitempty"`
	ErrorCode  string          `json:"error_code,omitempty"`
	ErrorText  string          `json:"error_text,omitempty"`
	ExecutedAt time.Time       `json:"executed_at"`
}

type Ledger struct {
	path           string
	mu             sync.Mutex
	records        map[string]Receipt
	apply          ReleaseApplier
	expose         ExposureApplier
	volume         VolumeApplier
	volumeExpander VolumeExpander
	volumeDeleter  VolumeDeleter
	existingVolume ExistingVolumeBinder
	logs           ReleaseLogReader
}

func (l *Ledger) SetReleaseApplier(apply ReleaseApplier) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.apply = apply
}

func (l *Ledger) SetReleaseLogReader(reader ReleaseLogReader) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.logs = reader
}

func (l *Ledger) SetExposureApplier(applier ExposureApplier) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.expose = applier
}

func (l *Ledger) SetVolumeApplier(applier VolumeApplier) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.volume = applier
}

func (l *Ledger) SetVolumeExpander(expander VolumeExpander) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.volumeExpander = expander
}

func (l *Ledger) SetVolumeDeleter(deleter VolumeDeleter) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.volumeDeleter = deleter
}

func (l *Ledger) SetExistingVolumeBinder(binder ExistingVolumeBinder) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.existingVolume = binder
}

type ReleaseApplier interface {
	ApplyRelease(namespace string, payload json.RawMessage) (json.RawMessage, error)
}

type ReleaseLogReader interface {
	ReadReleaseLogs(namespace string, payload json.RawMessage) (json.RawMessage, error)
}

type ExposureApplier interface {
	ApplyExposure(namespace string, payload json.RawMessage) (json.RawMessage, error)
}

type VolumeApplier interface {
	ApplyVolume(namespace string, payload json.RawMessage) (json.RawMessage, error)
}

type VolumeExpander interface {
	ExpandVolume(namespace string, payload json.RawMessage) (json.RawMessage, error)
}

type VolumeDeleter interface {
	DeleteVolume(namespace string, payload json.RawMessage) (json.RawMessage, error)
}

type ExistingVolumeBinder interface {
	BindExistingVolume(namespace string, payload json.RawMessage) (json.RawMessage, error)
}

var namespacePattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func Open(path string) (*Ledger, error) {
	return OpenWithReleaseApplier(path, nil)
}

func OpenWithReleaseApplier(path string, apply ReleaseApplier) (*Ledger, error) {
	ledger := &Ledger{path: path, records: map[string]Receipt{}, apply: apply}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return ledger, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(data, &ledger.records); err != nil {
		return nil, fmt.Errorf("decode Agent command ledger: %w", err)
	}
	return ledger, nil
}

func (l *Ledger) Execute(command *agentv1.AgentCommand) (Receipt, bool, error) {
	if command == nil || uuid.Validate(command.GetCommandId()) != nil {
		return Receipt{}, false, fmt.Errorf("invalid command_id")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if receipt, ok := l.records[command.GetCommandId()]; ok {
		return receipt, true, nil
	}
	receipt := Receipt{CommandID: command.GetCommandId(), Status: "failed", ExecutedAt: time.Now().UTC()}
	switch {
	case command.GetDeadline() == nil || !command.GetDeadline().IsValid() || !time.Now().Before(command.GetDeadline().AsTime()):
		receipt.ErrorCode, receipt.ErrorText = "COMMAND_EXPIRED", "command deadline has passed"
	case command.GetType() != "apply_release.v1" && command.GetType() != "get_release_logs.v1" && command.GetType() != "apply_exposure.v1" && command.GetType() != "apply_volume.v1" && command.GetType() != "bind_existing_volume.v1" && command.GetType() != "expand_volume.v1" && command.GetType() != "delete_volume.v1" && command.GetNamespace() != "":
		receipt.ErrorCode, receipt.ErrorText = "NAMESPACE_NOT_ALLOWED", "diagnostic command cannot target a namespace"
	case (command.GetType() == "apply_release.v1" || command.GetType() == "get_release_logs.v1" || command.GetType() == "apply_exposure.v1" || command.GetType() == "apply_volume.v1" || command.GetType() == "bind_existing_volume.v1" || command.GetType() == "expand_volume.v1" || command.GetType() == "delete_volume.v1") && !namespacePattern.MatchString(command.GetNamespace()):
		receipt.ErrorCode, receipt.ErrorText = "INVALID_NAMESPACE", "release command requires a valid namespace"
	case len(command.GetPayloadJson()) > 64*1024 || !json.Valid(command.GetPayloadJson()):
		receipt.ErrorCode, receipt.ErrorText = "INVALID_PAYLOAD", "command payload must be valid JSON"
	case command.GetType() == "ping.v1":
		receipt.Status = "succeeded"
		receipt.Result = json.RawMessage(`{"pong":true,"execution_count":1}`)
	case command.GetType() == "resync.v1":
		receipt.Status = "succeeded"
		receipt.Result = json.RawMessage(`{"accepted":true,"execution_count":1}`)
	case command.GetType() == "apply_release.v1":
		var payload kubernetesReleasePayload
		decoder := json.NewDecoder(strings.NewReader(string(command.GetPayloadJson())))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&payload); err != nil || !validKubernetesReleasePayload(payload) {
			receipt.ErrorCode, receipt.ErrorText = "INVALID_RELEASE_PAYLOAD", "release payload failed validation"
		} else if l.apply == nil {
			receipt.ErrorCode, receipt.ErrorText = "APPLY_EXECUTOR_UNAVAILABLE", "Kubernetes release executor is unavailable"
		} else if result, err := l.apply.ApplyRelease(command.GetNamespace(), command.GetPayloadJson()); err != nil {
			receipt.ErrorCode, receipt.ErrorText = "APPLY_RELEASE_FAILED", "Kubernetes release apply failed"
		} else if !json.Valid(result) {
			receipt.ErrorCode, receipt.ErrorText = "INVALID_APPLY_RESULT", "Kubernetes release executor returned invalid result"
		} else {
			receipt.Status = "succeeded"
			receipt.Result = append(json.RawMessage(nil), result...)
		}
	case command.GetType() == "get_release_logs.v1":
		var payload releaseLogPayload
		decoder := json.NewDecoder(strings.NewReader(string(command.GetPayloadJson())))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&payload); err != nil || !validReleaseLogPayload(payload) {
			receipt.ErrorCode, receipt.ErrorText = "INVALID_RELEASE_LOG_PAYLOAD", "release log payload failed validation"
		} else if l.logs == nil {
			receipt.ErrorCode, receipt.ErrorText = "LOG_READER_UNAVAILABLE", "Kubernetes release log reader is unavailable"
		} else if result, err := l.logs.ReadReleaseLogs(command.GetNamespace(), command.GetPayloadJson()); err != nil {
			receipt.ErrorCode, receipt.ErrorText = "READ_RELEASE_LOGS_FAILED", "Kubernetes release log retrieval failed"
		} else if len(result) > maxReleaseLogResultBytes || !json.Valid(result) {
			receipt.ErrorCode, receipt.ErrorText = "INVALID_RELEASE_LOG_RESULT", "Kubernetes release log reader returned an invalid or oversized result"
		} else {
			receipt.Status = "succeeded"
			receipt.Result = append(json.RawMessage(nil), result...)
		}
	case command.GetType() == "apply_exposure.v1":
		var payload struct {
			ExposureID       string `json:"exposure_id"`
			ApplicationID    string `json:"application_id"`
			ServiceName      string `json:"service_name"`
			RouteName        string `json:"route_name"`
			FQDN             string `json:"fqdn"`
			Protocol         string `json:"protocol"`
			ServicePort      int32  `json:"service_port"`
			GatewayName      string `json:"gateway_name"`
			GatewayNamespace string `json:"gateway_namespace"`
			GatewaySection   string `json:"gateway_section"`
			CertificateName  string `json:"certificate_name"`
			IssuerName       string `json:"issuer_name"`
			IssuerKind       string `json:"issuer_kind"`
		}
		decoder := json.NewDecoder(strings.NewReader(string(command.GetPayloadJson())))
		decoder.DisallowUnknownFields()
		decodeErr := decoder.Decode(&payload)
		certificateValid := payload.Protocol == "http" || (namespacePattern.MatchString(payload.CertificateName) && namespacePattern.MatchString(payload.IssuerName) && (payload.IssuerKind == "Issuer" || payload.IssuerKind == "ClusterIssuer"))
		if decodeErr != nil || uuid.Validate(payload.ExposureID) != nil || uuid.Validate(payload.ApplicationID) != nil || !namespacePattern.MatchString(payload.ServiceName) || !namespacePattern.MatchString(payload.RouteName) || !namespacePattern.MatchString(payload.GatewayName) || !namespacePattern.MatchString(payload.GatewayNamespace) || payload.FQDN == "" || (payload.Protocol != "http" && payload.Protocol != "https") || payload.ServicePort < 1 || payload.ServicePort > 65535 || payload.GatewaySection != payload.Protocol || !certificateValid {
			receipt.ErrorCode, receipt.ErrorText = "INVALID_EXPOSURE_PAYLOAD", "exposure payload failed validation"
		} else if l.expose == nil {
			receipt.ErrorCode, receipt.ErrorText = "EXPOSURE_EXECUTOR_UNAVAILABLE", "Kubernetes exposure executor is unavailable"
		} else if result, err := l.expose.ApplyExposure(command.GetNamespace(), command.GetPayloadJson()); err != nil {
			receipt.ErrorCode, receipt.ErrorText = "APPLY_EXPOSURE_FAILED", "Kubernetes exposure apply failed"
		} else if len(result) > 64*1024 || !json.Valid(result) {
			receipt.ErrorCode, receipt.ErrorText = "INVALID_EXPOSURE_RESULT", "Kubernetes exposure executor returned an invalid result"
		} else {
			receipt.Status = "succeeded"
			receipt.Result = append(json.RawMessage(nil), result...)
		}
	case command.GetType() == "apply_volume.v1":
		var payload applyVolumePayload
		decoder := json.NewDecoder(strings.NewReader(string(command.GetPayloadJson())))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&payload); err != nil || !validApplyVolumePayload(payload) {
			receipt.ErrorCode, receipt.ErrorText = "INVALID_VOLUME_PAYLOAD", "volume payload failed validation"
		} else if l.volume == nil {
			receipt.ErrorCode, receipt.ErrorText = "VOLUME_EXECUTOR_UNAVAILABLE", "Kubernetes volume executor is unavailable"
		} else if result, err := l.volume.ApplyVolume(command.GetNamespace(), command.GetPayloadJson()); err != nil {
			receipt.ErrorCode, receipt.ErrorText = "APPLY_VOLUME_FAILED", "Kubernetes volume apply failed"
		} else if len(result) > 64*1024 || !json.Valid(result) {
			receipt.ErrorCode, receipt.ErrorText = "INVALID_VOLUME_RESULT", "Kubernetes volume executor returned an invalid result"
		} else {
			receipt.Status = "succeeded"
			receipt.Result = append(json.RawMessage(nil), result...)
		}
	case command.GetType() == "bind_existing_volume.v1":
		var payload bindExistingVolumePayload
		decoder := json.NewDecoder(strings.NewReader(string(command.GetPayloadJson())))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&payload); err != nil || !validBindExistingVolumePayload(payload) {
			receipt.ErrorCode, receipt.ErrorText = "INVALID_EXISTING_VOLUME_PAYLOAD", "existing volume payload failed validation"
		} else if l.existingVolume == nil {
			receipt.ErrorCode, receipt.ErrorText = "EXISTING_VOLUME_BINDER_UNAVAILABLE", "Kubernetes existing volume binder is unavailable"
		} else if result, err := l.existingVolume.BindExistingVolume(command.GetNamespace(), command.GetPayloadJson()); err != nil {
			receipt.ErrorCode, receipt.ErrorText = "BIND_EXISTING_VOLUME_FAILED", "Kubernetes existing volume validation failed"
		} else if len(result) > 64*1024 || !json.Valid(result) {
			receipt.ErrorCode, receipt.ErrorText = "INVALID_EXISTING_VOLUME_RESULT", "Kubernetes existing volume binder returned an invalid result"
		} else {
			receipt.Status = "succeeded"
			receipt.Result = append(json.RawMessage(nil), result...)
		}
	case command.GetType() == "expand_volume.v1":
		var payload expandVolumePayload
		decoder := json.NewDecoder(strings.NewReader(string(command.GetPayloadJson())))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&payload); err != nil || uuid.Validate(payload.VolumeID) != nil || !namespacePattern.MatchString(payload.PVCName) || payload.Capacity < 1 {
			receipt.ErrorCode, receipt.ErrorText = "INVALID_VOLUME_EXPANSION_PAYLOAD", "volume expansion payload failed validation"
		} else if l.volumeExpander == nil {
			receipt.ErrorCode, receipt.ErrorText = "VOLUME_EXPANDER_UNAVAILABLE", "Kubernetes volume expander is unavailable"
		} else if result, err := l.volumeExpander.ExpandVolume(command.GetNamespace(), command.GetPayloadJson()); err != nil {
			receipt.ErrorCode, receipt.ErrorText = "EXPAND_VOLUME_FAILED", "Kubernetes volume expansion failed"
		} else if len(result) > 64*1024 || !json.Valid(result) {
			receipt.ErrorCode, receipt.ErrorText = "INVALID_VOLUME_EXPANSION_RESULT", "Kubernetes volume expander returned an invalid result"
		} else {
			receipt.Status = "succeeded"
			receipt.Result = append(json.RawMessage(nil), result...)
		}
	case command.GetType() == "delete_volume.v1":
		var payload deleteVolumePayload
		decoder := json.NewDecoder(strings.NewReader(string(command.GetPayloadJson())))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&payload); err != nil || uuid.Validate(payload.VolumeID) != nil || !namespacePattern.MatchString(payload.PVCName) || uuid.Validate(payload.ClaimUID) != nil {
			receipt.ErrorCode, receipt.ErrorText = "INVALID_VOLUME_DELETION_PAYLOAD", "volume deletion payload failed validation"
		} else if l.volumeDeleter == nil {
			receipt.ErrorCode, receipt.ErrorText = "VOLUME_DELETER_UNAVAILABLE", "Kubernetes volume deleter is unavailable"
		} else if result, err := l.volumeDeleter.DeleteVolume(command.GetNamespace(), command.GetPayloadJson()); err != nil {
			receipt.ErrorCode, receipt.ErrorText = "DELETE_VOLUME_FAILED", "Kubernetes volume deletion failed"
		} else if len(result) > 64*1024 || !json.Valid(result) {
			receipt.ErrorCode, receipt.ErrorText = "INVALID_VOLUME_DELETION_RESULT", "Kubernetes volume deleter returned an invalid result"
		} else {
			receipt.Status = "succeeded"
			receipt.Result = append(json.RawMessage(nil), result...)
		}
	default:
		receipt.ErrorCode, receipt.ErrorText = "COMMAND_TYPE_NOT_ALLOWED", "command type is not allowlisted"
	}
	l.records[command.GetCommandId()] = receipt
	if err := l.persist(); err != nil {
		delete(l.records, command.GetCommandId())
		return Receipt{}, false, err
	}
	return receipt, false, nil
}

func (l *Ledger) persist() (err error) {
	data, err := json.Marshal(l.records)
	if err != nil {
		return err
	}
	temporary := l.path + ".tmp-" + uuid.NewString()
	file, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		_ = file.Close()
		if err != nil {
			_ = os.Remove(temporary)
		}
	}()
	if _, err = file.Write(data); err != nil {
		return err
	}
	if err = file.Sync(); err != nil {
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(temporary, l.path)
}
