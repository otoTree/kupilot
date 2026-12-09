package provisioning

import (
	"bufio"
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/providers"
)

// HostPreflightCommand is intentionally static: no user input or credential material is
// interpolated into the command sent to a host.
const HostPreflightCommand = `set -eu; printf 'os=%s\n' "$(uname -s)"; printf 'arch=%s\n' "$(uname -m)"; printf 'kernel=%s\n' "$(uname -r)"; printf 'cpu=%s\n' "$(getconf _NPROCESSORS_ONLN)"; printf 'memory_bytes=%s\n' "$(awk '/MemTotal/{printf "%.0f",$2*1024; exit}' /proc/meminfo)"; printf 'swap_bytes=%s\n' "$(awk '/SwapTotal/{printf "%.0f",$2*1024; exit}' /proc/meminfo)"; printf 'disk_bytes=%s\n' "$(df -P -B1 / | awk 'NR==2{print $4}')"; offset="$(chronyc tracking 2>/dev/null | awk -F: '/Last offset/{gsub(/^[ +]+/,"",$2); printf "%.0f",$2+0; exit}' || true)"; printf 'clock_offset_seconds=%s\n' "${offset:-0}"; for port in 6443 9345; do if ss -H -lnt 2>/dev/null | awk '{print $4}' | grep -Eq "(^|:)${port}$"; then used=1; else used=0; fi; printf 'port_%s_in_use=%s\n' "$port" "$used"; done`

type HostFacts struct {
	OS                 string
	Arch               string
	Kernel             string
	CPU                int
	MemoryBytes        int64
	SwapBytes          int64
	DiskBytes          int64
	ClockOffsetSeconds int64
	PortsInUse         map[int]bool
}

type PreflightRequirements struct {
	OS                 string
	Arch               string
	MinCPU             int
	MinMemoryBytes     int64
	MinDiskBytes       int64
	MaxClockOffsetSecs int64
	MinKernelMajor     int
	MinKernelMinor     int
	RequireSwapOff     bool
	RequiredFreePorts  []int
}

func DefaultPreflightRequirements() PreflightRequirements {
	return PreflightRequirements{OS: "linux", Arch: "amd64", MinCPU: 2, MinMemoryBytes: 4 << 30, MinDiskBytes: 40 << 30, MaxClockOffsetSecs: 5, MinKernelMajor: 5, MinKernelMinor: 15, RequireSwapOff: true, RequiredFreePorts: []int{6443, 9345}}
}

func ParseHostFacts(output string) (HostFacts, error) {
	facts := HostFacts{PortsInUse: map[int]bool{}}
	seen := map[string]bool{}
	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || seen[key] {
			return HostFacts{}, fmt.Errorf("invalid host preflight line")
		}
		seen[key] = true
		switch key {
		case "os":
			facts.OS = strings.ToLower(strings.TrimSpace(value))
		case "arch":
			facts.Arch = normalizeArch(value)
		case "kernel":
			facts.Kernel = strings.TrimSpace(value)
		case "cpu":
			facts.CPU, ok = parsePositiveInt(value)
		case "memory_bytes":
			facts.MemoryBytes, ok = parsePositiveInt64(value)
		case "swap_bytes":
			facts.SwapBytes, ok = parseNonNegativeInt64(value)
		case "disk_bytes":
			facts.DiskBytes, ok = parsePositiveInt64(value)
		case "clock_offset_seconds":
			facts.ClockOffsetSeconds, ok = parseInt64(value)
		case "port_6443_in_use", "port_9345_in_use":
			var used int
			used, ok = parseZeroOrOne(value)
			port := 6443
			if key == "port_9345_in_use" {
				port = 9345
			}
			facts.PortsInUse[port] = used == 1
		default:
			return HostFacts{}, fmt.Errorf("unknown host preflight field %q", key)
		}
		if !ok {
			return HostFacts{}, fmt.Errorf("invalid host preflight value for %q", key)
		}
	}
	if err := scanner.Err(); err != nil {
		return HostFacts{}, err
	}
	for _, key := range []string{"os", "arch", "kernel", "cpu", "memory_bytes", "swap_bytes", "disk_bytes", "clock_offset_seconds", "port_6443_in_use", "port_9345_in_use"} {
		if !seen[key] {
			return HostFacts{}, fmt.Errorf("missing host preflight field %q", key)
		}
	}
	return facts, nil
}

