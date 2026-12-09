package agentresources

import (
	"context"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/kubepilot/kubepilot/gen/go/kupilot/agent/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes/fake"
)

func TestCollectorBuildsDeterministicSecretSafeFullSnapshot(t *testing.T) {
	secretMarker := "must-never-leave-the-cluster"
	replicas := int32(2)
	storageClass := "standard"
	volumeMode := corev1.PersistentVolumeFilesystem
	allowExpansion := true
	bindingMode := storagev1.VolumeBindingWaitForFirstConsumer
	client := fake.NewSimpleClientset(
		&appsv1.Deployment{ObjectMeta: managedObjectMeta("demo", "web", "deployment-1", "10"), Spec: appsv1.DeploymentSpec{Replicas: &replicas}, Status: appsv1.DeploymentStatus{ReadyReplicas: 1}},
		&appsv1.StatefulSet{ObjectMeta: objectMeta("demo", "database", "statefulset-1", "11"), Spec: appsv1.StatefulSetSpec{Replicas: &replicas}, Status: appsv1.StatefulSetStatus{ReadyReplicas: 2}},
		&corev1.Pod{ObjectMeta: managedObjectMeta("demo", "web-0", "pod-1", "12"), Spec: corev1.PodSpec{Volumes: []corev1.Volume{{Name: "credentials", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: "database-credentials"}}}}, Containers: []corev1.Container{{Name: "web", Env: []corev1.EnvVar{{Name: "PASSWORD", ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "database-credentials"}, Key: "password"}}}}}}}, Status: corev1.PodStatus{Phase: corev1.PodRunning, ContainerStatuses: []corev1.ContainerStatus{{Name: "web", Ready: true}}}},
		&corev1.Service{ObjectMeta: objectMeta("demo", "web", "service-1", "13"), Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP, Ports: []corev1.ServicePort{{Name: "http", Port: 80, TargetPort: intstr.FromInt32(8080)}}}},
		&corev1.PersistentVolumeClaim{ObjectMeta: objectMeta("demo", "data", "pvc-1", "14"), Spec: corev1.PersistentVolumeClaimSpec{StorageClassName: &storageClass, VolumeMode: &volumeMode, AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}}},
		&corev1.Event{ObjectMeta: objectMeta("demo", "web-event", "event-1", "15"), Type: "Warning", Reason: "Unhealthy", Message: "diagnostic contains " + secretMarker, InvolvedObject: corev1.ObjectReference{APIVersion: "v1", Kind: "Pod", Namespace: "demo", Name: "web-0", UID: types.UID("pod-1")}},
		&storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: "standard", UID: types.UID("storage-class-1"), ResourceVersion: "17", Annotations: map[string]string{"kupilot.io/access-modes": "RWO,RWX"}}, Provisioner: "rancher.io/local-path", AllowVolumeExpansion: &allowExpansion, VolumeBindingMode: &bindingMode},
		&corev1.Secret{ObjectMeta: objectMeta("demo", "database-credentials", "secret-1", "16"), Data: map[string][]byte{"password": []byte(secretMarker), "token": []byte("token-value"), "kubeconfig": []byte("admin-config")}},
	)
	collector := New(client)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := collector.Start(ctx, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	first, err := collector.FullSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	second, err := collector.FullSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if !first.GetFullSnapshot() || first.GetSnapshotId() == "" || first.GetSnapshotId() != second.GetSnapshotId() {
		t.Fatalf("snapshot is not stable: first=%s second=%s", first.GetSnapshotId(), second.GetSnapshotId())
	}
	if len(first.GetResources()) != 7 {
		t.Fatalf("expected seven allowlisted resources and no Secret, got %d", len(first.GetResources()))
	}
	var summaries strings.Builder
	for _, resource := range first.GetResources() {
		summaries.WriteString(resource.GetApiVersion())
		summaries.WriteString(resource.GetKind())
		summaries.Write(resource.GetSummaryJson())
	}
	text := summaries.String()
	for _, forbidden := range []string{secretMarker, "token-value", "admin-config", `"kind":"Secret"`, `"data"`, `"stringData"`} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("resource snapshot leaked forbidden Secret material %q: %s", forbidden, text)
		}
	}
	if !strings.Contains(text, "database-credentials") || !strings.Contains(text, `"key":"password"`) {
		t.Fatalf("Pod Secret reference metadata was not preserved: %s", text)
	}
	if !strings.Contains(text, `"release_id":"release-test"`) || !strings.Contains(text, `"application_id":"application-test"`) {
		t.Fatalf("managed workload identity was not preserved: %s", text)
	}
	if !strings.Contains(text, `"provisioner":"rancher.io/local-path"`) || !strings.Contains(text, `"access_modes":["RWO","RWX"]`) {
		t.Fatalf("StorageClass capabilities were not safely summarized: %s", text)
	}
}

func TestCollectorEmitsIncrementalUpdateAndDeletionTombstone(t *testing.T) {
	client := fake.NewSimpleClientset()
	collector := New(client)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := collector.Start(ctx, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := collector.FullSnapshot(); err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{ObjectMeta: objectMeta("demo", "worker", "pod-delta", "20"), Status: corev1.PodStatus{Phase: corev1.PodPending}}
	if _, err := client.CoreV1().Pods("demo").Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	var update *agentv1.ResourceBatch
	var err error
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		update, err = collector.NextDeltaBatch(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if update != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if update == nil || update.GetFullSnapshot() || len(update.GetResources()) != 1 || update.GetResources()[0].GetDeleted() {
		t.Fatalf("expected one incremental update, got %+v", update)
	}
	if err := client.CoreV1().Pods("demo").Delete(ctx, "worker", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	var tombstone *agentv1.ResourceBatch
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		tombstone, err = collector.NextDeltaBatch(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if tombstone != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if tombstone == nil || len(tombstone.GetResources()) != 1 || !tombstone.GetResources()[0].GetDeleted() || string(tombstone.GetResources()[0].GetSummaryJson()) != `{}` {
		t.Fatalf("expected deletion tombstone, got %+v", tombstone)
	}
}

func objectMeta(namespace, name, uid, resourceVersion string) metav1.ObjectMeta {
	return metav1.ObjectMeta{Namespace: namespace, Name: name, UID: types.UID(uid), ResourceVersion: resourceVersion}
}

func managedObjectMeta(namespace, name, uid, resourceVersion string) metav1.ObjectMeta {
	meta := objectMeta(namespace, name, uid, resourceVersion)
	meta.Labels = map[string]string{"kupilot.io/release-id": "release-test", "kupilot.io/application-id": "application-test"}
	return meta
}
