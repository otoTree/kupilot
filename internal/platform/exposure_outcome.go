package platform

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func applyExposureCommandOutcome(ctx context.Context, tx pgx.Tx, command AgentCommand, status string, inputError json.RawMessage) error {
	if command.Type != "apply_exposure.v1" {
		return nil
	}
	var exposureID, domainID, protocol string
	err := tx.QueryRow(ctx, `SELECT e.id,db.id,e.protocol FROM exposures e JOIN domain_bindings db ON db.exposure_id=e.id WHERE e.command_id=$1 FOR UPDATE OF e,db`, command.ID).Scan(&exposureID, &domainID, &protocol)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrAgentMessageState
	}
	if err != nil {
		return err
	}
	eventType := "exposure.conditions_reconciled.v1"
	if status == "succeeded" {
		var raw map[string]any
		_ = json.Unmarshal(command.Result, &raw)
		gatewayStatus := exposureConditionStatus(raw["gateway_status"], "pending")
		backendStatus := exposureConditionStatus(raw["backend_status"], "pending")
		tlsFallback := "not_applicable"
		if protocol == "https" {
			tlsFallback = "pending"
		}
		tlsStatus := exposureConditionStatus(raw["tls_status"], tlsFallback)
		gatewayReason := exposureConditionReason(raw["gateway_reason"])
		backendReason := exposureConditionReason(raw["backend_reason"])
		tlsReason := exposureConditionReason(raw["tls_reason"])
		diagnostics, _ := json.Marshal(map[string]any{
			"service_applied":     raw["service_applied"] == true,
			"route_applied":       raw["route_applied"] == true,
			"certificate_applied": raw["certificate_applied"] == true,
			"gateway":             map[string]string{"status": gatewayStatus, "reason": gatewayReason},
			"backend":             map[string]string{"status": backendStatus, "reason": backendReason},
			"tls":                 map[string]string{"status": tlsStatus, "reason": tlsReason},
		})
		exposureStatus, domainStatus := "reconciling", "reconciling"
		if gatewayStatus == "failed" || backendStatus == "failed" || tlsStatus == "failed" {
			exposureStatus, domainStatus, eventType = "failed", "failed", "exposure.conditions_failed.v1"
		} else if gatewayStatus == "ready" && backendStatus == "ready" && (tlsStatus == "ready" || tlsStatus == "not_applicable") {
			exposureStatus, domainStatus, eventType = "gateway_ready", "gateway_ready", "exposure.gateway_ready.v1"
		}
		if _, err = tx.Exec(ctx, `UPDATE exposures SET status=$2,failure_code=CASE WHEN $2='failed' THEN 'EXPOSURE_CONDITION_FAILED' ELSE NULL END,failure_message=CASE WHEN $2='failed' THEN 'Gateway, Backend or TLS condition rejected' ELSE NULL END,updated_at=now(),resource_version=resource_version+1 WHERE id=$1 AND status='provisioning'`, exposureID, exposureStatus); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE domain_bindings SET status=$2,gateway_status=$3,backend_status=$4,tls_status=$5,diagnostics=$6,last_reconciled_at=now(),updated_at=now(),resource_version=resource_version+1 WHERE id=$1`, domainID, domainStatus, gatewayStatus, backendStatus, tlsStatus, diagnostics); err != nil {
			return err
		}
		if protocol == "https" {
			if _, err = tx.Exec(ctx, `UPDATE certificates SET status=$2,updated_at=now() WHERE domain_binding_id=$1`, domainID, tlsStatus); err != nil {
				return err
			}
		}
	} else {
		eventType = "exposure.gateway_failed.v1"
		if _, err = tx.Exec(ctx, `UPDATE exposures SET status='failed',failure_code='APPLY_EXPOSURE_FAILED',failure_message='Agent rejected Gateway apply',updated_at=now(),resource_version=resource_version+1 WHERE id=$1 AND status='provisioning'`, exposureID); err != nil {
			return err
		}
		diagnostics := json.RawMessage(`{"code":"APPLY_EXPOSURE_FAILED"}`)
		if _, err = tx.Exec(ctx, `UPDATE domain_bindings SET status='failed',gateway_status='failed',backend_status='failed',diagnostics=$2,updated_at=now(),resource_version=resource_version+1 WHERE id=$1`, domainID, diagnostics); err != nil {
			return err
		}
	}
	payload := map[string]any{"command_id": command.ID, "status": status}
	if len(inputError) > 0 {
		payload["error"] = json.RawMessage(inputError)
	}
	encoded, _ := json.Marshal(payload)
	_, err = tx.Exec(ctx, `INSERT INTO outbox_events(event_id,aggregate_type,aggregate_id,event_type,payload) VALUES($1,'exposure',$2,$3,$4)`, uuid.NewString(), exposureID, eventType, encoded)
	return err
}

func exposureConditionStatus(value any, fallback string) string {
	text, _ := value.(string)
	switch text {
	case "pending", "ready", "failed", "not_applicable":
		return text
	default:
		return fallback
	}
}

func exposureConditionReason(value any) string {
	text, _ := value.(string)
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 64 {
		return "Unknown"
	}
	for _, char := range text {
		if !(char == '-' || char == '_' || char == '.' || char >= '0' && char <= '9' || char >= 'A' && char <= 'Z' || char >= 'a' && char <= 'z') {
			return "Unknown"
		}
	}
	return text
}
