package agentresources

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"sync"
	"time"

	agentv1 "github.com/kubepilot/kubepilot/gen/go/kupilot/agent/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"
)

const defaultResyncPeriod = 10 * time.Minute

type Collector struct {
	factory informers.SharedInformerFactory
	stores  []resourceStore
	deltas  chan resourceDelta
	mu      sync.RWMutex
	baseID  string
}

type resourceDelta struct {
	source  resourceStore
	object  any
	deleted bool
}

type resourceStore struct {
	kind       string
	apiVersion string
	store      cache.Store
	summarize  func(any) (json.RawMessage, error)
}

func New(client kubernetes.Interface) *Collector {
	factory := informers.NewSharedInformerFactory(client, defaultResyncPeriod)
	deployments := factory.Apps().V1().Deployments().Informer()
	statefulSets := factory.Apps().V1().StatefulSets().Informer()
	pods := factory.Core().V1().Pods().Informer()
	services := factory.Core().V1().Services().Informer()
	claims := factory.Core().V1().PersistentVolumeClaims().Informer()
	events := factory.Core().V1().Events().Informer()
	storageClasses := factory.Storage().V1().StorageClasses().Informer()
	collector := &Collector{
		factory: factory,
		deltas:  make(chan resourceDelta, 2048),
		stores: []resourceStore{
			{kind: "Deployment", apiVersion: "apps/v1", store: deployments.GetStore(), summarize: summarizeDeployment},
			{kind: "StatefulSet", apiVersion: "apps/v1", store: statefulSets.GetStore(), summarize: summarizeStatefulSet},
			{kind: "Pod", apiVersion: "v1", store: pods.GetStore(), summarize: summarizePod},
			{kind: "Service", apiVersion: "v1", store: services.GetStore(), summarize: summarizeService},
			{kind: "PersistentVolumeClaim", apiVersion: "v1", store: claims.GetStore(), summarize: summarizePVC},
			{kind: "Event", apiVersion: "v1", store: events.GetStore(), summarize: summarizeEvent},
			{kind: "StorageClass", apiVersion: "storage.k8s.io/v1", store: storageClasses.GetStore(), summarize: summarizeStorageClass},
		},
	}
	collector.attachHandlers(deployments, statefulSets, pods, services, claims, events, storageClasses)
	return collector
}

func (c *Collector) attachHandlers(informers ...cache.SharedIndexInformer) {
	for index, informer := range informers {
		if index >= len(c.stores) {
			break
		}
		source := c.stores[index]
		informer.AddEventHandler(cache.ResourceEventHandlerFuncs{
			AddFunc:    func(object any) { c.enqueue(resourceDelta{source: source, object: object}) },
			UpdateFunc: func(_, object any) { c.enqueue(resourceDelta{source: source, object: object}) },
			DeleteFunc: func(object any) {
				if tombstone, ok := object.(cache.DeletedFinalStateUnknown); ok {
					object = tombstone.Obj
				}
				c.enqueue(resourceDelta{source: source, object: object, deleted: true})
			},
		})
	}
}

func (c *Collector) enqueue(delta resourceDelta) {
	select {
	case c.deltas <- delta:
	default:
		// A later full snapshot is the lossless recovery path if a noisy
		// cluster temporarily outpaces the bounded incremental queue.
	}
}

func (c *Collector) Start(ctx context.Context, timeout time.Duration) error {
	c.factory.Start(ctx.Done())
	waitContext, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for informerType, synchronized := range c.factory.WaitForCacheSync(waitContext.Done()) {
		if !synchronized {
			return fmt.Errorf("Kubernetes resource informer cache %s did not synchronize", informerType)
		}
	}
	c.drainDeltas()
	return nil
}

