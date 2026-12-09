package agentcommands

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic/fake"
	typedfake "k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestKubernetesExposureApplierUsesNamespaceScopedSSA(t *testing.T) {
	namespace := "kupilot-network"
	client := typedfake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace, Labels: map[string]string{"kupilot.io/managed": "true"}}})
	var service *corev1.Service
	client.Fake.PrependReactor("patch", "services", func(action ktesting.Action) (bool, runtime.Object, error) {
		patch := action.(ktesting.PatchAction)
		if patch.GetNamespace() != namespace || patch.GetPatchType() != types.ApplyPatchType {
			t.Fatalf("Service apply escaped namespace or SSA: namespace=%s type=%s", patch.GetNamespace(), patch.GetPatchType())
		}
		if err := json.Unmarshal(patch.GetPatch(), &service); err != nil {
			t.Fatal(err)
		}
		return true, service.DeepCopy(), nil
	})
	dynamicClient := fake.NewSimpleDynamicClient(runtime.NewScheme())
	var route *unstructured.Unstructured
	dynamicClient.PrependReactor("patch", "httproutes", func(action ktesting.Action) (bool, runtime.Object, error) {
		patch := action.(ktesting.PatchAction)
		if patch.GetNamespace() != namespace || patch.GetPatchType() != types.ApplyPatchType {
			t.Fatalf("HTTPRoute apply escaped namespace or SSA: namespace=%s type=%s", patch.GetNamespace(), patch.GetPatchType())
		}
		route = &unstructured.Unstructured{}
		if err := json.Unmarshal(patch.GetPatch(), &route.Object); err != nil {
			t.Fatal(err)
		}
		route.Object["status"] = map[string]any{"parents": []any{map[string]any{"conditions": []any{
			map[string]any{"type": "Accepted", "status": "True", "reason": "Accepted"},
			map[string]any{"type": "ResolvedRefs", "status": "True", "reason": "ResolvedRefs"},
			map[string]any{"type": "Programmed", "status": "True", "reason": "Programmed"},
		}}}}
		return true, route.DeepCopy(), nil
	})
	var certificate *unstructured.Unstructured
	dynamicClient.PrependReactor("patch", "certificates", func(action ktesting.Action) (bool, runtime.Object, error) {
		patch := action.(ktesting.PatchAction)
		if patch.GetNamespace() != namespace || patch.GetPatchType() != types.ApplyPatchType {
			t.Fatalf("Certificate apply escaped namespace or SSA: namespace=%s type=%s", patch.GetNamespace(), patch.GetPatchType())
		}
		certificate = &unstructured.Unstructured{}
		if err := json.Unmarshal(patch.GetPatch(), &certificate.Object); err != nil {
			t.Fatal(err)
		}
		certificate.Object["status"] = map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": "True", "reason": "Ready"}}}
		return true, certificate.DeepCopy(), nil
	})
	payload := exposurePayloadFixture()
	result, err := (KubernetesExposureApplier{Client: client, Dynamic: dynamicClient, Timeout: time.Second}).ApplyExposure(namespace, payload)
	if err != nil {
		t.Fatal(err)
	}
	if service == nil || service.Name != "demo-app-svc" || service.Spec.Ports[0].Port != 8080 || service.Spec.Selector["kupilot.io/application-id"] == "" {
		t.Fatalf("unexpected Service: %+v", service)
	}
	if route == nil || route.GetName() != "demo-app-route" || certificate == nil || certificate.GetName() != "demo-app-cert" {
		t.Fatalf("unexpected HTTPRoute: %+v", route)
	}
	hostnames, _, _ := unstructured.NestedStringSlice(route.Object, "spec", "hostnames")
	if len(hostnames) != 1 || hostnames[0] != "demo.apps.example.test" || strings.Contains(string(result), namespace) || !strings.Contains(string(result), `"gateway_status":"ready"`) || !strings.Contains(string(result), `"tls_status":"ready"`) {
		t.Fatalf("route/result contract mismatch: hostnames=%v result=%s", hostnames, result)
	}
}

func TestKubernetesExposureApplierRejectsUnmanagedNamespaceAndBadDomain(t *testing.T) {
	client := typedfake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "kupilot-network"}})
	applier := KubernetesExposureApplier{Client: client, Dynamic: fake.NewSimpleDynamicClient(runtime.NewScheme())}
	if _, err := applier.ApplyExposure("kupilot-network", exposurePayloadFixture()); err == nil || !strings.Contains(err.Error(), "not managed") {
		t.Fatalf("unmanaged namespace was accepted: %v", err)
	}
	client = typedfake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "kupilot-network", Labels: map[string]string{"kupilot.io/managed": "true"}}})
	payload := []byte(strings.Replace(string(exposurePayloadFixture()), "demo.apps.example.test", "10.0.0.1", 1))
	if _, err := (KubernetesExposureApplier{Client: client, Dynamic: fake.NewSimpleDynamicClient(runtime.NewScheme())}).ApplyExposure("kupilot-network", payload); err == nil || !strings.Contains(err.Error(), "invalid") {
		t.Fatalf("IP address exposure was accepted: %v", err)
	}
}

func TestExposureConditionProjectionBoundsControllerReasons(t *testing.T) {
	route := &unstructured.Unstructured{Object: map[string]any{
		"status": map[string]any{
			"parents": []any{
				map[string]any{"conditions": []any{
					map[string]any{"type": "Accepted", "status": "False", "reason": "unsafe reason with spaces"},
					map[string]any{"type": "ResolvedRefs", "status": "Unknown", "reason": "Resolving"},
					map[string]any{"type": "Programmed", "status": "True", "reason": "Programmed"},
				}},
			},
		},
	}}
	gateway, gatewayReason, backend, backendReason := routeConditionStates(route)
	if gateway != "failed" || gatewayReason != "Unknown" || backend != "pending" || backendReason != "Resolving" {
		t.Fatalf("unsafe or independent route conditions were projected incorrectly: gateway=%s/%s backend=%s/%s", gateway, gatewayReason, backend, backendReason)
	}
	certificate := &unstructured.Unstructured{Object: map[string]any{"status": map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": "True", "reason": strings.Repeat("x", 65)}}}}}
	tls, tlsReason := certificateConditionState(certificate)
	if tls != "ready" || tlsReason != "Unknown" {
		t.Fatalf("Certificate reason was not bounded: %s/%s", tls, tlsReason)
	}
}

func exposurePayloadFixture() json.RawMessage {
	value := map[string]any{
		"exposure_id": uuid.NewString(), "application_id": uuid.NewString(), "service_name": "demo-app-svc", "route_name": "demo-app-route",
		"fqdn": "demo.apps.example.test", "service_port": 8080, "protocol": "https", "gateway_name": "kupilot-shared", "gateway_namespace": "kupilot-system", "gateway_section": "https",
		"certificate_name": "demo-app-cert", "issuer_name": "kupilot-dns01", "issuer_kind": "ClusterIssuer",
	}
	payload, _ := json.Marshal(value)
	return payload
}
