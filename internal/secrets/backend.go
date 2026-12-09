package secrets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

var (
	ErrInvalidReference = errors.New("invalid secret reference")
	ErrSecretNotFound   = errors.New("secret not found")
)

type Reference struct {
	Provider  string
	Namespace string
	Name      string
	Key       string
	Mount     string
	Path      string
}

type Backend interface {
	Get(context.Context, string) ([]byte, error)
}

func ParseReference(raw string) (Reference, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 512 {
		return Reference{}, ErrInvalidReference
	}
	parts := strings.SplitN(raw, "://", 2)
	if len(parts) != 2 {
		return Reference{}, ErrInvalidReference
	}
	provider := strings.ToLower(strings.TrimSpace(parts[0]))
	body := parts[1]
	pathAndKey := strings.SplitN(body, "#", 2)
	path := strings.Trim(pathAndKey[0], "/")
	key := ""
	if len(pathAndKey) == 2 {
		key = strings.TrimSpace(pathAndKey[1])
	}
	if key == "" || strings.Contains(key, "/") || path == "" {
		return Reference{}, ErrInvalidReference
	}
	switch provider {
	case "k8s", "kubernetes":
		segments := strings.Split(path, "/")
		if len(segments) != 2 || segments[0] == "" || segments[1] == "" {
			return Reference{}, ErrInvalidReference
		}
		return Reference{Provider: "kubernetes", Namespace: segments[0], Name: segments[1], Key: key}, nil
	case "vault":
		segments := strings.SplitN(path, "/", 2)
		if len(segments) != 2 || segments[0] == "" || segments[1] == "" {
			return Reference{}, ErrInvalidReference
		}
		for _, segment := range strings.Split(segments[1], "/") {
			if segment == "" || segment == "." || segment == ".." {
				return Reference{}, ErrInvalidReference
			}
		}
		return Reference{Provider: "vault", Mount: segments[0], Path: segments[1], Key: key}, nil
	default:
		return Reference{}, ErrInvalidReference
	}
}

type KubernetesBackend struct {
	Client           kubernetes.Interface
	DefaultNamespace string
}

func (b KubernetesBackend) Get(ctx context.Context, raw string) ([]byte, error) {
	ref, err := ParseReference(raw)
	if err != nil || ref.Provider != "kubernetes" || b.Client == nil {
		return nil, ErrInvalidReference
	}
	secret, err := b.Client.CoreV1().Secrets(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return nil, ErrSecretNotFound
		}
		return nil, fmt.Errorf("read Kubernetes Secret: %w", err)
	}
	value, ok := secret.Data[ref.Key]
	if !ok {
		return nil, ErrSecretNotFound
	}
	return append([]byte(nil), value...), nil
}

type VaultKV2Backend struct {
	BaseURL    string
	Token      string
	HTTPClient *http.Client
}

func (b VaultKV2Backend) Get(ctx context.Context, raw string) ([]byte, error) {
	ref, err := ParseReference(raw)
	if err != nil || ref.Provider != "vault" || strings.TrimSpace(b.BaseURL) == "" || strings.TrimSpace(b.Token) == "" {
		return nil, ErrInvalidReference
	}
	base, err := url.Parse(strings.TrimRight(b.BaseURL, "/"))
	if err != nil || base.Scheme == "" || base.Host == "" {
		return nil, ErrInvalidReference
	}
	segments := strings.Split(strings.Trim(ref.Path, "/"), "/")
	for _, segment := range segments {
		if segment == "" || segment == "." || segment == ".." {
			return nil, ErrInvalidReference
		}
	}
	base.Path = strings.TrimRight(base.Path, "/") + "/v1/" + url.PathEscape(ref.Mount) + "/data/" + strings.Join(escapePathSegments(segments), "/")
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, base.String(), nil)
	if err != nil {
		return nil, ErrInvalidReference
	}
	request.Header.Set("X-Vault-Token", b.Token)
	client := b.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("read Vault secret: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return nil, ErrSecretNotFound
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return nil, fmt.Errorf("read Vault secret: status %d", response.StatusCode)
	}
	var envelope struct {
		Data struct {
			Data map[string]json.RawMessage `json:"data"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&envelope); err != nil {
		return nil, fmt.Errorf("decode Vault secret: %w", err)
	}
	rawValue, ok := envelope.Data.Data[ref.Key]
	if !ok {
		return nil, ErrSecretNotFound
	}
	var text string
	if json.Unmarshal(rawValue, &text) == nil {
		return []byte(text), nil
	}
	var encoded []byte
	if json.Unmarshal(rawValue, &encoded) == nil {
		return encoded, nil
	}
	return nil, ErrSecretNotFound
}

func escapePathSegments(segments []string) []string {
	result := make([]string, len(segments))
	for index, segment := range segments {
		result[index] = url.PathEscape(segment)
	}
	return result
}
