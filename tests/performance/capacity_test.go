//go:build performance

package performance

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	agentv1 "github.com/kubepilot/kubepilot/gen/go/kupilot/agent/v1"
	"github.com/kubepilot/kubepilot/internal/agenthub"
	"github.com/kubepilot/kubepilot/internal/identity"
	"github.com/kubepilot/kubepilot/internal/platform"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const agentCapacity = 100

func TestAgentProtocolSustainsOneHundredConcurrentStreams(t *testing.T) {
	listener := bufconn.Listen(4 << 20)
	server := grpc.NewServer()
	agentv1.RegisterAgentHubServiceServer(server, agenthub.New(slog.New(slog.NewTextHandler(io.Discard, nil))))
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	start := make(chan struct{})
	release := make(chan struct{})
	ready := make(chan error, agentCapacity)
	var workers sync.WaitGroup
	for index := 0; index < agentCapacity; index++ {
		workers.Add(1)
		go func(index int) {
			defer workers.Done()
			<-start
			conn, err := grpc.NewClient("passthrough:///bufnet",
				grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }),
				grpc.WithTransportCredentials(insecure.NewCredentials()))
			if err != nil {
				ready <- err
				return
			}
			defer conn.Close()
			stream, err := agentv1.NewAgentHubServiceClient(conn).Connect(ctx)
			if err == nil {
				clusterID := uuid.NewString()
				agentID := fmt.Sprintf("perf-agent-%03d", index)
				err = stream.Send(&agentv1.ConnectRequest{MessageId: uuid.NewString(), ClusterId: clusterID, AgentId: agentID, SentAt: timestamppb.Now(), Payload: &agentv1.ConnectRequest_Hello{Hello: &agentv1.Hello{ProtocolVersion: "v1", AgentVersion: "performance"}}})
				if err == nil {
					_, err = stream.Recv()
				}
				if err == nil {
					err = stream.Send(&agentv1.ConnectRequest{MessageId: uuid.NewString(), ClusterId: clusterID, AgentId: agentID, Sequence: 1, SentAt: timestamppb.Now(), Payload: &agentv1.ConnectRequest_Heartbeat{Heartbeat: &agentv1.Heartbeat{AgentVersion: "performance", KubernetesVersion: "v1.32.0"}}})
				}
				if err == nil {
					_, err = stream.Recv()
				}
			}
			ready <- err
			if err == nil {
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
		}(index)
	}
	close(start)
	for index := 0; index < agentCapacity; index++ {
		if err := <-ready; err != nil {
			close(release)
			workers.Wait()
			t.Fatalf("Agent stream %d did not become stable: %v", index, err)
		}
	}
	close(release)
	workers.Wait()
}