func ValidateHostFacts(facts HostFacts, requirements PreflightRequirements) []providers.HostCheck {
	checks := []providers.HostCheck{
		{Name: "os", Status: "passed", Message: facts.OS},
		{Name: "arch", Status: "passed", Message: facts.Arch},
		{Name: "kernel", Status: "passed", Message: facts.Kernel},
		{Name: "cpu", Status: "passed", Message: strconv.Itoa(facts.CPU)},
		{Name: "memory", Status: "passed", Message: strconv.FormatInt(facts.MemoryBytes, 10)},
		{Name: "swap", Status: "passed", Message: strconv.FormatInt(facts.SwapBytes, 10)},
		{Name: "disk", Status: "passed", Message: strconv.FormatInt(facts.DiskBytes, 10)},
		{Name: "clock", Status: "passed", Message: strconv.FormatInt(facts.ClockOffsetSeconds, 10)},
	}
	checks[0] = requirementCheck("os", facts.OS == strings.ToLower(requirements.OS), facts.OS, "unsupported operating system")
	checks[1] = requirementCheck("arch", facts.Arch == strings.ToLower(requirements.Arch), facts.Arch, "unsupported architecture")
	checks[2] = requirementCheck("kernel", kernelAtLeast(facts.Kernel, requirements.MinKernelMajor, requirements.MinKernelMinor), facts.Kernel, "unsupported kernel")
	checks[3] = requirementCheck("cpu", facts.CPU >= requirements.MinCPU, strconv.Itoa(facts.CPU), "insufficient CPU")
	checks[4] = requirementCheck("memory", facts.MemoryBytes >= requirements.MinMemoryBytes, strconv.FormatInt(facts.MemoryBytes, 10), "insufficient memory")
	checks[5] = requirementCheck("swap", !requirements.RequireSwapOff || facts.SwapBytes == 0, strconv.FormatInt(facts.SwapBytes, 10), "swap must be disabled")
	checks[6] = requirementCheck("disk", facts.DiskBytes >= requirements.MinDiskBytes, strconv.FormatInt(facts.DiskBytes, 10), "insufficient disk")
	absOffset := facts.ClockOffsetSeconds
	if absOffset < 0 {
		absOffset = -absOffset
	}
	checks[7] = requirementCheck("clock", absOffset <= requirements.MaxClockOffsetSecs, strconv.FormatInt(facts.ClockOffsetSeconds, 10), "clock offset exceeds limit")
	for _, port := range requirements.RequiredFreePorts {
		used, observed := facts.PortsInUse[port]
		checks = append(checks, requirementCheck("port_"+strconv.Itoa(port), observed && !used, strconv.FormatBool(used), "required port is in use"))
	}
	return checks
}

func requirementCheck(name string, passed bool, value, failure string) providers.HostCheck {
	if passed {
		return providers.HostCheck{Name: name, Status: "passed", Message: value}
	}
	return providers.HostCheck{Name: name, Status: "failed", Message: failure}
}

type PreflightExecutor struct {
	Delegate     HostExecutor
	Requirements PreflightRequirements
}

func (e PreflightExecutor) Run(ctx context.Context, principal identity.Principal, hostID, command string, env map[string]string) (string, error) {
	if e.Delegate == nil {
		return "", fmt.Errorf("preflight executor is not configured")
	}
	output, err := e.Delegate.Run(ctx, principal, hostID, command, env)
	if err != nil || command != HostPreflightCommand {
		return output, err
	}
	facts, err := ParseHostFacts(output)
	if err != nil {
		return "", fmt.Errorf("host preflight output rejected")
	}
	requirements := e.Requirements
	if requirements.OS == "" {
		requirements = DefaultPreflightRequirements()
	}
	for _, check := range ValidateHostFacts(facts, requirements) {
		if check.Status != "passed" {
			return "", fmt.Errorf("host preflight failed: %s", check.Name)
		}
	}
	return output, nil
}

func parsePositiveInt(value string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(value))
	return n, err == nil && n > 0
}

func parsePositiveInt64(value string) (int64, bool) {
	n, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	return n, err == nil && n > 0
}

func parseNonNegativeInt64(value string) (int64, bool) {
	n, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	return n, err == nil && n >= 0
}

func parseInt64(value string) (int64, bool) {
	n, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	return n, err == nil
}

func parseZeroOrOne(value string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(value))
	return n, err == nil && (n == 0 || n == 1)
}

func normalizeArch(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "x86_64", "amd64":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	default:
		return strings.ToLower(strings.TrimSpace(value))
	}
}

func kernelAtLeast(value string, requiredMajor, requiredMinor int) bool {
	parts := strings.SplitN(value, ".", 3)
	if len(parts) < 2 {
		return false
	}
	major, errMajor := strconv.Atoi(parts[0])
	minor, errMinor := strconv.Atoi(parts[1])
	if errMajor != nil || errMinor != nil {
		return false
	}
	return major > requiredMajor || (major == requiredMajor && minor >= requiredMinor)
}
