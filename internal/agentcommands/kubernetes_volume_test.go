package agentcommands

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	typedfake "k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestKubernetesVolumeApplierUsesNamespaceScopedSSAAndWaitsForBound(t *testing.T) {
	namespace := "kupilot-volume"
	client := typedfake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace, Labels: map[string]string{"kupilot.io/managed": "true"}}})
	var applied *corev1.PersistentVolumeClaim
	client.Fake.PrependReactor("patch", "persistentvolumeclaims", func(action ktesting.Action) (bool, runtime.Object, error) {
		patch := action.(ktesting.PatchAction)
		if patch.GetNamespace() != namespace || patch.GetPatchType() != types.ApplyPatchType {
			t.Fatalf("PVC apply escaped namespace or SSA: namespace=%s type=%s", patch.GetNamespace(), patch.GetPatchType())
		}
		applied = &corev1.PersistentVolumeClaim{}
		if err := json.Unmarshal(patch.GetPatch(), applied); err != nil {
			t.Fatal(err)
		}
		applied.UID = types.UID(uuid.NewString())
		applied.Status.Phase = corev1.ClaimBound
		return true, applied.DeepCopy(), nil
	})
	volumeID := uuid.NewString()
	payload, _ := json.Marshal(applyVolumePayload{VolumeID: volumeID, PVCName: "data-claim", StorageClass: "standard", Capacity: 1 << 30, AccessMode: "RWO"})
	result, err := (KubernetesVolumeApplier{Client: client, Timeout: time.Second}).ApplyVolume(namespace, payload)
	if err != nil {
		t.Fatal(err)
	}
	if applied == nil || applied.Spec.StorageClassName == nil || *applied.Spec.StorageClassName != "standard" || applied.Spec.AccessModes[0] != corev1.ReadWriteOnce || applied.Spec.Resources.Requests.Storage().Value() != 1<<30 {
		t.Fatalf("unexpected applied PVC: %+v", applied)
	}
	if !strings.Contains(string(result), `"status":"bound"`) || strings.Contains(string(result), namespace) {
		t.Fatalf("unsafe or incomplete volume result: %s", result)
	}
}

func TestKubernetesVolumeApplierRejectsUnmanagedNamespaceAndUnknownPayloadFields(t *testing.T) {
	client := typedfake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "kupilot-volume"}})
	payload := []byte(`{"volume_id":"` + uuid.NewString() + `","pvc_name":"data","storage_class":"standard","capacity_bytes":1024,"access_mode":"RWO"}`)
	if _, err := (KubernetesVolumeApplier{Client: client}).ApplyVolume("kupilot-volume", payload); err == nil || !strings.Contains(err.Error(), "not managed") {
		t.Fatalf("unmanaged Namespace was accepted: %v", err)
	}
	client = typedfake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "kupilot-volume", Labels: map[string]string{"kupilot.io/managed": "true"}}})
	payload = append(payload[:len(payload)-1], []byte(`,"namespace":"kupilot-system"}`)...)
	if _, err := (KubernetesVolumeApplier{Client: client}).ApplyVolume("kupilot-volume", payload); err == nil || !strings.Contains(err.Error(), "invalid") {
		t.Fatalf("unknown payload field was accepted: %v", err)
	}
}

func TestKubernetesVolumeApplierValidatesExistingBoundClaim(t *testing.T) {
	namespace := "kupilot-existing"
	claim := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "shared-data", Namespace: namespace, UID: types.UID(uuid.NewString())},
		Spec:       corev1.PersistentVolumeClaimSpec{AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteMany}},
		Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound, Capacity: corev1.ResourceList{
			corev1.ResourceStorage: resource.MustParse("2Gi"),
		}},
	}
	client := typedfake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace, Labels: map[string]string{"kupilot.io/managed": "true"}}}, claim)
	payload, _ := json.Marshal(bindExistingVolumePayload{VolumeID: uuid.NewString(), PVCName: claim.Name, Capacity: 1 << 30, AccessMode: "RWX"})
	result, err := (KubernetesVolumeApplier{Client: client}).BindExistingVolume(namespace, payload)
	if err != nil || !strings.Contains(string(result), `"status":"bound"`) || strings.Contains(string(result), namespace) {
		t.Fatalf("existing claim validation failed or leaked namespace: result=%s err=%v", result, err)
	}
	payload, _ = json.Marshal(bindExistingVolumePayload{VolumeID: uuid.NewString(), PVCName: claim.Name, Capacity: 3 << 30, AccessMode: "RWX"})
	if _, err = (KubernetesVolumeApplier{Client: client}).BindExistingVolume(namespace, payload); err == nil || !strings.Contains(err.Error(), "smaller") {
		t.Fatalf("undersized existing claim was accepted: %v", err)
	}
}

