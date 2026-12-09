package httpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/platform"
)

type domainStore interface {
	ListCredentialProfiles(context.Context, identity.Principal) ([]platform.CredentialProfile, error)
	CreateCredentialProfile(context.Context, identity.Principal, string, string, string, platform.Command) (platform.CredentialProfile, error)
	ListHosts(context.Context, identity.Principal) ([]platform.Host, error)
	CreateHost(context.Context, identity.Principal, platform.Host, platform.Command) (platform.Host, error)
	ListClusters(context.Context, identity.Principal) ([]platform.Cluster, error)
	CreateCluster(context.Context, identity.Principal, platform.Cluster, []string, platform.Command) (platform.Cluster, platform.Operation, error)
	GetProvisioningTask(context.Context, identity.Principal, string) (platform.ProvisioningTask, error)
	ListArtifacts(context.Context, identity.Principal, string) ([]platform.Artifact, error)
	CreateArtifact(context.Context, identity.Principal, platform.Artifact, platform.Command) (platform.Artifact, error)
	ListReleases(context.Context, identity.Principal, string) ([]platform.Release, error)
	GetReleaseObservation(context.Context, identity.Principal, string) (platform.ReleaseObservation, error)
	CreateReleaseLogRequest(context.Context, identity.Principal, string, platform.ReleaseLogRequest, platform.Command) (platform.ReleaseLogSubmission, error)
	GetReleaseLogRequest(context.Context, identity.Principal, string, string) (platform.ReleaseLogView, error)
	SetReleaseWindow(context.Context, identity.Principal, string, time.Time, time.Time, int64, platform.Command) (platform.ReleaseWindow, error)
	CreateTestVerification(context.Context, identity.Principal, string, string, string, json.RawMessage, platform.Command) (platform.TestVerification, error)
	ListTestVerifications(context.Context, identity.Principal, string) ([]platform.TestVerification, error)
	CreateRelease(context.Context, identity.Principal, platform.Release, platform.Command) (platform.Release, error)
	TransitionRelease(context.Context, identity.Principal, string, string, platform.Command) (platform.Release, error)
	PauseRelease(context.Context, identity.Principal, string, string, platform.Command) (platform.Release, error)
	ResumeRelease(context.Context, identity.Principal, string, platform.Command) (platform.Release, error)
	CompleteRelease(context.Context, identity.Principal, string, platform.Command) (platform.ReleaseReport, error)
	GetReleaseReport(context.Context, identity.Principal, string) (platform.ReleaseReport, error)
	CreatePlacementTarget(context.Context, identity.Principal, platform.PlacementTarget, platform.Command) (platform.PlacementTarget, error)
	ListPlacementTargets(context.Context, identity.Principal, string, platform.ResourceRequest, json.RawMessage, bool) ([]platform.PlacementTarget, error)
	UpsertQuotaPolicy(context.Context, identity.Principal, string, platform.ResourceRequest, int64, platform.Command) (platform.QuotaPolicy, error)
	GetQuotaPolicy(context.Context, identity.Principal, string) (platform.QuotaPolicy, error)
	ListApprovals(context.Context, identity.Principal) ([]platform.Approval, error)
	DecideApproval(context.Context, identity.Principal, string, string, string, platform.Command) (platform.Approval, error)
	ListExposures(context.Context, identity.Principal, string) ([]platform.Exposure, error)
	CreateExposure(context.Context, identity.Principal, platform.Exposure, string, platform.Command) (platform.Exposure, platform.DomainBinding, error)
	PublishExposure(context.Context, identity.Principal, string, platform.Command) (platform.ExposureSubmission, error)
	GetExposureStatus(context.Context, identity.Principal, string) (platform.ExposureStatus, error)
	VerifyDomainOwnership(context.Context, identity.Principal, string, platform.Command) (platform.DomainBinding, error)
	CreateStorageProfile(context.Context, identity.Principal, string, platform.StorageProfile, platform.Command) (platform.StorageProfile, error)
	ListStorageProfiles(context.Context, identity.Principal, string) ([]platform.StorageProfile, error)
	ListVolumes(context.Context, identity.Principal, string, string) ([]platform.ApplicationVolume, error)
	CreateVolume(context.Context, identity.Principal, platform.ApplicationVolume, platform.Command) (platform.ApplicationVolume, error)
	ProvisionVolume(context.Context, identity.Principal, string, platform.Command) (platform.VolumeSubmission, error)
	ExpandVolume(context.Context, identity.Principal, string, int64, int64, platform.Command) (platform.VolumeSubmission, error)
	DetachVolume(context.Context, identity.Principal, string, int64, platform.Command) (platform.ApplicationVolume, error)
	DeleteVolume(context.Context, identity.Principal, string, string, int64, platform.Command) (platform.VolumeSubmission, error)
}

