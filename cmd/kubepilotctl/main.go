package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/kubepilot/kubepilot/internal/buildinfo"
)

var runDiagnosticCommand = func(ctx context.Context, name string, args ...string) ([]byte, error) {
	command := exec.CommandContext(ctx, name, args...)
	return command.CombinedOutput()
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "version":
		fmt.Printf("kubepilotctl %s (%s)\n", buildinfo.Version, buildinfo.Commit)
	case "status", "verify":
		err = check(os.Args[1], os.Args[2:])
	case "diagnose":
		err = diagnose(os.Args[2:])
	case "backup":
		err = backup(os.Args[2:])
	case "restore":
		err = restore(os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", redact(err.Error()))
		os.Exit(1)
	}
}

func usage() {
	fmt.Println("kubepilotctl <version|status|verify|diagnose|backup|restore>")
}

func check(command string, args []string) error {
	set := flag.NewFlagSet(command, flag.ContinueOnError)
	api := set.String("api", env("KUPILOT_API_URL", "http://127.0.0.1:18080"), "API base URL")
	if err := set.Parse(args); err != nil {
		return err
	}
	path := "/healthz"
	if command == "verify" {
		path = "/readyz"
	}
	client := &http.Client{Timeout: 5 * time.Second}
	response, err := client.Get(strings.TrimRight(*api, "/") + path)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("control plane returned HTTP %d: %s", response.StatusCode, body)
	}
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		return err
	}
	pretty, _ := json.MarshalIndent(value, "", "  ")
	fmt.Println(string(pretty))
	if command == "verify" {
		if checks, ok := value.(map[string]any)["data"].(map[string]any)["checks"].(map[string]any); ok {
			for name, status := range checks {
				if status != "ok" {
					return fmt.Errorf("dependency check %s failed: %v", name, status)
				}
			}
		}
	}
	return nil
}