func TestKubernetesVolumeApplierExpandsOwnedClaimAndRejectsShrink(t *testing.T) {
	namespace, volumeID := "kupilot-expand", uuid.NewString()
	claim := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "data", Namespace: namespace, Labels: map[string]string{"kupilot.io/volume-id": volumeID}},
		Spec: corev1.PersistentVolumeClaimSpec{Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{
			corev1.ResourceStorage: resource.MustParse("1Gi"),
		}}},
		Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound, Capacity: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")}},
	}
	client := typedfake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace, Labels: map[string]string{"kupilot.io/managed": "true"}}}, claim)
	client.Fake.PrependReactor("patch", "persistentvolumeclaims", func(action ktesting.Action) (bool, runtime.Object, error) {
		patch := action.(ktesting.PatchAction)
		if patch.GetPatchType() != types.MergePatchType || patch.GetNamespace() != namespace {
			t.Fatalf("PVC expansion escaped namespace or bounded merge patch")
		}
		var applied struct {
			Spec struct {
				Resources corev1.VolumeResourceRequirements `json:"resources"`
			} `json:"spec"`
		}
		if err := json.Unmarshal(patch.GetPatch(), &applied); err != nil {
			t.Fatal(err)
		}
		updated := claim.DeepCopy()
		updated.Spec.Resources = applied.Spec.Resources
		updated.Status.Capacity = corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("2Gi")}
		if err := client.Tracker().Update(corev1.SchemeGroupVersion.WithResource("persistentvolumeclaims"), updated, namespace); err != nil {
			t.Fatal(err)
		}
		return true, updated, nil
	})
	applier := KubernetesVolumeApplier{Client: client, Timeout: time.Second}
	payload, _ := json.Marshal(expandVolumePayload{VolumeID: volumeID, PVCName: claim.Name, Capacity: 2 << 30})
	result, err := applier.ExpandVolume(namespace, payload)
	if err != nil || !strings.Contains(string(result), `"status":"expanded"`) {
		t.Fatalf("PVC expansion failed: result=%s err=%v", result, err)
	}
	payload, _ = json.Marshal(expandVolumePayload{VolumeID: volumeID, PVCName: claim.Name, Capacity: 1 << 30})
	if _, err = applier.ExpandVolume(namespace, payload); err == nil || !strings.Contains(err.Error(), "shrink") {
		t.Fatalf("PVC shrink was accepted: %v", err)
	}
}

func TestKubernetesVolumeApplierDeletesOnlyMatchingOwnedClaim(t *testing.T) {
	namespace, volumeID, claimUID := "kupilot-delete", uuid.NewString(), uuid.NewString()
	claim := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "data", Namespace: namespace, UID: types.UID(claimUID), Labels: map[string]string{"kupilot.io/volume-id": volumeID}}}
	client := typedfake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace, Labels: map[string]string{"kupilot.io/managed": "true"}}}, claim)
	applier := KubernetesVolumeApplier{Client: client, Timeout: time.Second}
	wrongPayload, _ := json.Marshal(deleteVolumePayload{VolumeID: volumeID, PVCName: claim.Name, ClaimUID: uuid.NewString()})
	if _, err := applier.DeleteVolume(namespace, wrongPayload); err == nil || !strings.Contains(err.Error(), "identity") {
		t.Fatalf("mismatched PVC UID was accepted: %v", err)
	}
	payload, _ := json.Marshal(deleteVolumePayload{VolumeID: volumeID, PVCName: claim.Name, ClaimUID: claimUID})
	result, err := applier.DeleteVolume(namespace, payload)
	if err != nil || !strings.Contains(string(result), `"status":"deleted"`) {
		t.Fatalf("owned PVC deletion failed: result=%s err=%v", result, err)
	}
	if _, err = client.CoreV1().PersistentVolumeClaims(namespace).Get(context.Background(), claim.Name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("PVC still exists after deletion: %v", err)
	}
}
