package agentcommands

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

var exposureFQDNPattern = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

type KubernetesExposureApplier struct {
	Client        kubernetes.Interface
	Dynamic       dynamic.Interface
	Timeout       time.Duration
	ConditionWait time.Duration
}

type kubernetesExposurePayload struct {
	ExposureID       string `json:"exposure_id"`
	ApplicationID    string `json:"application_id"`
	ServiceName      string `json:"service_name"`
	RouteName        string `json:"route_name"`
	FQDN             string `json:"fqdn"`
	ServicePort      int32  `json:"service_port"`
	Protocol         string `json:"protocol"`
	GatewayName      string `json:"gateway_name"`
	GatewayNamespace string `json:"gateway_namespace"`
	GatewaySection   string `json:"gateway_section"`
	CertificateName  string `json:"certificate_name"`
	IssuerName       string `json:"issuer_name"`
	IssuerKind       string `json:"issuer_kind"`
}

var httpRouteGVR = schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}
var certificateGVR = schema.GroupVersionResource{Group: "cert-manager.io", Version: "v1", Resource: "certificates"}

func (a KubernetesExposureApplier) ApplyExposure(namespace string, payload json.RawMessage) (json.RawMessage, error) {
	if a.Client == nil || a.Dynamic == nil || !namespacePattern.MatchString(namespace) || !strings.HasPrefix(namespace, "kupilot-") {
		return nil, fmt.Errorf("exposure executor is not configured for a managed namespace")
	}
	var input kubernetesExposurePayload
	decoder := json.NewDecoder(strings.NewReader(string(payload)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || !validKubernetesExposurePayload(input) {
		return nil, fmt.Errorf("invalid Kubernetes exposure payload")
	}
	timeout := a.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	ns, err := a.Client.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
	if err != nil || ns.Labels["kupilot.io/managed"] != "true" {
		return nil, fmt.Errorf("target namespace is not managed by KubePilot")
	}
	labels := map[string]string{
		"app.kubernetes.io/name":       input.ServiceName,
		"app.kubernetes.io/managed-by": "kubepilot",
		"kupilot.io/application-id":    input.ApplicationID,
		"kupilot.io/exposure-id":       input.ExposureID,
	}
	selector := map[string]string{"app.kubernetes.io/name": strings.TrimSuffix(input.ServiceName, "-svc"), "kupilot.io/application-id": input.ApplicationID}
	service := corev1.Service{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Service"},
		ObjectMeta: metav1.ObjectMeta{Name: input.ServiceName, Namespace: namespace, Labels: labels},
		Spec:       corev1.ServiceSpec{Selector: selector, Ports: []corev1.ServicePort{{Name: input.Protocol, Port: input.ServicePort, Protocol: corev1.ProtocolTCP}}},
	}
	serviceJSON, _ := json.Marshal(service)
	force := true
	if _, err = a.Client.CoreV1().Services(namespace).Patch(ctx, input.ServiceName, types.ApplyPatchType, serviceJSON, metav1.PatchOptions{FieldManager: "kubepilot-agent", Force: &force}); err != nil {
		return nil, fmt.Errorf("server-side apply Service: %w", err)
	}
	route := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "gateway.networking.k8s.io/v1",
		"kind":       "HTTPRoute",
		"metadata":   map[string]any{"name": input.RouteName, "namespace": namespace, "labels": labels},
		"spec": map[string]any{
			"hostnames":  []any{input.FQDN},
			"parentRefs": []any{map[string]any{"name": input.GatewayName, "namespace": input.GatewayNamespace, "sectionName": input.GatewaySection}},
			"rules":      []any{map[string]any{"backendRefs": []any{map[string]any{"name": input.ServiceName, "port": int64(input.ServicePort)}}}},
		},
	}}
	routeJSON, _ := json.Marshal(route)
	appliedRoute, err := a.Dynamic.Resource(httpRouteGVR).Namespace(namespace).Patch(ctx, input.RouteName, types.ApplyPatchType, routeJSON, metav1.PatchOptions{FieldManager: "kubepilot-agent", Force: &force})
	if err != nil {
		return nil, fmt.Errorf("server-side apply HTTPRoute: %w", err)
	}
	var appliedCertificate *unstructured.Unstructured
	if input.Protocol == "https" {
		certificate := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "cert-manager.io/v1",
			"kind":       "Certificate",
			"metadata":   map[string]any{"name": input.CertificateName, "namespace": namespace, "labels": labels},
			"spec": map[string]any{
				"secretName": input.CertificateName + "-tls",
				"dnsNames":   []any{input.FQDN},
				"issuerRef":  map[string]any{"name": input.IssuerName, "kind": input.IssuerKind, "group": "cert-manager.io"},
			},
		}}
		certificateJSON, _ := json.Marshal(certificate)
		appliedCertificate, err = a.Dynamic.Resource(certificateGVR).Namespace(namespace).Patch(ctx, input.CertificateName, types.ApplyPatchType, certificateJSON, metav1.PatchOptions{FieldManager: "kubepilot-agent", Force: &force})
		if err != nil {
			return nil, fmt.Errorf("server-side apply Certificate: %w", err)
		}
	}
	wait := a.ConditionWait
	if wait <= 0 {
		wait = 5 * time.Second
	}
	gatewayStatus, gatewayReason, backendStatus, backendReason, tlsStatus, tlsReason := observeExposureConditions(ctx, a.Dynamic, namespace, input, appliedRoute, appliedCertificate, wait)
	return json.Marshal(map[string]any{
		"service_applied": true, "route_applied": true, "certificate_applied": input.Protocol == "https", "execution_count": 1,
		"gateway_status": gatewayStatus, "gateway_reason": gatewayReason,
		"backend_status": backendStatus, "backend_reason": backendReason,
		"tls_status": tlsStatus, "tls_reason": tlsReason,
	})
}