func (c *Collector) FullSnapshot() (*agentv1.ResourceBatch, error) {
	resources := make([]*agentv1.ResourceSummary, 0)
	for _, source := range c.stores {
		for _, object := range source.store.List() {
			meta, err := meta.Accessor(object)
			if err != nil {
				return nil, fmt.Errorf("read %s metadata: %w", source.kind, err)
			}
			summary, err := source.summarize(object)
			if err != nil {
				return nil, fmt.Errorf("summarize %s %s/%s: %w", source.kind, meta.GetNamespace(), meta.GetName(), err)
			}
			resources = append(resources, &agentv1.ResourceSummary{
				ApiVersion:      source.apiVersion,
				Kind:            source.kind,
				Namespace:       meta.GetNamespace(),
				Name:            meta.GetName(),
				Uid:             string(meta.GetUID()),
				ResourceVersion: meta.GetResourceVersion(),
				SummaryJson:     summary,
			})
		}
	}
	sort.Slice(resources, func(i, j int) bool {
		left := resources[i].GetApiVersion() + "\x00" + resources[i].GetKind() + "\x00" + resources[i].GetNamespace() + "\x00" + resources[i].GetName()
		right := resources[j].GetApiVersion() + "\x00" + resources[j].GetKind() + "\x00" + resources[j].GetNamespace() + "\x00" + resources[j].GetName()
		return left < right
	})
	hash := sha256.New()
	for _, resource := range resources {
		for _, value := range []string{resource.GetApiVersion(), resource.GetKind(), resource.GetNamespace(), resource.GetName(), resource.GetUid(), resource.GetResourceVersion(), string(resource.GetSummaryJson())} {
			hash.Write([]byte(strconv.Itoa(len(value))))
			hash.Write([]byte{':'})
			hash.Write([]byte(value))
		}
	}
	batch := &agentv1.ResourceBatch{
		FullSnapshot: true,
		SnapshotId:   "sha256:" + hex.EncodeToString(hash.Sum(nil)),
		Resources:    resources,
		Capabilities: []*agentv1.Capability{{Name: "resource-sync", Version: "v1", Attributes: map[string]string{"mode": "full"}}},
	}
	c.mu.Lock()
	c.baseID = batch.GetSnapshotId()
	c.mu.Unlock()
	c.drainDeltas()
	return batch, nil
}

func (c *Collector) NextDeltaBatch(ctx context.Context) (*agentv1.ResourceBatch, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case first := <-c.deltas:
		items := map[string]resourceDelta{resourceDeltaKey(first): first}
		for {
			select {
			case next := <-c.deltas:
				items[resourceDeltaKey(next)] = next
			default:
				batch, err := c.deltaBatch(items)
				return batch, err
			}
		}
	default:
		return nil, nil
	}
}

func (c *Collector) deltaBatch(items map[string]resourceDelta) (*agentv1.ResourceBatch, error) {
	c.mu.RLock()
	baseID := c.baseID
	c.mu.RUnlock()
	if baseID == "" {
		return nil, nil
	}
	resources := make([]*agentv1.ResourceSummary, 0, len(items))
	for _, item := range items {
		meta, err := meta.Accessor(item.object)
		if err != nil {
			return nil, err
		}
		summary := json.RawMessage(`{}`)
		if !item.deleted {
			summary, err = item.source.summarize(item.object)
			if err != nil {
				return nil, err
			}
		}
		resources = append(resources, &agentv1.ResourceSummary{ApiVersion: item.source.apiVersion, Kind: item.source.kind, Namespace: meta.GetNamespace(), Name: meta.GetName(), Uid: string(meta.GetUID()), ResourceVersion: meta.GetResourceVersion(), SummaryJson: summary, Deleted: item.deleted})
	}
	sort.Slice(resources, func(i, j int) bool {
		left := resources[i].GetApiVersion() + "\x00" + resources[i].GetKind() + "\x00" + resources[i].GetNamespace() + "\x00" + resources[i].GetName()
		right := resources[j].GetApiVersion() + "\x00" + resources[j].GetKind() + "\x00" + resources[j].GetNamespace() + "\x00" + resources[j].GetName()
		return left < right
	})
	return &agentv1.ResourceBatch{FullSnapshot: false, SnapshotId: baseID, Resources: resources}, nil
}

func (c *Collector) drainDeltas() {
	for {
		select {
		case <-c.deltas:
		default:
			return
		}
	}
}

func resourceDeltaKey(delta resourceDelta) string {
	objectMeta, err := meta.Accessor(delta.object)
	if err != nil {
		return fmt.Sprintf("invalid:%p", delta.object)
	}
	return delta.source.apiVersion + "\x00" + delta.source.kind + "\x00" + objectMeta.GetNamespace() + "\x00" + objectMeta.GetName()
}

