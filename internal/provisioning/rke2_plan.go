package provisioning

import (
	"fmt"
	"sort"
	"strings"

	"github.com/kubepilot/kubepilot/internal/platform"
)

const RKE2PlaybookVersion = "rke2-bootstrap-v1"
const K3sPlaybookVersion = "k3s-bootstrap-v1"

type ClusterHost struct {
	Host platform.Host
	Role string
}

// BuildRKE2Plan produces a stable, secret-free command plan. Join tokens are
// intentionally resolved by the executor at runtime and never placed in Step.Environment.
func BuildRKE2Plan(cluster platform.Cluster, hosts []ClusterHost) ([]Step, error) {
	if cluster.Name == "" || cluster.KubernetesVersion == "" || cluster.Distribution == "" {
		return nil, fmt.Errorf("cluster plan requires name, distribution and version")
	}
	if cluster.Distribution != "rke2" && cluster.Distribution != "k3s" {
		return nil, fmt.Errorf("unsupported cluster distribution %q", cluster.Distribution)
	}
	if len(hosts) == 0 {
		return nil, fmt.Errorf("cluster plan requires at least one host")
	}
	planHosts := append([]ClusterHost(nil), hosts...)
	sort.Slice(planHosts, func(i, j int) bool {
		ri, rj := roleRank(planHosts[i].Role), roleRank(planHosts[j].Role)
		if ri != rj {
			return ri < rj
		}
		return planHosts[i].Host.ID < planHosts[j].Host.ID
	})
	server := planHosts[0]
	if roleRank(server.Role) != 0 {
		return nil, fmt.Errorf("cluster plan requires a server host")
	}
	steps := make([]Step, 0, len(planHosts)*2+2)
	order := 1
	commandPrefix := "rke2"
	playbookVersion := RKE2PlaybookVersion
	if cluster.Distribution == "k3s" {
		commandPrefix = "k3s"
		playbookVersion = K3sPlaybookVersion
	}
	for _, item := range planHosts {
		if item.Host.ID == "" || item.Host.Address == "" || strings.TrimSpace(item.Host.Username) == "" {
			return nil, fmt.Errorf("cluster plan contains incomplete host")
		}
		if roleRank(item.Role) > 1 {
			return nil, fmt.Errorf("cluster plan contains unsupported host role %q", item.Role)
		}
		steps = append(steps, Step{Order: order, Name: "preflight-" + item.Host.Name, HostID: &item.Host.ID, Command: HostPreflightCommand, MaxAttempts: 2})
		order++
		command := "install-" + commandPrefix + "-agent"
		environment := map[string]string{"KUPILOT_PLAYBOOK_VERSION": playbookVersion, "KUPILOT_CLUSTER_NAME": cluster.Name, "KUPILOT_KUBERNETES_VERSION": cluster.KubernetesVersion}
		if roleRank(item.Role) == 0 {
			command = "install-" + commandPrefix + "-server"
			environment["KUPILOT_CLUSTER_ENDPOINT"] = server.Host.Address
		} else {
			environment["KUPILOT_SERVER_ADDRESS"] = server.Host.Address
		}
		steps = append(steps, Step{Order: order, Name: command + "-" + item.Host.Name, HostID: &item.Host.ID, Command: command, Environment: environment, MaxAttempts: 2})
		order++
	}
	verifyCommand := "verify-" + commandPrefix + "-cluster"
	steps = append(steps, Step{Order: order, Name: verifyCommand, HostID: &server.Host.ID, Command: verifyCommand, Environment: map[string]string{"KUPILOT_PLAYBOOK_VERSION": playbookVersion, "KUPILOT_CLUSTER_NAME": cluster.Name}, MaxAttempts: 2})
	return steps, nil
}

func roleRank(role string) int {
	if strings.EqualFold(strings.TrimSpace(role), "server") {
		return 0
	}
	if strings.EqualFold(strings.TrimSpace(role), "worker") {
		return 1
	}
	return 2
}
