package agentcommands

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const (
	maxReleaseLogBytes       = 128 * 1024
	maxReleaseLogResultBytes = 160 * 1024
	maxReleaseLogLines       = 500
	maxReleaseLogLineBytes   = 16 * 1024
)

var sensitiveLogLinePattern = regexp.MustCompile(`(?i)(password|passwd|token|secret|authorization|api[_-]?key|private[_-]?key|bearer)[[:space:]]*[:= ]`)

type releaseLogPayload struct {
	ReleaseID    string `json:"release_id"`
	PodName      string `json:"pod_name,omitempty"`
	TailLines    int64  `json:"tail_lines"`
	SinceSeconds int64  `json:"since_seconds"`
	MaxBytes     int64  `json:"max_bytes"`
}

type releaseLogResult struct {
	PodName        string    `json:"pod_name"`
	Container      string    `json:"container"`
	Logs           string    `json:"logs"`
	Lines          int       `json:"lines"`
	Truncated      bool      `json:"truncated"`
	CollectedAt    time.Time `json:"collected_at"`
	ExecutionCount int       `json:"execution_count"`
}

type KubernetesReleaseLogReader struct {
	Client  kubernetes.Interface
	Timeout time.Duration
}

func (r KubernetesReleaseLogReader) ReadReleaseLogs(namespace string, payload json.RawMessage) (json.RawMessage, error) {
	if r.Client == nil || !namespacePattern.MatchString(namespace) || !strings.HasPrefix(namespace, "kupilot-") {
		return nil, fmt.Errorf("release log reader is not configured for a managed namespace")
	}
	var input releaseLogPayload
	decoder := json.NewDecoder(strings.NewReader(string(payload)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || !validReleaseLogPayload(input) {
		return nil, fmt.Errorf("invalid release log payload")
	}
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	ns, err := r.Client.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
	if err != nil || ns.Labels["kupilot.io/managed"] != "true" {
		return nil, fmt.Errorf("target namespace is not managed by KubePilot")
	}
	podName := input.PodName
	if podName == "" {
		pods, listErr := r.Client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: "kupilot.io/release-id=" + input.ReleaseID})
		if listErr != nil || len(pods.Items) == 0 {
			return nil, fmt.Errorf("no Pod belongs to the requested release")
		}
		latest := pods.Items[0]
		for index := 1; index < len(pods.Items); index++ {
			if pods.Items[index].CreationTimestamp.After(latest.CreationTimestamp.Time) {
				latest = pods.Items[index]
			}
		}
		podName = latest.Name
	}
	pod, err := r.Client.CoreV1().Pods(namespace).Get(ctx, podName, metav1.GetOptions{})
	if err != nil || pod.Labels["kupilot.io/release-id"] != input.ReleaseID {
		return nil, fmt.Errorf("Pod does not belong to the requested release")
	}
	containerFound := false
	for _, container := range pod.Spec.Containers {
		if container.Name == "application" {
			containerFound = true
			break
		}
	}
	if !containerFound {
		return nil, fmt.Errorf("release Pod has no application container")
	}
	tail, since, limit := input.TailLines, input.SinceSeconds, input.MaxBytes
	raw, err := r.Client.CoreV1().Pods(namespace).GetLogs(podName, &corev1.PodLogOptions{Container: "application", TailLines: &tail, SinceSeconds: &since, LimitBytes: &limit, Timestamps: true}).DoRaw(ctx)
	if err != nil {
		return nil, fmt.Errorf("read release Pod logs: %w", err)
	}
	logs, lines, redactionTruncated := redactReleaseLogs(raw, int(input.MaxBytes))
	return json.Marshal(releaseLogResult{PodName: podName, Container: "application", Logs: logs, Lines: lines, Truncated: len(raw) >= int(input.MaxBytes) || redactionTruncated, CollectedAt: time.Now().UTC(), ExecutionCount: 1})
}

func validReleaseLogPayload(value releaseLogPayload) bool {
	return uuid.Validate(value.ReleaseID) == nil && (value.PodName == "" || namespacePattern.MatchString(value.PodName)) && value.TailLines >= 1 && value.TailLines <= maxReleaseLogLines && value.SinceSeconds >= 1 && value.SinceSeconds <= 86400 && value.MaxBytes >= 1024 && value.MaxBytes <= maxReleaseLogBytes
}

func redactReleaseLogs(raw []byte, maxBytes int) (string, int, bool) {
	text := strings.ReplaceAll(string(raw), "\x00", "")
	lines := strings.Split(text, "\n")
	result := make([]string, 0, len(lines))
	truncated := false
	for _, line := range lines {
		if line == "" {
			continue
		}
		if len(line) > maxReleaseLogLineBytes {
			line = line[:maxReleaseLogLineBytes]
			truncated = true
		}
		if sensitiveLogLinePattern.MatchString(line) || strings.Contains(line, "PRIVATE KEY") {
			line = "[REDACTED SENSITIVE LOG LINE]"
		}
		result = append(result, line)
		if len(result) >= maxReleaseLogLines {
			truncated = true
			break
		}
	}
	joined := strings.Join(result, "\n")
	if len(joined) > maxBytes {
		joined = joined[len(joined)-maxBytes:]
		truncated = true
	}
	return joined, len(result), truncated
}