func validKubernetesExposurePayload(value kubernetesExposurePayload) bool {
	certificateValid := value.Protocol == "http" || (namespacePattern.MatchString(value.CertificateName) && namespacePattern.MatchString(value.IssuerName) && (value.IssuerKind == "Issuer" || value.IssuerKind == "ClusterIssuer"))
	return value.ExposureID != "" && value.ApplicationID != "" && namespacePattern.MatchString(value.ServiceName) && namespacePattern.MatchString(value.RouteName) && len(value.FQDN) <= 253 && exposureFQDNPattern.MatchString(value.FQDN) && value.ServicePort > 0 && value.ServicePort <= 65535 && (value.Protocol == "http" || value.Protocol == "https") && namespacePattern.MatchString(value.GatewayName) && namespacePattern.MatchString(value.GatewayNamespace) && value.GatewaySection == value.Protocol && certificateValid
}

func observeExposureConditions(ctx context.Context, client dynamic.Interface, namespace string, input kubernetesExposurePayload, route, certificate *unstructured.Unstructured, wait time.Duration) (string, string, string, string, string, string) {
	deadline := time.Now().Add(wait)
	for {
		gatewayStatus, gatewayReason, backendStatus, backendReason := routeConditionStates(route)
		tlsStatus, tlsReason := "not_applicable", "HTTP"
		if input.Protocol == "https" {
			tlsStatus, tlsReason = certificateConditionState(certificate)
		}
		if (gatewayStatus != "pending" && backendStatus != "pending" && tlsStatus != "pending") || !time.Now().Before(deadline) {
			return gatewayStatus, gatewayReason, backendStatus, backendReason, tlsStatus, tlsReason
		}
		select {
		case <-ctx.Done():
			return gatewayStatus, gatewayReason, backendStatus, backendReason, tlsStatus, tlsReason
		case <-time.After(250 * time.Millisecond):
		}
		if current, err := client.Resource(httpRouteGVR).Namespace(namespace).Get(ctx, input.RouteName, metav1.GetOptions{}); err == nil {
			route = current
		}
		if input.Protocol == "https" {
			if current, err := client.Resource(certificateGVR).Namespace(namespace).Get(ctx, input.CertificateName, metav1.GetOptions{}); err == nil {
				certificate = current
			}
		}
	}
}

func routeConditionStates(route *unstructured.Unstructured) (string, string, string, string) {
	conditions := map[string]map[string]string{}
	if route != nil {
		parents, _, _ := unstructured.NestedSlice(route.Object, "status", "parents")
		for _, parent := range parents {
			parentMap, _ := parent.(map[string]any)
			items, _, _ := unstructured.NestedSlice(parentMap, "conditions")
			collectExposureConditions(conditions, items)
		}
		items, _, _ := unstructured.NestedSlice(route.Object, "status", "conditions")
		collectExposureConditions(conditions, items)
	}
	accepted, acceptedReason := conditionState(conditions, "Accepted")
	programmed, programmedReason := conditionState(conditions, "Programmed")
	resolved, resolvedReason := conditionState(conditions, "ResolvedRefs")
	gateway, gatewayReason := combineConditionStates(accepted, acceptedReason, programmed, programmedReason)
	return gateway, gatewayReason, resolved, resolvedReason
}

func certificateConditionState(certificate *unstructured.Unstructured) (string, string) {
	conditions := map[string]map[string]string{}
	if certificate != nil {
		items, _, _ := unstructured.NestedSlice(certificate.Object, "status", "conditions")
		collectExposureConditions(conditions, items)
	}
	return conditionState(conditions, "Ready")
}

func collectExposureConditions(target map[string]map[string]string, items []any) {
	for _, item := range items {
		condition, ok := item.(map[string]any)
		if !ok {
			continue
		}
		typ, _ := condition["type"].(string)
		status, _ := condition["status"].(string)
		reason, _ := condition["reason"].(string)
		if typ != "" {
			target[typ] = map[string]string{"status": status, "reason": boundedConditionReason(reason)}
		}
	}
}

func conditionState(conditions map[string]map[string]string, typ string) (string, string) {
	condition, ok := conditions[typ]
	if !ok {
		return "pending", "Awaiting" + typ
	}
	if condition["status"] == "True" {
		return "ready", condition["reason"]
	}
	if condition["status"] == "False" {
		return "failed", condition["reason"]
	}
	return "pending", condition["reason"]
}

func combineConditionStates(left, leftReason, right, rightReason string) (string, string) {
	if left == "failed" {
		return left, leftReason
	}
	if right == "failed" {
		return right, rightReason
	}
	if left == "ready" && right == "ready" {
		return "ready", rightReason
	}
	if left != "ready" {
		return "pending", leftReason
	}
	return "pending", rightReason
}

func boundedConditionReason(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 64 {
		return "Unknown"
	}
	for _, char := range value {
		if !(char == '-' || char == '_' || char == '.' || char >= '0' && char <= '9' || char >= 'A' && char <= 'Z' || char >= 'a' && char <= 'z') {
			return "Unknown"
		}
	}
	return value
}
