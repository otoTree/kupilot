package agentcommands

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
)

type KubernetesVolumeApplier struct {
	Client  kubernetes.Interface
	Timeout time.Duration
}

type applyVolumePayload struct {
	VolumeID     string `json:"volume_id"`
	PVCName      string `json:"pvc_name"`
	StorageClass string `json:"storage_class"`
	Capacity     int64  `json:"capacity_bytes"`
	AccessMode   string `json:"access_mode"`
}

type bindExistingVolumePayload struct {
	VolumeID   string `json:"volume_id"`
	PVCName    string `json:"pvc_name"`
	Capacity   int64  `json:"capacity_bytes"`
	AccessMode string `json:"access_mode"`
}

type expandVolumePayload struct {
	VolumeID string `json:"volume_id"`
	PVCName  string `json:"pvc_name"`
	Capacity int64  `json:"capacity_bytes"`
}

type deleteVolumePayload struct {
	VolumeID string `json:"volume_id"`
	PVCName  string `json:"pvc_name"`
	ClaimUID string `json:"claim_uid"`
}

func (a KubernetesVolumeApplier) ApplyVolume(namespace string, payload json.RawMessage) (json.RawMessage, error) {
	if a.Client == nil {
		return nil, fmt.Errorf("volume executor is not configured")
	}
	if !namespacePattern.MatchString(namespace) || !strings.HasPrefix(namespace, "kupilot-") {
		return nil, fmt.Errorf("target namespace is outside the managed boundary")
	}
	var input applyVolumePayload
	decoder := json.NewDecoder(strings.NewReader(string(payload)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || !validApplyVolumePayload(input) {
		return nil, fmt.Errorf("invalid volume payload")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return nil, fmt.Errorf("invalid volume payload")
	}
	timeout := a.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	ns, err := a.Client.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
	if err != nil || ns.Labels["kupilot.io/managed"] != "true" {
		return nil, fmt.Errorf("target namespace is not managed")
	}
	mode := corev1.ReadWriteOnce
	if input.AccessMode == "RWX" {
		mode = corev1.ReadWriteMany
	}
	pvc := corev1.PersistentVolumeClaim{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "PersistentVolumeClaim"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      input.PVCName,
			Namespace: namespace,
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": "kubepilot",
				"kupilot.io/volume-id":         input.VolumeID,
			},
		},
		Spec: corev1.PersistentVolumeClaimSpec{
			StorageClassName: &input.StorageClass,
			AccessModes:      []corev1.PersistentVolumeAccessMode{mode},
			Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{
				corev1.ResourceStorage: *resource.NewQuantity(input.Capacity, resource.BinarySI),
			}},
		},
	}
	raw, err := json.Marshal(pvc)
	if err != nil {
		return nil, fmt.Errorf("encode PVC apply: %w", err)
	}
	force := true
	applied, err := a.Client.CoreV1().PersistentVolumeClaims(namespace).Patch(ctx, input.PVCName, types.ApplyPatchType, raw, metav1.PatchOptions{FieldManager: "kubepilot-agent", Force: &force})
	if err != nil {
		return nil, fmt.Errorf("apply PVC: %w", err)
	}
	for applied.Status.Phase != corev1.ClaimBound {
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("wait PVC Bound: %w", ctx.Err())
		case <-time.After(250 * time.Millisecond):
		}
		applied, err = a.Client.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, input.PVCName, metav1.GetOptions{})
		if err != nil {
			return nil, fmt.Errorf("read PVC status: %w", err)
		}
	}
	return json.Marshal(map[string]any{
		"volume_id":       input.VolumeID,
		"status":          "bound",
		"capacity_bytes":  input.Capacity,
		"access_mode":     input.AccessMode,
		"claim_uid":       string(applied.UID),
		"execution_count": 1,
	})
}

func validApplyVolumePayload(input applyVolumePayload) bool {
	return uuid.Validate(input.VolumeID) == nil &&
		namespacePattern.MatchString(input.PVCName) &&
		namespacePattern.MatchString(input.StorageClass) &&
		input.Capacity > 0 &&
		(input.AccessMode == "RWO" || input.AccessMode == "RWX")
}

