package agentcommands

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
)

var immutableImagePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._/:~-]*@sha256:[a-f0-9]{64}$`)

type KubernetesReleaseApplier struct {
	Client       kubernetes.Interface
	Timeout      time.Duration
	PollInterval time.Duration
}

type kubernetesReleasePayload struct {
	ReleaseID        string                    `json:"release_id"`
	ApplicationID    string                    `json:"application_id"`
	EnvironmentID    string                    `json:"environment_id"`
	Name             string                    `json:"name"`
	WorkloadKind     string                    `json:"workload_kind"`
	Image            string                    `json:"image"`
	Replicas         int32                     `json:"replicas"`
	CPUMillis        int64                     `json:"cpu_millis"`
	MemoryBytes      int64                     `json:"memory_bytes"`
	SnapshotChecksum string                    `json:"snapshot_checksum"`
	Volumes          []kubernetesReleaseVolume `json:"volumes"`
}

type kubernetesReleaseVolume struct {
	VolumeID   string `json:"volume_id"`
	Name       string `json:"name"`
	PVCName    string `json:"pvc_name"`
	MountPath  string `json:"mount_path"`
	AccessMode string `json:"access_mode"`
}

type applyResult struct {
	APIVersion      string `json:"api_version"`
	Kind            string `json:"kind"`
	Namespace       string `json:"namespace"`
	Name            string `json:"name"`
	UID             string `json:"uid,omitempty"`
	ResourceVersion string `json:"resource_version,omitempty"`
	ReadyReplicas   int32  `json:"ready_replicas"`
	ExecutionCount  int    `json:"execution_count"`
}

func (a KubernetesReleaseApplier) ApplyRelease(namespace string, payload json.RawMessage) (json.RawMessage, error) {
	if a.Client == nil || !namespacePattern.MatchString(namespace) || !strings.HasPrefix(namespace, "kupilot-") {
		return nil, fmt.Errorf("release executor is not configured for a managed namespace")
	}
	var input kubernetesReleasePayload
	decoder := json.NewDecoder(strings.NewReader(string(payload)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || !validKubernetesReleasePayload(input) {
		return nil, fmt.Errorf("invalid Kubernetes release payload")
	}
	timeout := a.Timeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	pollInterval := a.PollInterval
	if pollInterval <= 0 {
		pollInterval = time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	ns, err := a.Client.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
	if err != nil || ns.Labels["kupilot.io/managed"] != "true" {
		return nil, fmt.Errorf("target namespace is not managed by KubePilot")
	}
	labels := map[string]string{
		"app.kubernetes.io/name":       input.Name,
		"app.kubernetes.io/managed-by": "kubepilot",
		"kupilot.io/application-id":    input.ApplicationID,
		"kupilot.io/release-id":        input.ReleaseID,
	}
	selector := map[string]string{"app.kubernetes.io/name": input.Name, "kupilot.io/application-id": input.ApplicationID}
	pod := corev1.PodTemplateSpec{
		ObjectMeta: metav1.ObjectMeta{Labels: labels, Annotations: map[string]string{"kupilot.io/release-id": input.ReleaseID, "kupilot.io/snapshot-checksum": input.SnapshotChecksum}},
		Spec: corev1.PodSpec{
			AutomountServiceAccountToken: boolPointer(false),
			SecurityContext:              &corev1.PodSecurityContext{RunAsNonRoot: boolPointer(true), RunAsUser: int64Pointer(65532), RunAsGroup: int64Pointer(65532), FSGroup: int64Pointer(65532), SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault}},
			Containers: []corev1.Container{{
				Name: "application", Image: input.Image, ImagePullPolicy: corev1.PullIfNotPresent,
				Resources:       corev1.ResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceCPU: *resource.NewMilliQuantity(input.CPUMillis, resource.DecimalSI), corev1.ResourceMemory: *resource.NewQuantity(input.MemoryBytes, resource.BinarySI)}},
				SecurityContext: &corev1.SecurityContext{AllowPrivilegeEscalation: boolPointer(false), Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}},
			}},
		},
	}
	for _, volume := range input.Volumes {
		pod.Spec.Volumes = append(pod.Spec.Volumes, corev1.Volume{Name: volume.Name, VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: volume.PVCName}}})
		pod.Spec.Containers[0].VolumeMounts = append(pod.Spec.Containers[0].VolumeMounts, corev1.VolumeMount{Name: volume.Name, MountPath: volume.MountPath})
	}
	force := true
	switch input.WorkloadKind {
	case "Deployment":
		_, existingErr := a.Client.AppsV1().Deployments(namespace).Get(ctx, input.Name, metav1.GetOptions{})
		created := apierrors.IsNotFound(existingErr)
		if existingErr != nil && !created {
			return nil, fmt.Errorf("inspect Deployment before apply: %w", existingErr)
		}
		object := appsv1.Deployment{TypeMeta: metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"}, ObjectMeta: metav1.ObjectMeta{Name: input.Name, Namespace: namespace, Labels: labels}, Spec: appsv1.DeploymentSpec{Replicas: &input.Replicas, Selector: &metav1.LabelSelector{MatchLabels: selector}, Template: pod, Strategy: appsv1.DeploymentStrategy{Type: appsv1.RollingUpdateDeploymentStrategyType}}}
		encoded, _ := json.Marshal(object)
		applied, applyErr := a.Client.AppsV1().Deployments(namespace).Patch(ctx, input.Name, types.ApplyPatchType, encoded, metav1.PatchOptions{FieldManager: "kubepilot-agent", Force: &force})
		if applyErr != nil {
			err = applyErr
			return nil, fmt.Errorf("server-side apply Deployment: %w", err)
		}
		var current *appsv1.Deployment
		err = wait.PollUntilContextTimeout(ctx, pollInterval, timeout, true, func(ctx context.Context) (bool, error) {
			current, err = a.Client.AppsV1().Deployments(namespace).Get(ctx, input.Name, metav1.GetOptions{})
			return err == nil && current.Status.ObservedGeneration >= current.Generation && current.Status.AvailableReplicas >= input.Replicas, nil
		})
		if err != nil {
			if cleanupErr := compensateDeployment(a.Client, namespace, input.Name, applied, created); cleanupErr != nil {
				return nil, fmt.Errorf("wait for Deployment readiness: %w; compensate newly-created Deployment: %v", err, cleanupErr)
			}
			return nil, fmt.Errorf("wait for Deployment readiness: %w", err)
		}
		return json.Marshal(applyResult{APIVersion: "apps/v1", Kind: "Deployment", Namespace: namespace, Name: input.Name, UID: string(current.UID), ResourceVersion: current.ResourceVersion, ReadyReplicas: current.Status.AvailableReplicas, ExecutionCount: 1})
	case "StatefulSet":
		_, existingErr := a.Client.AppsV1().StatefulSets(namespace).Get(ctx, input.Name, metav1.GetOptions{})
		created := apierrors.IsNotFound(existingErr)
		if existingErr != nil && !created {
			return nil, fmt.Errorf("inspect StatefulSet before apply: %w", existingErr)
		}
		object := appsv1.StatefulSet{TypeMeta: metav1.TypeMeta{APIVersion: "apps/v1", Kind: "StatefulSet"}, ObjectMeta: metav1.ObjectMeta{Name: input.Name, Namespace: namespace, Labels: labels}, Spec: appsv1.StatefulSetSpec{ServiceName: input.Name, Replicas: &input.Replicas, Selector: &metav1.LabelSelector{MatchLabels: selector}, Template: pod, UpdateStrategy: appsv1.StatefulSetUpdateStrategy{Type: appsv1.RollingUpdateStatefulSetStrategyType}}}
		encoded, _ := json.Marshal(object)
		applied, applyErr := a.Client.AppsV1().StatefulSets(namespace).Patch(ctx, input.Name, types.ApplyPatchType, encoded, metav1.PatchOptions{FieldManager: "kubepilot-agent", Force: &force})
		if applyErr != nil {
			err = applyErr
			return nil, fmt.Errorf("server-side apply StatefulSet: %w", err)
		}
		var current *appsv1.StatefulSet
		err = wait.PollUntilContextTimeout(ctx, pollInterval, timeout, true, func(ctx context.Context) (bool, error) {
			current, err = a.Client.AppsV1().StatefulSets(namespace).Get(ctx, input.Name, metav1.GetOptions{})
			return err == nil && current.Status.ObservedGeneration >= current.Generation && current.Status.ReadyReplicas >= input.Replicas, nil
		})
		if err != nil {
			if cleanupErr := compensateStatefulSet(a.Client, namespace, input.Name, applied, created); cleanupErr != nil {
				return nil, fmt.Errorf("wait for StatefulSet readiness: %w; compensate newly-created StatefulSet: %v", err, cleanupErr)
			}
			return nil, fmt.Errorf("wait for StatefulSet readiness: %w", err)
		}
		return json.Marshal(applyResult{APIVersion: "apps/v1", Kind: "StatefulSet", Namespace: namespace, Name: input.Name, UID: string(current.UID), ResourceVersion: current.ResourceVersion, ReadyReplicas: current.Status.ReadyReplicas, ExecutionCount: 1})
	default:
		return nil, fmt.Errorf("unsupported workload kind")
	}
}

func validKubernetesReleasePayload(value kubernetesReleasePayload) bool {
	if !namespacePattern.MatchString(value.Name) || !immutableImagePattern.MatchString(value.Image) || uuid.Validate(value.ReleaseID) != nil || uuid.Validate(value.ApplicationID) != nil || uuid.Validate(value.EnvironmentID) != nil || (value.WorkloadKind != "Deployment" && value.WorkloadKind != "StatefulSet") || value.Replicas <= 0 || value.Replicas > 100 || value.CPUMillis <= 0 || value.CPUMillis > 128000 || value.MemoryBytes < 16<<20 || value.MemoryBytes > 1<<50 || len(value.SnapshotChecksum) < 16 || len(value.SnapshotChecksum) > 128 || len(value.Volumes) > 16 {
		return false
	}
	names, paths := map[string]struct{}{}, map[string]struct{}{}
	for _, volume := range value.Volumes {
		if uuid.Validate(volume.VolumeID) != nil || !namespacePattern.MatchString(volume.Name) || !namespacePattern.MatchString(volume.PVCName) || !safeAgentVolumeMountPath(volume.MountPath) || (volume.AccessMode != "RWO" && volume.AccessMode != "RWX") || (volume.AccessMode == "RWO" && value.Replicas > 1) {
			return false
		}
		if _, exists := names[volume.Name]; exists {
			return false
		}
		if _, exists := paths[volume.MountPath]; exists {
			return false
		}
		names[volume.Name], paths[volume.MountPath] = struct{}{}, struct{}{}
	}
	return true
}

func safeAgentVolumeMountPath(value string) bool {
	if value != strings.TrimSpace(value) || !strings.HasPrefix(value, "/") || value == "/" || strings.Contains(value, "..") {
		return false
	}
	for _, prefix := range []string{"/proc", "/sys", "/dev", "/etc/kubernetes", "/var/run/secrets"} {
		if value == prefix || strings.HasPrefix(value, prefix+"/") {
			return false
		}
	}
	return true
}

func compensateDeployment(client kubernetes.Interface, namespace, name string, applied *appsv1.Deployment, created bool) error {
	if !created {
		return nil
	}
	if applied == nil {
		return fmt.Errorf("apply response was empty")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return client.AppsV1().Deployments(namespace).Delete(ctx, name, ownedDeleteOptions(applied.GetUID()))
}

func compensateStatefulSet(client kubernetes.Interface, namespace, name string, applied *appsv1.StatefulSet, created bool) error {
	if !created {
		return nil
	}
	if applied == nil {
		return fmt.Errorf("apply response was empty")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return client.AppsV1().StatefulSets(namespace).Delete(ctx, name, ownedDeleteOptions(applied.GetUID()))
}

func ownedDeleteOptions(uid types.UID) metav1.DeleteOptions {
	background := metav1.DeletePropagationBackground
	options := metav1.DeleteOptions{PropagationPolicy: &background}
	if uid != "" {
		options.Preconditions = &metav1.Preconditions{UID: &uid}
	}
	return options
}

func boolPointer(value bool) *bool    { return &value }
func int64Pointer(value int64) *int64 { return &value }
