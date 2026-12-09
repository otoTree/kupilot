package platform

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestResourceCapacityFit(t *testing.T) {
	limit := ResourceRequest{CPUMillis: 1000, MemoryBytes: 1024, Replicas: 3}
	used := ResourceRequest{CPUMillis: 400, MemoryBytes: 512, Replicas: 1}
	if !fits(limit, used, ResourceRequest{CPUMillis: 600, MemoryBytes: 512, Replicas: 2}) {
		t.Fatal("exact remaining capacity was rejected")
	}
	for _, request := range []ResourceRequest{
		{CPUMillis: 601, MemoryBytes: 1, Replicas: 1},
		{CPUMillis: 1, MemoryBytes: 513, Replicas: 1},
		{CPUMillis: 1, MemoryBytes: 1, Replicas: 3},
	} {
		if fits(limit, used, request) {
			t.Fatalf("capacity overflow was accepted: %+v", request)
		}
	}
}

func TestTenantPlacementProjectionOmitsClusterID(t *testing.T) {
	payload, err := json.Marshal(PlacementTarget{ID: "target-1"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(payload), "cluster_id") {
		t.Fatalf("tenant projection exposed physical cluster mapping: %s", payload)
	}
}

func TestPositiveResourceValidation(t *testing.T) {
	if !validResources(ResourceRequest{CPUMillis: 1, MemoryBytes: 1, Replicas: 1}) {
		t.Fatal("positive resource request was rejected")
	}
	if validResources(ResourceRequest{CPUMillis: 0, MemoryBytes: 1, Replicas: 1}) {
		t.Fatal("zero CPU request was accepted")
	}
}