func (a KubernetesVolumeApplier) BindExistingVolume(namespace string, payload json.RawMessage) (json.RawMessage, error) {
	if a.Client == nil {
		return nil, fmt.Errorf("volume executor is not configured")
	}
	if !namespacePattern.MatchString(namespace) || !strings.HasPrefix(namespace, "kupilot-") {
		return nil, fmt.Errorf("target namespace is outside the managed boundary")
	}
	var input bindExistingVolumePayload
	decoder := json.NewDecoder(strings.NewReader(string(payload)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || !validBindExistingVolumePayload(input) {
		return nil, fmt.Errorf("invalid existing volume payload")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return nil, fmt.Errorf("invalid existing volume payload")
	}
	timeout := a.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	ns, err := a.Client.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
	if err != nil || ns.Labels["kupilot.io/managed"] != "true" {
		return nil, fmt.Errorf("target namespace is not managed")
	}
	claim, err := a.Client.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, input.PVCName, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("read existing PVC: %w", err)
	}
	if claim.Status.Phase != corev1.ClaimBound {
		return nil, fmt.Errorf("existing PVC is not Bound")
	}
	wantedMode := corev1.ReadWriteOnce
	if input.AccessMode == "RWX" {
		wantedMode = corev1.ReadWriteMany
	}
	modeFound := false
	for _, mode := range claim.Spec.AccessModes {
		if mode == wantedMode {
			modeFound = true
		}
	}
	if !modeFound {
		return nil, fmt.Errorf("existing PVC access mode is incompatible")
	}
	capacity := claim.Status.Capacity.Storage().Value()
	if capacity < input.Capacity {
		return nil, fmt.Errorf("existing PVC capacity is smaller than requested")
	}
	return json.Marshal(map[string]any{
		"volume_id": input.VolumeID, "status": "bound", "capacity_bytes": capacity,
		"access_mode": input.AccessMode, "claim_uid": string(claim.UID), "execution_count": 1,
	})
}

func validBindExistingVolumePayload(input bindExistingVolumePayload) bool {
	return uuid.Validate(input.VolumeID) == nil && namespacePattern.MatchString(input.PVCName) && input.Capacity > 0 && (input.AccessMode == "RWO" || input.AccessMode == "RWX")
}

func (a KubernetesVolumeApplier) ExpandVolume(namespace string, payload json.RawMessage) (json.RawMessage, error) {
	if a.Client == nil {
		return nil, fmt.Errorf("volume executor is not configured")
	}
	if !namespacePattern.MatchString(namespace) || !strings.HasPrefix(namespace, "kupilot-") {
		return nil, fmt.Errorf("target namespace is outside the managed boundary")
	}
	var input expandVolumePayload
	decoder := json.NewDecoder(strings.NewReader(string(payload)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || uuid.Validate(input.VolumeID) != nil || !namespacePattern.MatchString(input.PVCName) || input.Capacity < 1 {
		return nil, fmt.Errorf("invalid volume expansion payload")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return nil, fmt.Errorf("invalid volume expansion payload")
	}
	timeout := a.Timeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	ns, err := a.Client.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
	if err != nil || ns.Labels["kupilot.io/managed"] != "true" {
		return nil, fmt.Errorf("target namespace is not managed")
	}
	claim, err := a.Client.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, input.PVCName, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("read PVC before expansion: %w", err)
	}
	if claim.Labels["kupilot.io/volume-id"] != input.VolumeID {
		return nil, fmt.Errorf("PVC is not owned by the requested volume")
	}
	if current := claim.Spec.Resources.Requests.Storage().Value(); input.Capacity <= current {
		return nil, fmt.Errorf("PVC capacity cannot shrink or remain unchanged")
	}
	quantity := resource.NewQuantity(input.Capacity, resource.BinarySI)
	raw, _ := json.Marshal(map[string]any{
		"metadata": map[string]any{"resourceVersion": claim.ResourceVersion},
		"spec":     map[string]any{"resources": map[string]any{"requests": map[string]string{"storage": quantity.String()}}},
	})
	if _, err = a.Client.CoreV1().PersistentVolumeClaims(namespace).Patch(ctx, input.PVCName, types.MergePatchType, raw, metav1.PatchOptions{FieldManager: "kubepilot-agent"}); err != nil {
		return nil, fmt.Errorf("expand PVC: %w", err)
	}
	for {
		claim, err = a.Client.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, input.PVCName, metav1.GetOptions{})
		if err == nil && claim.Status.Capacity.Storage().Value() >= input.Capacity {
			break
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("wait PVC expanded capacity: %w", ctx.Err())
		case <-time.After(250 * time.Millisecond):
		}
	}
	return json.Marshal(map[string]any{"volume_id": input.VolumeID, "status": "expanded", "capacity_bytes": claim.Status.Capacity.Storage().Value(), "execution_count": 1})
}

func (a KubernetesVolumeApplier) DeleteVolume(namespace string, payload json.RawMessage) (json.RawMessage, error) {
	if a.Client == nil {
		return nil, fmt.Errorf("volume executor is not configured")
	}
	if !namespacePattern.MatchString(namespace) || !strings.HasPrefix(namespace, "kupilot-") {
		return nil, fmt.Errorf("target namespace is outside the managed boundary")
	}
	var input deleteVolumePayload
	decoder := json.NewDecoder(strings.NewReader(string(payload)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || uuid.Validate(input.VolumeID) != nil || !namespacePattern.MatchString(input.PVCName) || uuid.Validate(input.ClaimUID) != nil {
		return nil, fmt.Errorf("invalid volume deletion payload")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return nil, fmt.Errorf("invalid volume deletion payload")
	}
	timeout := a.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	ns, err := a.Client.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
	if err != nil || ns.Labels["kupilot.io/managed"] != "true" {
		return nil, fmt.Errorf("target namespace is not managed")
	}
	claim, err := a.Client.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, input.PVCName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return json.Marshal(map[string]any{"volume_id": input.VolumeID, "status": "deleted", "execution_count": 1})
	}
	if err != nil {
		return nil, fmt.Errorf("read PVC before deletion: %w", err)
	}
	if claim.Labels["kupilot.io/volume-id"] != input.VolumeID || string(claim.UID) != input.ClaimUID {
		return nil, fmt.Errorf("PVC identity does not match the retained binding")
	}
	uid := types.UID(input.ClaimUID)
	propagation := metav1.DeletePropagationBackground
	if err = a.Client.CoreV1().PersistentVolumeClaims(namespace).Delete(ctx, input.PVCName, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}, PropagationPolicy: &propagation}); err != nil && !apierrors.IsNotFound(err) {
		return nil, fmt.Errorf("delete retained PVC: %w", err)
	}
	for {
		_, err = a.Client.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, input.PVCName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("observe retained PVC deletion: %w", err)
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("wait retained PVC deletion: %w", ctx.Err())
		case <-time.After(250 * time.Millisecond):
		}
	}
	return json.Marshal(map[string]any{"volume_id": input.VolumeID, "status": "deleted", "execution_count": 1})
}