func diagnose(args []string) error {
	set := flag.NewFlagSet("diagnose", flag.ContinueOnError)
	output := set.String("output", "kupilot-diagnostic.tar.gz", "diagnostic archive")
	api := set.String("api", env("KUPILOT_API_URL", "http://127.0.0.1:18080"), "API base URL")
	kubeContext := set.String("kube-context", os.Getenv("KUPILOT_KUBE_CONTEXT"), "explicit Kubernetes context to inspect")
	namespace := set.String("namespace", env("KUPILOT_NAMESPACE", "kupilot-system"), "KubePilot namespace")
	if err := set.Parse(args); err != nil {
		return err
	}
	if *namespace == "" || strings.ContainsAny(*namespace, "/\\") {
		return errors.New("--namespace must be a Kubernetes namespace name")
	}
	file, err := os.OpenFile(*output, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	gz := gzip.NewWriter(file)
	defer gz.Close()
	tw := tar.NewWriter(gz)
	defer tw.Close()
	contents := map[string]string{"version.txt": buildinfo.Version + "\n", "generated-at.txt": time.Now().UTC().Format(time.RFC3339) + "\n"}
	client := &http.Client{Timeout: 5 * time.Second}
	for _, path := range []string{"/healthz", "/readyz", "/api/v1/version"} {
		response, requestErr := client.Get(strings.TrimRight(*api, "/") + path)
		if requestErr != nil {
			contents[filepath.Base(path)+".txt"] = redact(requestErr.Error())
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
		response.Body.Close()
		contents[strings.ReplaceAll(strings.Trim(path, "/"), "/", "-")+".json"] = redact(string(body))
	}
	if *kubeContext != "" {
		commands := []struct {
			file string
			args []string
		}{
			{"kubernetes-version.json", []string{"--context", *kubeContext, "version", "-o", "json"}},
			{"kubernetes-deployments.txt", []string{"--context", *kubeContext, "-n", *namespace, "get", "deployments", "-o", "custom-columns=NAME:.metadata.name,AVAILABLE:.status.availableReplicas,READY:.status.readyReplicas,UPDATED:.status.updatedReplicas", "--no-headers"}},
			{"kubernetes-pods.txt", []string{"--context", *kubeContext, "-n", *namespace, "get", "pods", "-o", "custom-columns=NAME:.metadata.name,PHASE:.status.phase", "--no-headers"}},
			{"kubernetes-jobs.txt", []string{"--context", *kubeContext, "-n", *namespace, "get", "jobs", "-o", "custom-columns=NAME:.metadata.name,SUCCEEDED:.status.succeeded,FAILED:.status.failed", "--no-headers"}},
		}
		for _, item := range commands {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			result, commandErr := runDiagnosticCommand(ctx, "kubectl", item.args...)
			cancel()
			if len(result) > 1<<20 {
				result = result[:1<<20]
			}
			if commandErr != nil {
				result = append(result, []byte("\ncommand_error="+commandErr.Error())...)
			}
			contents[item.file] = redact(string(result))
		}
	} else {
		contents["kubernetes-skipped.txt"] = "Kubernetes collection skipped: pass --kube-context explicitly to select a cluster.\n"
	}
	names := make([]string, 0, len(contents)+1)
	for name := range contents {
		names = append(names, name)
	}
	sort.Strings(names)
	manifest, err := json.MarshalIndent(map[string]any{
		"schema_version": 1,
		"generated_at":   time.Now().UTC().Format(time.RFC3339),
		"entries":        names,
		"kubernetes":     *kubeContext != "",
		"namespace":      *namespace,
		"redaction":      "credentials, bearer tokens, private keys and database passwords",
	}, "", "  ")
	if err != nil {
		return err
	}
	contents["manifest.json"] = string(manifest) + "\n"
	names = append(names, "manifest.json")
	sort.Strings(names)
	for _, name := range names {
		content := contents[name]
		header := &tar.Header{Name: name, Mode: 0o600, Size: int64(len(content)), ModTime: time.Now()}
		if err := tw.WriteHeader(header); err != nil {
			return err
		}
		if _, err := io.WriteString(tw, content); err != nil {
			return err
		}
	}
	fmt.Println(*output)
	return nil
}

func readDiagnosticArchive(path string) (map[string][]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	reader := tar.NewReader(gz)
	entries := map[string][]byte{}
	for {
		header, nextErr := reader.Next()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			return nil, nextErr
		}
		if header.Size > 1<<20 || header.Mode&0o077 != 0 {
			return nil, fmt.Errorf("unsafe diagnostic entry %s", header.Name)
		}
		content, readErr := io.ReadAll(io.LimitReader(reader, (1<<20)+1))
		if readErr != nil || len(content) > 1<<20 {
			return nil, fmt.Errorf("invalid diagnostic entry %s", header.Name)
		}
		entries[header.Name] = content
	}
	return entries, nil
}

func backup(args []string) error {
	set := flag.NewFlagSet("backup", flag.ContinueOnError)
	databaseURL := set.String("database-url", os.Getenv("DATABASE_URL"), "PostgreSQL URL")
	output := set.String("output", "kupilot-backup.dump", "backup file")
	if err := set.Parse(args); err != nil {
		return err
	}
	if *databaseURL == "" {
		return errors.New("--database-url or DATABASE_URL is required")
	}
	command := exec.Command("pg_dump", "--format=custom", "--file", *output, *databaseURL)
	command.Stderr = os.Stderr
	if err := command.Run(); err != nil {
		return fmt.Errorf("pg_dump failed: %w", err)
	}
	fmt.Println(*output)
	return nil
}

func restore(args []string) error {
	set := flag.NewFlagSet("restore", flag.ContinueOnError)
	databaseURL := set.String("database-url", os.Getenv("DATABASE_URL"), "target PostgreSQL URL")
	input := set.String("input", "", "backup file")
	checkOnly := set.Bool("check-only", false, "validate backup without restoring")
	if err := set.Parse(args); err != nil {
		return err
	}
	if *input == "" {
		return errors.New("--input is required")
	}
	if _, err := os.Stat(*input); err != nil {
		return err
	}
	if *checkOnly {
		command := exec.Command("pg_restore", "--list", *input)
		command.Stdout = io.Discard
		command.Stderr = os.Stderr
		return command.Run()
	}
	if *databaseURL == "" {
		return errors.New("--database-url or DATABASE_URL is required")
	}
	command := exec.Command("pg_restore", "--clean", "--if-exists", "--no-owner", "--dbname", *databaseURL, *input)
	command.Stderr = os.Stderr
	return command.Run()
}

func redact(value string) string {
	patterns := []struct {
		expression  string
		replacement string
	}{
		{`(?is)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`, `[REDACTED PRIVATE KEY]`},
		{`(?i)(authorization\s*:\s*bearer\s+)[^\s"']+`, `${1}[REDACTED]`},
		{`(?i)(\bbearer\s+)[A-Za-z0-9._~+/-]+=*`, `${1}[REDACTED]`},
		{`(?i)("(?:password|passwd|token|secret|client_secret|access_key_secret)"\s*:\s*")[^"]*(")`, `${1}[REDACTED]${2}`},
		{`(?i)((?:password|passwd|token|secret|client_secret|access_key_secret)\s*[=:]\s*)[^\s,;"']+`, `${1}[REDACTED]`},
		{`(?i)(postgres(?:ql)?://[^:/\s]+:)[^@/\s]+(@)`, `${1}[REDACTED]${2}`},
	}
	for _, pattern := range patterns {
		value = regexp.MustCompile(pattern.expression).ReplaceAllString(value, pattern.replacement)
	}
	return value
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
