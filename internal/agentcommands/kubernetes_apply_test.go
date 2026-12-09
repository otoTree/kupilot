package agentcommands

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestKubernetesReleaseApplierUsesServerSideApplyAndWaitsReady(t *testing.T) {
	namespace := "kupilot-test1234"
	client := fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace, Labels: map[string]string{"kupilot.io/managed": "true"}}})
	patches := 0
	var applied *appsv1.Deployment
	client.Fake.PrependReactor("patch", "deployments", func(action ktesting.Action) (bool, runtime.Object, error) {
		patch := action.(ktesting.PatchAction)
		if patch.GetPatchType() != types.ApplyPatchType {
			t.Fatalf("expected server-side apply patch, got %s", patch.GetPatchType())
		}
		if err := json.Unmarshal(patch.GetPatch(), &applied); err != nil {
			t.Fatal(err)
		}
		patches++
		applied.Generation = 1
		applied.ResourceVersion = "7"
		applied.UID = "deployment-uid"
		applied.Status.ObservedGeneration = 1
		applied.Status.AvailableReplicas = *applied.Spec.Replicas
		return true, applied.DeepCopy(), nil
	})
	client.Fake.PrependReactor("get", "deployments", func(ktesting.Action) (bool, runtime.Object, error) {
		if applied == nil {
			return true, nil, apierrors.NewNotFound(schema.GroupResource{Group: "apps", Resource: "deployments"}, "demo-app")
		}
		return true, applied.DeepCopy(), nil
	})
	payload := releasePayloadFixture("Deployment")
	resultBytes, err := (KubernetesReleaseApplier{Client: client, Timeout: time.Second, PollInterval: time.Millisecond}).ApplyRelease(namespace, payload)
	if err != nil {
		t.Fatal(err)
	}
	var result applyResult
	if err := json.Unmarshal(resultBytes, &result); err != nil {
		t.Fatal(err)
	}
	if patches != 1 || result.Kind != "Deployment" || result.ReadyReplicas != 2 || result.ExecutionCount != 1 {
		t.Fatalf("unexpected apply result: patches=%d result=%+v", patches, result)
	}
	container := applied.Spec.Template.Spec.Containers[0]
	if container.Image != "registry.test/team/app@sha256:"+strings.Repeat("a", 64) || applied.Spec.Template.Spec.AutomountServiceAccountToken == nil || *applied.Spec.Template.Spec.AutomountServiceAccountToken || container.SecurityContext.AllowPrivilegeEscalation == nil || *container.SecurityContext.AllowPrivilegeEscalation {
		t.Fatalf("workload security or immutable image contract was not applied: %+v", applied.Spec.Template.Spec)
	}
	if applied.Labels["kupilot.io/release-id"] == "" || applied.Spec.Template.Labels["kupilot.io/release-id"] != applied.Labels["kupilot.io/release-id"] {
		t.Fatalf("release identity was not projected to workload and Pod labels: object=%v pod=%v", applied.Labels, applied.Spec.Template.Labels)
	}
	if len(applied.Spec.Template.Spec.Volumes) != 1 || applied.Spec.Template.Spec.Volumes[0].PersistentVolumeClaim.ClaimName != "data-claim" || len(container.VolumeMounts) != 1 || container.VolumeMounts[0].MountPath != "/data" {
		t.Fatalf("release volume snapshot was not applied: volumes=%+v mounts=%+v", applied.Spec.Template.Spec.Volumes, container.VolumeMounts)
	}
}

func TestKubernetesReleaseApplierCompensatesOnlyNewObjectAfterReadinessTimeout(t *testing.T) {
	namespace := "kupilot-timeout"
	client := fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace, Labels: map[string]string{"kupilot.io/managed": "true"}}})
	var applied *appsv1.Deployment
	client.Fake.PrependReactor("get", "deployments", func(ktesting.Action) (bool, runtime.Object, error) {
		if applied == nil {
			return true, nil, apierrors.NewNotFound(schema.GroupResource{Group: "apps", Resource: "deployments"}, "demo-app")
		}
		return true, applied.DeepCopy(), nil
	})
	client.Fake.PrependReactor("patch", "deployments", func(action ktesting.Action) (bool, runtime.Object, error) {
		if err := json.Unmarshal(action.(ktesting.PatchAction).GetPatch(), &applied); err != nil {
			t.Fatal(err)
		}
		applied.UID = "owned-deployment"
		applied.Generation = 1
		return true, applied.DeepCopy(), nil
	})
	deletes := 0
	client.Fake.PrependReactor("delete", "deployments", func(action ktesting.Action) (bool, runtime.Object, error) {
		options := action.(ktesting.DeleteAction).GetDeleteOptions()
		if options.Preconditions == nil || options.Preconditions.UID == nil || *options.Preconditions.UID != "owned-deployment" {
			t.Fatalf("compensation delete was not fenced by the applied UID: %+v", options)
		}
		deletes++
		return true, nil, nil
	})
	_, err := (KubernetesReleaseApplier{Client: client, Timeout: 15 * time.Millisecond, PollInterval: time.Millisecond}).ApplyRelease(namespace, releasePayloadFixture("Deployment"))
	if err == nil || !strings.Contains(err.Error(), "readiness") || deletes != 1 {
		t.Fatalf("newly-created unready Deployment was not compensated: deletes=%d err=%v", deletes, err)
	}
}

func TestKubernetesReleaseApplierRejectsUnmanagedNamespaceAndMutableImage(t *testing.T) {
	namespace := "kupilot-unmanaged"
	client := fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}})
	applier := KubernetesReleaseApplier{Client: client, Timeout: time.Second, PollInterval: time.Millisecond}
	if _, err := applier.ApplyRelease(namespace, releasePayloadFixture("Deployment")); err == nil || !strings.Contains(err.Error(), "not managed") {
		t.Fatalf("unmanaged namespace was accepted: %v", err)
	}
	payload := releasePayloadFixture("Deployment")
	payload = []byte(strings.Replace(string(payload), "@sha256:"+strings.Repeat("a", 64), ":latest", 1))
	client = fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace, Labels: map[string]string{"kupilot.io/managed": "true"}}})
	if _, err := (KubernetesReleaseApplier{Client: client}).ApplyRelease(namespace, payload); err == nil || !strings.Contains(err.Error(), "invalid") {
		t.Fatalf("mutable image was accepted: %v", err)
	}
}

func releasePayloadFixture(kind string) json.RawMessage {
	value := map[string]any{
		"release_id": uuid.NewString(), "application_id": uuid.NewString(), "environment_id": uuid.NewString(),
		"name": "demo-app", "workload_kind": kind, "image": "registry.test/team/app@sha256:" + strings.Repeat("a", 64),
		"replicas": 2, "cpu_millis": 250, "memory_bytes": 256 << 20, "snapshot_checksum": strings.Repeat("b", 64),
		"volumes": []map[string]any{{"volume_id": uuid.NewString(), "name": "data", "pvc_name": "data-claim", "mount_path": "/data", "access_mode": "RWX"}},
	}
	payload, _ := json.Marshal(value)
	return payload
}