func marshal(value any) (json.RawMessage, error) {
	return json.Marshal(value)
}

func summarizeDeployment(object any) (json.RawMessage, error) {
	item, ok := object.(*appsv1.Deployment)
	if !ok {
		return nil, fmt.Errorf("unexpected object %T", object)
	}
	conditions := make([]map[string]string, 0, len(item.Status.Conditions))
	for _, condition := range item.Status.Conditions {
		conditions = append(conditions, map[string]string{"type": string(condition.Type), "status": string(condition.Status), "reason": condition.Reason})
	}
	return marshal(map[string]any{"release_id": item.Labels["kupilot.io/release-id"], "application_id": item.Labels["kupilot.io/application-id"], "generation": item.Generation, "observed_generation": item.Status.ObservedGeneration, "desired_replicas": valueOrZero(item.Spec.Replicas), "updated_replicas": item.Status.UpdatedReplicas, "ready_replicas": item.Status.ReadyReplicas, "available_replicas": item.Status.AvailableReplicas, "unavailable_replicas": item.Status.UnavailableReplicas, "conditions": conditions})
}

func summarizeStatefulSet(object any) (json.RawMessage, error) {
	item, ok := object.(*appsv1.StatefulSet)
	if !ok {
		return nil, fmt.Errorf("unexpected object %T", object)
	}
	conditions := make([]map[string]string, 0, len(item.Status.Conditions))
	for _, condition := range item.Status.Conditions {
		conditions = append(conditions, map[string]string{"type": string(condition.Type), "status": string(condition.Status), "reason": condition.Reason})
	}
	return marshal(map[string]any{"release_id": item.Labels["kupilot.io/release-id"], "application_id": item.Labels["kupilot.io/application-id"], "generation": item.Generation, "observed_generation": item.Status.ObservedGeneration, "desired_replicas": valueOrZero(item.Spec.Replicas), "current_replicas": item.Status.CurrentReplicas, "updated_replicas": item.Status.UpdatedReplicas, "ready_replicas": item.Status.ReadyReplicas, "available_replicas": item.Status.AvailableReplicas, "current_revision": item.Status.CurrentRevision, "update_revision": item.Status.UpdateRevision, "conditions": conditions})
}

func summarizePod(object any) (json.RawMessage, error) {
	item, ok := object.(*corev1.Pod)
	if !ok {
		return nil, fmt.Errorf("unexpected object %T", object)
	}
	conditions := make([]map[string]string, 0, len(item.Status.Conditions))
	for _, condition := range item.Status.Conditions {
		conditions = append(conditions, map[string]string{"type": string(condition.Type), "status": string(condition.Status), "reason": condition.Reason})
	}
	containers := make([]map[string]any, 0, len(item.Status.ContainerStatuses))
	for _, status := range item.Status.ContainerStatuses {
		containers = append(containers, map[string]any{"name": status.Name, "ready": status.Ready, "restart_count": status.RestartCount, "state": containerState(status.State)})
	}
	secretReferences := podSecretReferences(item)
	return marshal(map[string]any{"release_id": item.Labels["kupilot.io/release-id"], "application_id": item.Labels["kupilot.io/application-id"], "phase": string(item.Status.Phase), "reason": item.Status.Reason, "qos_class": string(item.Status.QOSClass), "conditions": conditions, "containers": containers, "secret_references": secretReferences})
}

func summarizeService(object any) (json.RawMessage, error) {
	item, ok := object.(*corev1.Service)
	if !ok {
		return nil, fmt.Errorf("unexpected object %T", object)
	}
	ports := make([]map[string]any, 0, len(item.Spec.Ports))
	for _, port := range item.Spec.Ports {
		ports = append(ports, map[string]any{"name": port.Name, "protocol": string(port.Protocol), "port": port.Port, "target_port": port.TargetPort.String()})
	}
	return marshal(map[string]any{"type": string(item.Spec.Type), "ports": ports, "external_traffic_policy": string(item.Spec.ExternalTrafficPolicy)})
}