func (s *Server) operatorPlacementTargets(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	if r.Method == http.MethodGet {
		items, err := store.ListPlacementTargets(r.Context(), p, r.URL.Query().Get("environment_id"), platform.ResourceRequest{}, nil, true)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		writeData(w, r, http.StatusOK, map[string]any{"items": items})
		return
	}
	var input platform.PlacementTarget
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := store.CreatePlacementTarget(r.Context(), p, input, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, item.ResourceVersion))
	writeData(w, r, http.StatusCreated, item)
}

func (s *Server) placementTargets(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	request, err := resourceRequestFromQuery(r)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	required := json.RawMessage(r.URL.Query().Get("required_capabilities"))
	items, err := store.ListPlacementTargets(r.Context(), p, r.URL.Query().Get("environment_id"), request, required, false)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) operatorQuota(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	environmentID := r.PathValue("environmentID")
	if r.Method == http.MethodGet {
		item, err := store.GetQuotaPolicy(r.Context(), p, environmentID)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		w.Header().Set("ETag", fmt.Sprintf(`"%d"`, item.ResourceVersion))
		writeData(w, r, http.StatusOK, item)
		return
	}
	var input struct {
		Limit platform.ResourceRequest `json:"limit"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	expectedVersion := int64(0)
	if r.Header.Get("If-Match") != "" {
		var err error
		expectedVersion, err = parseIfMatch(r.Header.Get("If-Match"))
		if err != nil {
			s.writeError(w, r, err)
			return
		}
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := store.UpsertQuotaPolicy(r.Context(), p, environmentID, input.Limit, expectedVersion, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, item.ResourceVersion))
	writeData(w, r, http.StatusOK, item)
}

func (s *Server) quota(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	item, err := store.GetQuotaPolicy(r.Context(), p, r.PathValue("environmentID"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, item.ResourceVersion))
	writeData(w, r, http.StatusOK, item)
}

func resourceRequestFromQuery(r *http.Request) (platform.ResourceRequest, error) {
	parse := func(name string) (int64, error) {
		value := r.URL.Query().Get(name)
		if value == "" {
			return 0, nil
		}
		parsed, err := strconv.ParseInt(value, 10, 64)
		if err != nil || parsed < 0 {
			return 0, fmt.Errorf("%w: %s must be a non-negative integer", platform.ErrInvalidInput, name)
		}
		return parsed, nil
	}
	cpu, err := parse("cpu_millis")
	if err != nil {
		return platform.ResourceRequest{}, err
	}
	memory, err := parse("memory_bytes")
	if err != nil {
		return platform.ResourceRequest{}, err
	}
	replicas, err := parse("replicas")
	if err != nil || replicas > int64(^uint(0)>>1) {
		return platform.ResourceRequest{}, fmt.Errorf("%w: replicas must be a non-negative integer", platform.ErrInvalidInput)
	}
	return platform.ResourceRequest{CPUMillis: cpu, MemoryBytes: memory, Replicas: int(replicas)}, nil
}

func (s *Server) domains(w http.ResponseWriter, r *http.Request) (domainStore, identity.Principal, bool) {
	p, ok := principal(w, r)
	if !ok {
		return nil, p, false
	}
	store, ok := s.store.(domainStore)
	if !ok {
		s.writeError(w, r, fmt.Errorf("domain store is not configured"))
		return nil, p, false
	}
	return store, p, true
}

func (s *Server) credentialProfiles(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	if r.Method == http.MethodGet {
		items, err := store.ListCredentialProfiles(r.Context(), p)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		writeData(w, r, http.StatusOK, map[string]any{"items": items})
		return
	}
	var input struct {
		Name      string `json:"name"`
		Type      string `json:"type"`
		SecretRef string `json:"secret_ref"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := store.CreateCredentialProfile(r.Context(), p, input.Name, input.Type, input.SecretRef, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusCreated, item)
}

func (s *Server) hosts(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	if r.Method == http.MethodGet {
		items, err := store.ListHosts(r.Context(), p)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		writeData(w, r, http.StatusOK, map[string]any{"items": items})
		return
	}
	var input platform.Host
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := store.CreateHost(r.Context(), p, input, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusCreated, item)
}

func (s *Server) clusters(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	if r.Method == http.MethodGet {
		items, err := store.ListClusters(r.Context(), p)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		writeData(w, r, http.StatusOK, map[string]any{"items": items})
		return
	}
	var input struct {
		Name              string   `json:"name"`
		Distribution      string   `json:"distribution"`
		KubernetesVersion string   `json:"kubernetes_version"`
		Region            string   `json:"region"`
		HostIDs           []string `json:"host_ids"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, operation, err := store.CreateCluster(r.Context(), p, platform.Cluster{Name: input.Name, Distribution: input.Distribution, KubernetesVersion: input.KubernetesVersion, Region: input.Region}, input.HostIDs, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusAccepted, map[string]any{"cluster": item, "operation": operation})
}

func (s *Server) provisioningTask(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	item, err := store.GetProvisioningTask(r.Context(), p, r.PathValue("taskID"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusOK, item)
}

func (s *Server) artifacts(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	if r.Method == http.MethodGet {
		items, err := store.ListArtifacts(r.Context(), p, r.URL.Query().Get("application_id"))
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		writeData(w, r, http.StatusOK, map[string]any{"items": items})
		return
	}
	var input platform.Artifact
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := store.CreateArtifact(r.Context(), p, input, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusCreated, item)
}

func (s *Server) releases(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	if r.Method == http.MethodGet {
		items, err := store.ListReleases(r.Context(), p, r.URL.Query().Get("application_id"))
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		writeData(w, r, http.StatusOK, map[string]any{"items": items})
		return
	}
	var input platform.Release
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := store.CreateRelease(r.Context(), p, input, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusCreated, item)
}

func (s *Server) releaseAction(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	action := strings.TrimPrefix(r.PathValue("action"), ":")
	if action != "submit" && action != "execute" && action != "rollback" && action != "pause" && action != "resume" && action != "complete" {
		writeAPIError(w, r, http.StatusNotFound, "NOT_FOUND", "resource not found")
		return
	}
	var input map[string]any
	if r.ContentLength > 0 {
		if err := decodeJSON(w, r, &input); err != nil {
			s.writeError(w, r, err)
			return
		}
	} else {
		input = map[string]any{}
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if action == "pause" {
		reason, _ := input["reason"].(string)
		item, pauseErr := store.PauseRelease(r.Context(), p, r.PathValue("releaseID"), reason, cmd)
		if pauseErr != nil {
			s.writeError(w, r, pauseErr)
			return
		}
		writeData(w, r, http.StatusOK, item)
		return
	}
	if action == "resume" {
		item, resumeErr := store.ResumeRelease(r.Context(), p, r.PathValue("releaseID"), cmd)
		if resumeErr != nil {
			s.writeError(w, r, resumeErr)
			return
		}
		writeData(w, r, http.StatusOK, item)
		return
	}
	if action == "complete" {
		report, completeErr := store.CompleteRelease(r.Context(), p, r.PathValue("releaseID"), cmd)
		if completeErr != nil {
			s.writeError(w, r, completeErr)
			return
		}
		writeData(w, r, http.StatusCreated, report)
		return
	}
	item, err := store.TransitionRelease(r.Context(), p, r.PathValue("releaseID"), action, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	status := http.StatusOK
	if action == "rollback" {
		status = http.StatusCreated
	}
	writeData(w, r, status, item)
}

func (s *Server) releaseReport(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	report, err := store.GetReleaseReport(r.Context(), p, r.PathValue("releaseID"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusOK, report)
}

func (s *Server) releaseObservation(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	item, err := store.GetReleaseObservation(r.Context(), p, r.PathValue("releaseID"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusOK, item)
}

func (s *Server) releaseLogs(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	releaseID := r.PathValue("releaseID")
	if r.Method == http.MethodGet {
		item, err := store.GetReleaseLogRequest(r.Context(), p, releaseID, r.PathValue("requestID"))
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		writeData(w, r, http.StatusOK, item)
		return
	}
	var input platform.ReleaseLogRequest
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := store.CreateReleaseLogRequest(r.Context(), p, releaseID, input, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusAccepted, item)
}

func (s *Server) releaseWindow(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	var input struct {
		Start time.Time `json:"start"`
		End   time.Time `json:"end"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	expectedVersion, err := parseIfMatch(r.Header.Get("If-Match"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	window, err := store.SetReleaseWindow(r.Context(), p, r.PathValue("releaseID"), input.Start, input.End, expectedVersion, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, window.ResourceVersion))
	writeData(w, r, http.StatusOK, window)
}

func (s *Server) testVerifications(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	releaseID := r.PathValue("releaseID")
	if r.Method == http.MethodGet {
		items, err := store.ListTestVerifications(r.Context(), p, releaseID)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		writeData(w, r, http.StatusOK, map[string]any{"items": items})
		return
	}
	var input struct {
		Result   string          `json:"result"`
		Comment  string          `json:"comment"`
		Evidence json.RawMessage `json:"evidence"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	verification, err := store.CreateTestVerification(r.Context(), p, releaseID, input.Result, input.Comment, input.Evidence, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusCreated, verification)
}

func (s *Server) approvals(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	items, err := store.ListApprovals(r.Context(), p)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) approvalDecision(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	var input struct {
		Decision string `json:"decision"`
		Comment  string `json:"comment"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := store.DecideApproval(r.Context(), p, r.PathValue("approvalID"), input.Decision, input.Comment, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusOK, item)
}

func (s *Server) exposures(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	if r.Method == http.MethodGet {
		items, err := store.ListExposures(r.Context(), p, r.URL.Query().Get("application_id"))
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		writeData(w, r, http.StatusOK, map[string]any{"items": items})
		return
	}
	var input struct {
		ApplicationID string `json:"application_id"`
		EnvironmentID string `json:"environment_id"`
		Type          string `json:"type"`
		Protocol      string `json:"protocol"`
		ServicePort   int    `json:"service_port"`
		FQDN          string `json:"fqdn"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, domain, err := store.CreateExposure(r.Context(), p, platform.Exposure{ApplicationID: input.ApplicationID, EnvironmentID: input.EnvironmentID, Type: input.Type, Protocol: input.Protocol, ServicePort: input.ServicePort}, input.FQDN, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusCreated, map[string]any{"exposure": item, "domain": domain})
}

func (s *Server) exposureStatus(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	item, err := store.GetExposureStatus(r.Context(), p, r.PathValue("exposureID"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusOK, item)
}

func (s *Server) publishExposure(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	input := map[string]any{}
	if r.ContentLength > 0 {
		if err := decodeJSON(w, r, &input); err != nil {
			s.writeError(w, r, err)
			return
		}
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := store.PublishExposure(r.Context(), p, r.PathValue("exposureID"), cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusAccepted, item)
}

func (s *Server) verifyDomainOwnership(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	cmd, err := commandFrom(r, map[string]any{})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := store.VerifyDomainOwnership(r.Context(), p, r.PathValue("exposureID"), cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusOK, item)
}

func (s *Server) volumes(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	if r.Method == http.MethodGet {
		items, err := store.ListVolumes(r.Context(), p, r.URL.Query().Get("application_id"), r.URL.Query().Get("environment_id"))
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		writeData(w, r, http.StatusOK, map[string]any{"items": items})
		return
	}
	var input platform.ApplicationVolume
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	if strings.EqualFold(input.AccessMode, "RWO") && r.URL.Query().Get("replicas") != "" {
		replicas, _ := strconv.Atoi(r.URL.Query().Get("replicas"))
		if replicas > 1 {
			s.writeError(w, r, fmt.Errorf("%w: RWO volume cannot be mounted by multiple replicas", platform.ErrInvalidInput))
			return
		}
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := store.CreateVolume(r.Context(), p, input, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusCreated, item)
}

func (s *Server) storageProfiles(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	items, err := store.ListStorageProfiles(r.Context(), p, r.URL.Query().Get("environment_id"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) operatorStorageProfiles(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	var input struct {
		ClusterID      string   `json:"cluster_id"`
		Name           string   `json:"name"`
		DisplayName    string   `json:"display_name"`
		StorageClass   string   `json:"storage_class"`
		AccessModes    []string `json:"access_modes"`
		AllowExpansion bool     `json:"allow_expansion"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := store.CreateStorageProfile(r.Context(), p, input.ClusterID, platform.StorageProfile{
		Name: input.Name, DisplayName: input.DisplayName, StorageClass: input.StorageClass,
		AccessModes: input.AccessModes, AllowExpansion: input.AllowExpansion,
	}, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, item.ResourceVersion))
	writeData(w, r, http.StatusCreated, item)
}

func (s *Server) provisionVolume(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	cmd, err := commandFrom(r, map[string]any{})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := store.ProvisionVolume(r.Context(), p, r.PathValue("volumeID"), cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeData(w, r, http.StatusAccepted, item)
}

func (s *Server) expandVolume(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	var input struct {
		CapacityBytes int64 `json:"capacity_bytes"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	expectedVersion, err := parseIfMatch(r.Header.Get("If-Match"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := store.ExpandVolume(r.Context(), p, r.PathValue("volumeID"), input.CapacityBytes, expectedVersion, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, item.Volume.ResourceVersion))
	writeData(w, r, http.StatusAccepted, item)
}

func (s *Server) detachVolume(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	expectedVersion, err := parseIfMatch(r.Header.Get("If-Match"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	cmd, err := commandFrom(r, map[string]any{})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := store.DetachVolume(r.Context(), p, r.PathValue("volumeID"), expectedVersion, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, item.ResourceVersion))
	writeData(w, r, http.StatusOK, item)
}

func (s *Server) deleteVolume(w http.ResponseWriter, r *http.Request) {
	store, p, ok := s.domains(w, r)
	if !ok {
		return
	}
	var input struct {
		ConfirmationName string `json:"confirmation_name"`
	}
	if err := decodeJSON(w, r, &input); err != nil {
		s.writeError(w, r, err)
		return
	}
	expectedVersion, err := parseIfMatch(r.Header.Get("If-Match"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	cmd, err := commandFrom(r, input)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	item, err := store.DeleteVolume(r.Context(), p, r.PathValue("volumeID"), input.ConfirmationName, expectedVersion, cmd)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"%d"`, item.Volume.ResourceVersion))
	writeData(w, r, http.StatusAccepted, item)
}