func TestAgentPersistenceHandlesOneHundredConcurrentHeartbeats(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool := openPool(t, ctx)
	t.Cleanup(pool.Close)
	store := &platform.Store{DB: pool}
	clusterIDs := make([]string, agentCapacity)
	for index := range clusterIDs {
		clusterIDs[index] = uuid.NewString()
		if _, err := pool.Exec(ctx, `INSERT INTO clusters(id,name,distribution,kubernetes_version,region,status) VALUES($1,$2,'external','v1.32.0','performance','awaiting_agent')`, clusterIDs[index], fmt.Sprintf("perf-agent-%03d-%s", index, clusterIDs[index][:8])); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { cleanupAgentCapacity(pool, clusterIDs) })

	latencies := make([]time.Duration, agentCapacity)
	errorsByAgent := make([]error, agentCapacity)
	var workers sync.WaitGroup
	started := time.Now()
	for index, clusterID := range clusterIDs {
		workers.Add(1)
		go func(index int, clusterID string) {
			defer workers.Done()
			begin := time.Now()
			agentID := fmt.Sprintf("perf-agent-%03d", index)
			connectionID := uuid.NewString()
			_, err := store.OpenAgentConnection(ctx, platform.AgentConnectionOpen{ClusterID: clusterID, AgentID: agentID, CertificateSerial: fmt.Sprintf("%04x", index+1), ConnectionID: connectionID, MessageID: uuid.NewString(), ProtocolVersion: "v1", AgentVersion: "performance"})
			if err == nil {
				_, err = store.RecordAgentMessage(ctx, platform.AgentInboundMessage{ClusterID: clusterID, AgentID: agentID, ConnectionID: connectionID, MessageID: uuid.NewString(), Sequence: 1, PayloadKind: "heartbeat", AgentVersion: "performance", KubernetesVersion: "v1.32.0"})
			}
			latencies[index] = time.Since(begin)
			errorsByAgent[index] = err
		}(index, clusterID)
	}
	workers.Wait()
	for index, err := range errorsByAgent {
		if err != nil {
			t.Fatalf("persist Agent %d: %v", index, err)
		}
	}
	if elapsed := time.Since(started); elapsed > 15*time.Second {
		t.Fatalf("100 Agent persistence paths exceeded 15s: %s", elapsed)
	}
	if p95 := percentile95(latencies); p95 > 2*time.Second {
		t.Fatalf("Agent open+heartbeat P95 exceeded 2s: %s", p95)
	}
	var connected int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM agent_registrations WHERE cluster_id=ANY($1) AND status='connected' AND last_sequence=1 AND last_heartbeat_at IS NOT NULL`, clusterIDs).Scan(&connected); err != nil || connected != agentCapacity {
		t.Fatalf("durable Agent count mismatch: connected=%d err=%v", connected, err)
	}
}

func TestResourceSnapshotAcceptsFiveThousandPods(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := openPool(t, ctx)
	t.Cleanup(pool.Close)
	store := &platform.Store{DB: pool}
	clusterID, connectionID, agentID := uuid.NewString(), uuid.NewString(), "perf-resource-agent"
	if _, err := pool.Exec(ctx, `INSERT INTO clusters(id,name,distribution,kubernetes_version,region,status) VALUES($1,$2,'external','v1.32.0','performance','awaiting_agent')`, clusterID, "perf-resource-"+clusterID[:8]); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupAgentCapacity(pool, []string{clusterID}) })
	if _, err := store.OpenAgentConnection(ctx, platform.AgentConnectionOpen{ClusterID: clusterID, AgentID: agentID, CertificateSerial: "5000", ConnectionID: connectionID, MessageID: uuid.NewString(), ProtocolVersion: "v1", AgentVersion: "performance"}); err != nil {
		t.Fatal(err)
	}
	resources := make([]platform.AgentResourceSummaryInput, 5000)
	for index := range resources {
		name := fmt.Sprintf("pod-%04d", index)
		resources[index] = platform.AgentResourceSummaryInput{APIVersion: "v1", Kind: "Pod", Namespace: "perf", Name: name, UID: "uid-" + name, ResourceVersion: "1", Summary: []byte(`{"phase":"Running","containers":[{"name":"application","ready":true,"restart_count":0}]}`)}
	}
	started := time.Now()
	disposition, err := store.RecordAgentResourceBatch(ctx, platform.AgentResourceBatchInput{Message: platform.AgentInboundMessage{ClusterID: clusterID, AgentID: agentID, ConnectionID: connectionID, MessageID: uuid.NewString(), Sequence: 1, PayloadKind: "resource_batch"}, FullSnapshot: true, SnapshotID: "sha256:performance-5000", Resources: resources, Capabilities: []byte(`[]`)})
	if err != nil || disposition.LastSequence != 1 {
		t.Fatalf("persist 5000-resource snapshot: disposition=%+v err=%v", disposition, err)
	}
	if elapsed := time.Since(started); elapsed > 30*time.Second {
		t.Fatalf("5000-resource snapshot exceeded 30s: %s", elapsed)
	}
	var count int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM cluster_resource_summaries WHERE cluster_id=$1 AND deleted=false`, clusterID).Scan(&count); err != nil || count != 5000 {
		t.Fatalf("resource snapshot count mismatch: count=%d err=%v", count, err)
	}
}

func TestAuditQueryP95BelowFiveHundredMilliseconds(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool := openPool(t, ctx)
	t.Cleanup(pool.Close)
	store := &platform.Store{DB: pool}
	principal := identity.Principal{UserID: identity.DevUserID, TenantID: identity.DevTenantID}
	const requests = 200
	latencies := make([]time.Duration, requests)
	errorsByRequest := make([]error, requests)
	semaphore := make(chan struct{}, 20)
	var workers sync.WaitGroup
	for index := 0; index < requests; index++ {
		workers.Add(1)
		go func(index int) {
			defer workers.Done()
			semaphore <- struct{}{}
			defer func() { <-semaphore }()
			started := time.Now()
			_, err := store.ListAuditEvents(ctx, principal, 100)
			latencies[index] = time.Since(started)
			errorsByRequest[index] = err
		}(index)
	}
	workers.Wait()
	for index, err := range errorsByRequest {
		if err != nil {
			t.Fatalf("audit query %d: %v", index, err)
		}
	}
	if p95 := percentile95(latencies); p95 > 500*time.Millisecond {
		t.Fatalf("audit query P95 exceeded 500ms: %s", p95)
	}
}