func summarizePVC(object any) (json.RawMessage, error) {
	item, ok := object.(*corev1.PersistentVolumeClaim)
	if !ok {
		return nil, fmt.Errorf("unexpected object %T", object)
	}
	accessModes := make([]string, 0, len(item.Spec.AccessModes))
	for _, mode := range item.Spec.AccessModes {
		accessModes = append(accessModes, string(mode))
	}
	storageClass := ""
	if item.Spec.StorageClassName != nil {
		storageClass = *item.Spec.StorageClassName
	}
	volumeMode := ""
	if item.Spec.VolumeMode != nil {
		volumeMode = string(*item.Spec.VolumeMode)
	}
	requested := item.Spec.Resources.Requests.Storage().String()
	capacity := item.Status.Capacity.Storage().String()
	return marshal(map[string]any{"phase": string(item.Status.Phase), "access_modes": accessModes, "storage_class": storageClass, "volume_mode": volumeMode, "requested_storage": requested, "capacity_storage": capacity})
}

func summarizeEvent(object any) (json.RawMessage, error) {
	item, ok := object.(*corev1.Event)
	if !ok {
		return nil, fmt.Errorf("unexpected object %T", object)
	}
	return marshal(map[string]any{"type": item.Type, "reason": item.Reason, "action": item.Action, "count": item.Count, "regarding": map[string]string{"api_version": item.InvolvedObject.APIVersion, "kind": item.InvolvedObject.Kind, "namespace": item.InvolvedObject.Namespace, "name": item.InvolvedObject.Name, "uid": string(item.InvolvedObject.UID)}})
}

func summarizeStorageClass(object any) (json.RawMessage, error) {
	item, ok := object.(*storagev1.StorageClass)
	if !ok {
		return nil, fmt.Errorf("unexpected object %T", object)
	}
	accessModes := []string{"RWO"}
	if item.Annotations["kupilot.io/access-modes"] == "RWO,RWX" || item.Annotations["kupilot.io/access-modes"] == "RWX,RWO" {
		accessModes = []string{"RWO", "RWX"}
	}
	reclaimPolicy := ""
	if item.ReclaimPolicy != nil {
		reclaimPolicy = string(*item.ReclaimPolicy)
	}
	volumeBindingMode := ""
	if item.VolumeBindingMode != nil {
		volumeBindingMode = string(*item.VolumeBindingMode)
	}
	return marshal(map[string]any{
		"provisioner": item.Provisioner, "reclaim_policy": reclaimPolicy,
		"volume_binding_mode": volumeBindingMode, "allow_expansion": item.AllowVolumeExpansion != nil && *item.AllowVolumeExpansion,
		"access_modes": accessModes,
	})
}

func valueOrZero(value *int32) int32 {
	if value == nil {
		return 0
	}
	return *value
}

func containerState(state corev1.ContainerState) map[string]string {
	switch {
	case state.Running != nil:
		return map[string]string{"status": "running"}
	case state.Waiting != nil:
		return map[string]string{"status": "waiting", "reason": state.Waiting.Reason}
	case state.Terminated != nil:
		return map[string]string{"status": "terminated", "reason": state.Terminated.Reason, "exit_code": strconv.FormatInt(int64(state.Terminated.ExitCode), 10)}
	default:
		return map[string]string{"status": "unknown"}
	}
}

func podSecretReferences(item *corev1.Pod) []map[string]string {
	seen := map[string]map[string]string{}
	add := func(source, name, key string) {
		if name == "" {
			return
		}
		id := source + "\x00" + name + "\x00" + key
		seen[id] = map[string]string{"source": source, "name": name, "key": key}
	}
	for _, volume := range item.Spec.Volumes {
		if volume.Secret != nil {
			add("volume", volume.Secret.SecretName, "")
		}
	}
	for _, container := range append(append([]corev1.Container{}, item.Spec.InitContainers...), item.Spec.Containers...) {
		for _, source := range container.EnvFrom {
			if source.SecretRef != nil {
				add("env_from", source.SecretRef.Name, "")
			}
		}
		for _, variable := range container.Env {
			if variable.ValueFrom != nil && variable.ValueFrom.SecretKeyRef != nil {
				add("env", variable.ValueFrom.SecretKeyRef.Name, variable.ValueFrom.SecretKeyRef.Key)
			}
		}
	}
	result := make([]map[string]string, 0, len(seen))
	keys := make([]string, 0, len(seen))
	for key := range seen {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		result = append(result, seen[key])
	}
	return result
}