func TestTwentyCrossClusterReleasesReserveWithoutTaskLoss(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool := openPool(t, ctx)
	t.Cleanup(pool.Close)
	store := &platform.Store{DB: pool}
	principal := identity.Principal{UserID: identity.DevUserID, TenantID: identity.DevTenantID}
	suffix := uuid.NewString()[:8]
	projectID, environmentID, applicationID, artifactID := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO projects(id,tenant_id,name,slug) VALUES($1,$2,$3,$4)`, projectID, principal.TenantID, "Performance Release", "perf-release-"+suffix); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO environments(id,tenant_id,project_id,name,type) VALUES($1,$2,$3,$4,'test')`, environmentID, principal.TenantID, projectID, "Performance Test"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO applications(id,tenant_id,project_id,name,slug,workload_kind) VALUES($1,$2,$3,$4,$5,'Deployment')`, applicationID, principal.TenantID, projectID, "Performance App", "perf-app-"+suffix); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO artifacts(id,tenant_id,application_id,image_repository,image_digest) VALUES($1,$2,$3,'registry.test/performance',$4)`, artifactID, principal.TenantID, applicationID, "sha256:"+fmt.Sprintf("%064d", 1)); err != nil {
		t.Fatal(err)
	}
	quotaID := uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO quota_policies(id,tenant_id,environment_id,cpu_millis,memory_bytes,replicas) VALUES($1,$2,$3,20000,$4,20)`, quotaID, principal.TenantID, environmentID, int64(20<<30)); err != nil {
		t.Fatal(err)
	}
	clusterIDs, targetIDs, releaseIDs := make([]string, 20), make([]string, 20), make([]string, 20)
	for index := 0; index < 20; index++ {
		clusterIDs[index], targetIDs[index], releaseIDs[index] = uuid.NewString(), uuid.NewString(), uuid.NewString()
		if _, err := pool.Exec(ctx, `INSERT INTO clusters(id,name,distribution,kubernetes_version,region,status,agent_id) VALUES($1,$2,'external','v1.32.0',$3,'ready',$4)`, clusterIDs[index], fmt.Sprintf("perf-release-%02d-%s", index, suffix), fmt.Sprintf("region-%02d", index), fmt.Sprintf("perf-release-agent-%02d", index)); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO placement_targets(id,tenant_id,environment_id,cluster_id,region,capabilities,status,cpu_millis,memory_bytes,replicas) VALUES($1,$2,$3,$4,$5,'{"architecture":"amd64"}','available',1000,$6,1)`, targetIDs[index], principal.TenantID, environmentID, clusterIDs[index], fmt.Sprintf("region-%02d", index), int64(1<<30)); err != nil {
			t.Fatal(err)
		}
		desired, _ := json.Marshal(map[string]any{"placement_target_id": targetIDs[index], "required_capabilities": map[string]string{"architecture": "amd64"}, "cpu_millis": 1000, "memory_bytes": int64(1 << 30), "replicas": 1})
		if _, err := pool.Exec(ctx, `INSERT INTO releases(id,tenant_id,application_id,environment_id,artifact_id,revision,status,requested_by,desired_spec) VALUES($1,$2,$3,$4,$5,$6,'ready',$7,$8)`, releaseIDs[index], principal.TenantID, applicationID, environmentID, artifactID, index+1, principal.UserID, desired); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		cleanupReleaseCapacity(pool, projectID, environmentID, applicationID, artifactID, quotaID, clusterIDs, targetIDs, releaseIDs, suffix)
	})

	latencies := make([]time.Duration, len(releaseIDs))
	errorsByRelease := make([]error, len(releaseIDs))
	var workers sync.WaitGroup
	for index, releaseID := range releaseIDs {
		workers.Add(1)
		go func(index int, releaseID string) {
			defer workers.Done()
			started := time.Now()
			_, errorsByRelease[index] = store.TransitionRelease(ctx, principal, releaseID, "execute", platform.Command{IdempotencyKey: fmt.Sprintf("perf-release-%s-%02d", suffix, index), RequestID: fmt.Sprintf("perf-release-%s-%02d", suffix, index), RequestHash: fmt.Sprintf("perf-release-hash-%s-%02d", suffix, index)})
			latencies[index] = time.Since(started)
		}(index, releaseID)
	}
	workers.Wait()
	for index, err := range errorsByRelease {
		if err != nil {
			t.Fatalf("execute release %d: %v", index, err)
		}
	}
	if p95 := percentile95(latencies); p95 > 2*time.Second {
		t.Fatalf("20 concurrent release admission P95 exceeded 2s: %s", p95)
	}
	var deploying, reservations, audits, outbox int
	if err := pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE status='deploying' AND reservation_id IS NOT NULL),(SELECT count(*) FROM placement_reservations WHERE release_id=ANY($1)),(SELECT count(*) FROM audit_events WHERE resource_id=ANY($1) AND action='release.execute' AND result='success'),(SELECT count(*) FROM outbox_events WHERE aggregate_id=ANY($1) AND event_type='release.execute.v1') FROM releases WHERE id=ANY($1)`, releaseIDs).Scan(&deploying, &reservations, &audits, &outbox); err != nil {
		t.Fatal(err)
	}
	if deploying != 20 || reservations != 20 || audits != 20 || outbox != 20 {
		t.Fatalf("concurrent release task loss: deploying=%d reservations=%d audits=%d outbox=%d", deploying, reservations, audits, outbox)
	}
}

func openPool(t *testing.T, ctx context.Context) *pgxpool.Pool {
	t.Helper()
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		databaseURL = "postgres://kupilot_dev:kupilot_dev_only@127.0.0.1:15432/kupilot_dev?sslmode=disable"
	}
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	config.MaxConns = 32
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	if err = pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatal(err)
	}
	return pool
}

func cleanupAgentCapacity(pool *pgxpool.Pool, clusterIDs []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, _ = pool.Exec(ctx, `DELETE FROM cluster_resource_summaries WHERE cluster_id=ANY($1)`, clusterIDs)
	_, _ = pool.Exec(ctx, `DELETE FROM agent_resource_snapshots WHERE cluster_id=ANY($1)`, clusterIDs)
	_, _ = pool.Exec(ctx, `DELETE FROM agent_inbound_messages WHERE cluster_id=ANY($1)`, clusterIDs)
	_, _ = pool.Exec(ctx, `DELETE FROM agent_registrations WHERE cluster_id=ANY($1)`, clusterIDs)
	_, _ = pool.Exec(ctx, `DELETE FROM clusters WHERE id=ANY($1)`, clusterIDs)
}

func cleanupReleaseCapacity(pool *pgxpool.Pool, projectID, environmentID, applicationID, artifactID, quotaID string, clusterIDs, targetIDs, releaseIDs []string, suffix string) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, _ = pool.Exec(ctx, `DELETE FROM audit_events WHERE resource_id=ANY($1)`, releaseIDs)
	_, _ = pool.Exec(ctx, `DELETE FROM outbox_events WHERE aggregate_id=ANY($1)`, releaseIDs)
	_, _ = pool.Exec(ctx, `DELETE FROM idempotency_records WHERE idempotency_key LIKE $1`, "perf-release-"+suffix+"-%")
	_, _ = pool.Exec(ctx, `UPDATE releases SET reservation_id=NULL WHERE id=ANY($1)`, releaseIDs)
	_, _ = pool.Exec(ctx, `DELETE FROM placement_reservations WHERE release_id=ANY($1)`, releaseIDs)
	_, _ = pool.Exec(ctx, `DELETE FROM releases WHERE id=ANY($1)`, releaseIDs)
	_, _ = pool.Exec(ctx, `DELETE FROM placement_targets WHERE id=ANY($1)`, targetIDs)
	_, _ = pool.Exec(ctx, `DELETE FROM quota_policies WHERE id=$1`, quotaID)
	_, _ = pool.Exec(ctx, `DELETE FROM artifacts WHERE id=$1`, artifactID)
	_, _ = pool.Exec(ctx, `DELETE FROM applications WHERE id=$1`, applicationID)
	_, _ = pool.Exec(ctx, `DELETE FROM environments WHERE id=$1`, environmentID)
	_, _ = pool.Exec(ctx, `DELETE FROM projects WHERE id=$1`, projectID)
	_, _ = pool.Exec(ctx, `DELETE FROM clusters WHERE id=ANY($1)`, clusterIDs)
}

func percentile95(values []time.Duration) time.Duration {
	copyOfValues := append([]time.Duration(nil), values...)
	sort.Slice(copyOfValues, func(left, right int) bool { return copyOfValues[left] < copyOfValues[right] })
	return copyOfValues[(len(copyOfValues)*95+99)/100-1]
}
