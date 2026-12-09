#!/usr/bin/env bash
set -euo pipefail

export NO_PROXY="127.0.0.1,localhost,::1,kupilot-agent-hub,kupilot-agent-hub.kupilot-system.svc"
export no_proxy="$NO_PROXY"
api="${KUPILOT_E2E_API:-http://127.0.0.1:18080/api/v1}"
context="kind-kupilot-dev"
namespace="kupilot-system"
postgres_container="$(docker ps --filter 'label=com.docker.compose.project=kupilot-dev' --filter 'label=com.docker.compose.service=postgres' --format '{{.Names}}')"
[[ -n "$postgres_container" && "$(printf '%s\n' "$postgres_container" | wc -l | tr -d ' ')" == "1" ]] || { echo "expected exactly one kupilot-dev PostgreSQL container" >&2; exit 1; }

suffix="$(openssl rand -hex 4)"
expandable_storage_class="kupilot-expand-$suffix"
cluster_id=""
agent_id="agent-mtls-$suffix"
pod_name="agent-mtls-$suffix"
secret_name="agent-mtls-identity-$suffix"
resource_deployment="agent-resource-$suffix"
resource_statefulset="agent-stateful-$suffix"
resource_pod="agent-pod-$suffix"
resource_service="agent-service-$suffix"
resource_pvc="agent-pvc-$suffix"
resource_event="agent-event-$suffix"
project_id=""
environment_id=""
application_id=""
artifact_id=""
placement_target_id=""
quota_id=""
release_id=""
storage_profile_id=""
volume_id=""
app_namespace=""
temp_dir="$(mktemp -d)"

restore_hub() {
  helm upgrade kupilot-dev deploy/helm/kubepilot --namespace "$namespace" \
    --set global.imagePullPolicy=Never \
    --set global.runtimeMode=development \
    --set api.authMode=dev \
    --set web.runtime.authMode=dev \
    --set scheduler.dnsMode=fake \
    --set scheduler.gatewayTarget=shared-gateway.apps.kupilot.test \
    --set agentHub.insecureDev=true >/dev/null || true
  kubectl --context "$context" -n "$namespace" rollout status deployment/kupilot-agent-hub --timeout=120s >/dev/null || true
}

cleanup() {
	if [[ -n "$app_namespace" ]]; then
		kubectl --context "$context" delete namespace "$app_namespace" --ignore-not-found --wait=false >/dev/null 2>&1 || true
	fi
  kubectl --context "$context" -n "$namespace" delete deployment,statefulset,pod,service,pvc,event -l "kupilot.dev/e2e=$suffix" --ignore-not-found --wait=false >/dev/null 2>&1 || true
  kubectl --context "$context" -n "$namespace" delete pod "$pod_name" --ignore-not-found --wait=false >/dev/null 2>&1 || true
  kubectl --context "$context" -n "$namespace" delete secret "$secret_name" --ignore-not-found >/dev/null 2>&1 || true
  kubectl --context "$context" delete storageclass "$expandable_storage_class" --ignore-not-found >/dev/null 2>&1 || true
  restore_hub
  if [[ -n "$release_id" ]]; then
    docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -v ON_ERROR_STOP=1 -c "BEGIN; DELETE FROM audit_events WHERE resource_id IN ('$release_id'::uuid,'$placement_target_id'::uuid,'$quota_id'::uuid,'$artifact_id'::uuid,'$application_id'::uuid,'$environment_id'::uuid,'$project_id'::uuid) OR resource_id IN (SELECT id FROM releases WHERE application_id='$application_id'::uuid) OR resource_id IN (SELECT id FROM exposures WHERE application_id='$application_id'::uuid) OR resource_id IN (SELECT id FROM application_volumes WHERE application_id='$application_id'::uuid) OR resource_id IN (SELECT id FROM storage_profiles WHERE cluster_id='$cluster_id'::uuid); DELETE FROM outbox_events WHERE aggregate_id IN ('$release_id'::uuid,'$placement_target_id'::uuid,'$quota_id'::uuid,'$artifact_id'::uuid,'$application_id'::uuid,'$environment_id'::uuid,'$project_id'::uuid) OR aggregate_id IN (SELECT id FROM releases WHERE application_id='$application_id'::uuid) OR aggregate_id IN (SELECT id FROM exposures WHERE application_id='$application_id'::uuid) OR aggregate_id IN (SELECT id FROM application_volumes WHERE application_id='$application_id'::uuid) OR aggregate_id IN (SELECT id FROM storage_profiles WHERE cluster_id='$cluster_id'::uuid); UPDATE application_volumes SET command_id=NULL,operation_id=NULL WHERE application_id='$application_id'::uuid; DELETE FROM volume_bindings WHERE volume_id IN (SELECT id FROM application_volumes WHERE application_id='$application_id'::uuid); DELETE FROM application_volumes WHERE application_id='$application_id'::uuid; DELETE FROM storage_profiles WHERE cluster_id='$cluster_id'::uuid; UPDATE exposures SET command_id=NULL,operation_id=NULL WHERE application_id='$application_id'::uuid; DELETE FROM certificates WHERE domain_binding_id IN (SELECT id FROM domain_bindings WHERE exposure_id IN (SELECT id FROM exposures WHERE application_id='$application_id'::uuid)); DELETE FROM domain_bindings WHERE exposure_id IN (SELECT id FROM exposures WHERE application_id='$application_id'::uuid); DELETE FROM exposures WHERE application_id='$application_id'::uuid; UPDATE releases SET reservation_id=NULL,command_id=NULL,rollback_replaced_reservation_id=NULL WHERE application_id='$application_id'::uuid; DELETE FROM placement_reservations WHERE release_id IN (SELECT id FROM releases WHERE application_id='$application_id'::uuid); DELETE FROM release_reports WHERE release_id IN (SELECT id FROM releases WHERE application_id='$application_id'::uuid); DELETE FROM release_snapshots WHERE release_id IN (SELECT id FROM releases WHERE application_id='$application_id'::uuid); DELETE FROM releases WHERE application_id='$application_id'::uuid; DELETE FROM quota_policies WHERE id='$quota_id'::uuid; DELETE FROM placement_targets WHERE id='$placement_target_id'::uuid; DELETE FROM artifacts WHERE id='$artifact_id'::uuid; DELETE FROM applications WHERE id='$application_id'::uuid; DELETE FROM environments WHERE id='$environment_id'::uuid; DELETE FROM projects WHERE id='$project_id'::uuid; DELETE FROM idempotency_records WHERE idempotency_key LIKE 'mtls-release-$suffix-%'; COMMIT;" >/dev/null || true
  fi
  if [[ -n "$cluster_id" ]]; then
    docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -v ON_ERROR_STOP=1 -c "BEGIN; CREATE TEMP TABLE cleanup_agent_command_ops(id uuid) ON COMMIT DROP; INSERT INTO cleanup_agent_command_ops SELECT operation_id FROM agent_commands WHERE cluster_id='$cluster_id'::uuid; DELETE FROM agent_command_receipts WHERE command_id IN (SELECT id FROM agent_commands WHERE cluster_id='$cluster_id'::uuid); DELETE FROM operation_events WHERE operation_id IN (SELECT id FROM cleanup_agent_command_ops); DELETE FROM audit_events WHERE resource_id IN (SELECT id FROM agent_commands WHERE cluster_id='$cluster_id'::uuid); DELETE FROM outbox_events WHERE aggregate_id IN (SELECT id FROM agent_commands WHERE cluster_id='$cluster_id'::uuid); DELETE FROM idempotency_records WHERE resource_id IN (SELECT id FROM agent_commands WHERE cluster_id='$cluster_id'::uuid); DELETE FROM agent_commands WHERE cluster_id='$cluster_id'::uuid; DELETE FROM operations WHERE id IN (SELECT id FROM cleanup_agent_command_ops); COMMIT;" >/dev/null || true
    docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -v ON_ERROR_STOP=1 -c "DELETE FROM cluster_resource_summaries WHERE cluster_id='$cluster_id'::uuid; DELETE FROM agent_resource_snapshots WHERE cluster_id='$cluster_id'::uuid; DELETE FROM agent_inbound_messages WHERE cluster_id='$cluster_id'::uuid; DELETE FROM agent_registrations WHERE cluster_id='$cluster_id'::uuid;" >/dev/null || true
    docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -v ON_ERROR_STOP=1 -c "BEGIN; DELETE FROM agent_registration_events WHERE cluster_id='$cluster_id'::uuid; DELETE FROM audit_events WHERE resource_id IN (SELECT id FROM agent_certificates WHERE cluster_id='$cluster_id'::uuid); DELETE FROM outbox_events WHERE aggregate_id IN (SELECT id FROM agent_certificates WHERE cluster_id='$cluster_id'::uuid); DELETE FROM idempotency_records WHERE resource_id IN (SELECT id FROM agent_certificates WHERE cluster_id='$cluster_id'::uuid); DELETE FROM agent_certificates WHERE cluster_id='$cluster_id'::uuid; DELETE FROM agent_bootstrap_sessions WHERE cluster_id='$cluster_id'::uuid; DELETE FROM audit_events WHERE resource_id IN (SELECT id FROM agent_registration_tokens WHERE cluster_id='$cluster_id'::uuid) OR resource_id='$cluster_id'::uuid; DELETE FROM outbox_events WHERE aggregate_id IN (SELECT id FROM agent_registration_tokens WHERE cluster_id='$cluster_id'::uuid) OR aggregate_id='$cluster_id'::uuid; DELETE FROM idempotency_records WHERE resource_id IN (SELECT id FROM agent_registration_tokens WHERE cluster_id='$cluster_id'::uuid) OR resource_id='$cluster_id'::uuid; DELETE FROM agent_registration_tokens WHERE cluster_id='$cluster_id'::uuid; DELETE FROM operation_events WHERE operation_id IN (SELECT operation_id FROM provisioning_tasks WHERE cluster_id='$cluster_id'::uuid); DELETE FROM provisioning_tasks WHERE cluster_id='$cluster_id'::uuid; DELETE FROM operations WHERE resource_id='$cluster_id'::uuid; DELETE FROM cluster_hosts WHERE cluster_id='$cluster_id'::uuid; DELETE FROM clusters WHERE id='$cluster_id'::uuid; COMMIT;" >/dev/null || true
  fi
  rm -rf "$temp_dir"
}
trap cleanup EXIT
curl --noproxy '*' --retry 10 --retry-delay 1 --retry-all-errors --fail --silent --show-error "$api/health" >/dev/null

helm upgrade kupilot-dev deploy/helm/kubepilot --namespace "$namespace" \
  --set global.imagePullPolicy=Never \
  --set global.runtimeMode=development \
  --set api.authMode=dev \
  --set web.runtime.authMode=dev \
  --set scheduler.dnsMode=fake \
  --set scheduler.gatewayTarget=shared-gateway.apps.kupilot.test \
  --set agentHub.insecureDev=false >/dev/null
kubectl --context "$context" -n "$namespace" rollout status deployment/kupilot-agent-hub --timeout=120s >/dev/null
kubectl --context "$context" apply -f deploy/kubernetes/cluster-agent-rbac.yaml >/dev/null
kubectl --context "$context" apply -f deploy/kubernetes/gateway-api-test-crd.yaml >/dev/null
kubectl --context "$context" wait --for=condition=Established crd/httproutes.gateway.networking.k8s.io --timeout=60s >/dev/null
kubectl --context "$context" wait --for=condition=Established crd/certificates.cert-manager.io --timeout=60s >/dev/null
if [[ "$(kubectl --context "$context" auth can-i --as=system:serviceaccount:kupilot-system:kupilot-cluster-agent list secrets --all-namespaces)" != "no" ]]; then
  echo "Cluster Agent ServiceAccount unexpectedly has Secret list permission" >&2
  exit 1
fi
hub_reachable=false
for _ in $(seq 1 30); do
  if kubectl --context "$context" -n "$namespace" exec deployment/kupilot-web -- sh -c 'nc -vz -w 2 kupilot-agent-hub 8443' >/dev/null 2>&1; then
    hub_reachable=true
    break
  fi
  sleep 1
done
[[ "$hub_reachable" == "true" ]] || { echo "Web could not reach Agent Hub after bounded retries" >&2; exit 1; }

cluster_response="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/ops/clusters" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-cluster-$suffix" --data "{\"name\":\"agent-mtls-$suffix\",\"distribution\":\"external\",\"kubernetes_version\":\"v1.32.0\",\"region\":\"kind\",\"host_ids\":[]}")"
cluster_id="$(jq -r '.data.cluster.id' <<<"$cluster_response")"
[[ "$cluster_id" =~ ^[0-9a-f-]{36}$ ]] || { echo "cluster creation did not return a UUID" >&2; exit 1; }

cat <<YAML | kubectl --context "$context" apply -f - >/dev/null
apiVersion: storage.k8s.io/v1
kind: StorageClass
metadata:
  name: $expandable_storage_class
  labels: {kupilot.dev/e2e: "$suffix"}
  annotations: {kupilot.io/access-modes: "RWO"}
provisioner: rancher.io/local-path
reclaimPolicy: Delete
allowVolumeExpansion: true
volumeBindingMode: WaitForFirstConsumer
YAML

token_response="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/ops/clusters/$cluster_id/registration-tokens" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-token-$suffix" --data '{"label":"kind-mtls-e2e","ttl_seconds":900}')"
token="$(jq -r '.data.token' <<<"$token_response")"
openssl ecparam -genkey -name prime256v1 -noout -out "$temp_dir/agent.key"
openssl req -new -key "$temp_dir/agent.key" -subj "/CN=$agent_id" -out "$temp_dir/agent.csr"
public_key_fingerprint="sha256:$(openssl pkey -in "$temp_dir/agent.key" -pubout -outform DER 2>/dev/null | openssl dgst -sha256 -hex | awk '{print $NF}')"
exchange_id="$(uuidgen | tr '[:upper:]' '[:lower:]')"
session_id="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/agent/registrations:exchange" -H 'Content-Type: application/json' --data "{\"token\":\"$token\",\"cluster_id\":\"$cluster_id\",\"exchange_id\":\"$exchange_id\",\"agent_id\":\"$agent_id\",\"protocol_version\":\"v1\",\"public_key_fingerprint\":\"$public_key_fingerprint\"}" | jq -r '.data.id')"
certificate_body="$(jq -Rs '{csr_pem:.}' <"$temp_dir/agent.csr")"
certificate_response="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/agent/bootstrap-sessions/$session_id/certificate" -H 'Content-Type: application/json' --data "$certificate_body")"
jq -r '.data.certificate_pem' <<<"$certificate_response" >"$temp_dir/agent.crt"
kubectl --context "$context" -n "$namespace" get secret kupilot-agent-hub-tls -o jsonpath='{.data.ca\.crt}' | base64 --decode >"$temp_dir/server-ca.crt"

kubectl --context "$context" -n "$namespace" create secret generic "$secret_name" \
  --from-file=agent.crt="$temp_dir/agent.crt" \
  --from-file=agent.key="$temp_dir/agent.key" \
  --from-file=server-ca.crt="$temp_dir/server-ca.crt" \
  --dry-run=client -o yaml | kubectl --context "$context" apply -f - >/dev/null

cat <<YAML | kubectl --context "$context" apply -f - >/dev/null
apiVersion: v1
kind: Pod
metadata:
  name: $pod_name
  namespace: $namespace
  labels:
    app.kubernetes.io/name: kupilot-cluster-agent
    kupilot.dev/test: agent-mtls
spec:
  serviceAccountName: kupilot-cluster-agent
  automountServiceAccountToken: true
  restartPolicy: Never
  initContainers:
    - name: prepare-identity
      image: kupilot/web:dev
      imagePullPolicy: Never
      command: ["/bin/sh", "-c", "cp /source/* /identity/ && chown -R 65532:65532 /identity && chmod 600 /identity/agent.key"]
      securityContext: {runAsUser: 0}
      volumeMounts:
        - {name: source, mountPath: /source, readOnly: true}
        - {name: identity, mountPath: /identity}
  containers:
    - name: agent
      image: kupilot/cluster-agent:dev
      imagePullPolicy: Never
      args:
        - -hub
        - kupilot-agent-hub:8443
        - -cluster-id
        - $cluster_id
        - -agent-id
        - $agent_id
        - -ca
        - /identity/server-ca.crt
        - -cert
        - /identity/agent.crt
        - -key
        - /identity/agent.key
        - -rotate-before
        - 25h
        - -receipt-delay
        - 15s
        - -resource-sync
        - -resource-sync-timeout
        - 45s
      volumeMounts:
        - {name: identity, mountPath: /identity}
  volumes:
    - {name: source, secret: {secretName: $secret_name}}
    - {name: identity, emptyDir: {}}
YAML

for _ in $(seq 1 60); do
  logs="$(kubectl --context "$context" -n "$namespace" logs "$pod_name" -c agent 2>/dev/null || true)"
  if [[ "$logs" == *"Agent certificate rotated"* && "$logs" == *"Kubernetes resource snapshot acknowledged"* && "$logs" == *"heartbeat acknowledged"* ]]; then break; fi
  sleep 1
done
logs="$(kubectl --context "$context" -n "$namespace" logs "$pod_name" -c agent 2>/dev/null || true)"
[[ "$logs" == *"Agent certificate rotated"* && "$logs" == *"Kubernetes resource snapshot acknowledged"* && "$logs" == *"heartbeat acknowledged"* ]] || { kubectl --context "$context" -n "$namespace" describe pod "$pod_name" >&2; echo "$logs" >&2; exit 1; }

read -r snapshot_count resource_count secret_kind_count sensitive_field_count <<<"$(docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -At -F ' ' -c "SELECT (SELECT count(*) FROM agent_resource_snapshots WHERE cluster_id='$cluster_id'::uuid),(SELECT count(*) FROM cluster_resource_summaries WHERE cluster_id='$cluster_id'::uuid),(SELECT count(*) FROM cluster_resource_summaries WHERE cluster_id='$cluster_id'::uuid AND kind='Secret'),(SELECT count(*) FROM cluster_resource_summaries WHERE cluster_id='$cluster_id'::uuid AND (summary::text ILIKE '%PRIVATE KEY%' OR summary::text ~* '\"(data|stringData|token|kubeconfig|privateKey)\"[[:space:]]*:'));" )"
[[ "$snapshot_count" -ge 1 && "$resource_count" -ge 6 && "$secret_kind_count" == "0" && "$sensitive_field_count" == "0" ]] || { echo "resource synchronization safety mismatch: snapshots=$snapshot_count resources=$resource_count secrets=$secret_kind_count sensitive=$sensitive_field_count" >&2; exit 1; }

cat <<YAML | kubectl --context "$context" apply -f - >/dev/null
apiVersion: apps/v1
kind: Deployment
metadata: {name: $resource_deployment, namespace: $namespace, labels: {kupilot.dev/e2e: "$suffix"}}
spec:
  replicas: 1
  selector: {matchLabels: {app: $resource_deployment}}
  template:
    metadata: {labels: {app: $resource_deployment}}
    spec: {containers: [{name: web, image: kupilot/web:dev, imagePullPolicy: Never}]}
---
apiVersion: apps/v1
kind: StatefulSet
metadata: {name: $resource_statefulset, namespace: $namespace, labels: {kupilot.dev/e2e: "$suffix"}}
spec:
  serviceName: $resource_service
  replicas: 1
  selector: {matchLabels: {app: $resource_statefulset}}
  template:
    metadata: {labels: {app: $resource_statefulset}}
    spec: {containers: [{name: web, image: kupilot/web:dev, imagePullPolicy: Never}]}
---
apiVersion: v1
kind: Pod
metadata: {name: $resource_pod, namespace: $namespace, labels: {kupilot.dev/e2e: "$suffix"}}
spec: {containers: [{name: web, image: kupilot/web:dev, imagePullPolicy: Never}]}
---
apiVersion: v1
kind: Service
metadata: {name: $resource_service, namespace: $namespace, labels: {kupilot.dev/e2e: "$suffix"}}
spec: {selector: {app: $resource_statefulset}, ports: [{name: http, port: 80, targetPort: 80}]}
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: $resource_pvc, namespace: $namespace, labels: {kupilot.dev/e2e: "$suffix"}}
spec: {accessModes: [ReadWriteOnce], resources: {requests: {storage: 1Mi}}}
---
apiVersion: v1
kind: Event
metadata: {name: $resource_event, namespace: $namespace, labels: {kupilot.dev/e2e: "$suffix"}}
involvedObject: {apiVersion: v1, kind: Pod, namespace: $namespace, name: $resource_pod}
reason: KubePilotResourceSync
type: Normal
message: this free-form Event message must not be uploaded
source: {component: kupilot-e2e}
YAML
resource_names_sql="'$resource_deployment','$resource_statefulset','$resource_pod','$resource_service','$resource_pvc','$resource_event'"
for _ in $(seq 1 30); do
  present="$(docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -At -c "SELECT count(*) FROM cluster_resource_summaries WHERE cluster_id='$cluster_id'::uuid AND name IN ($resource_names_sql) AND deleted=false;" 2>/dev/null || true)"
  [[ "$present" == "6" ]] && break
  sleep 1
done
[[ "$present" == "6" ]] || { echo "Agent did not deliver all six informer resource additions: $present" >&2; exit 1; }
update_cutoff="$(docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -At -c 'SELECT clock_timestamp();')"
kubectl --context "$context" -n "$namespace" annotate \
  deployment/$resource_deployment statefulset/$resource_statefulset pod/$resource_pod service/$resource_service persistentvolumeclaim/$resource_pvc event/$resource_event \
  kupilot.dev/revision=2 --overwrite >/dev/null
for _ in $(seq 1 30); do
  updated="$(docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -At -c "SELECT count(*) FROM cluster_resource_summaries WHERE cluster_id='$cluster_id'::uuid AND name IN ($resource_names_sql) AND deleted=false AND last_seen_at>'$update_cutoff'::timestamptz;" 2>/dev/null || true)"
  [[ "$updated" == "6" ]] && break
  sleep 1
done
[[ "$updated" == "6" ]] || { echo "Agent did not deliver all six informer resource updates: $updated" >&2; exit 1; }
kubectl --context "$context" -n "$namespace" delete deployment/$resource_deployment statefulset/$resource_statefulset pod/$resource_pod service/$resource_service persistentvolumeclaim/$resource_pvc event/$resource_event --wait=false >/dev/null
for _ in $(seq 1 30); do
  deleted="$(docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -At -c "SELECT count(*) FROM cluster_resource_summaries WHERE cluster_id='$cluster_id'::uuid AND name IN ($resource_names_sql) AND deleted=true;" 2>/dev/null || true)"
  [[ "$deleted" == "6" ]] && break
  sleep 1
done
[[ "$deleted" == "6" ]] || { echo "Agent did not deliver all six informer resource deletion tombstones: $deleted" >&2; exit 1; }
resource_api="$(curl --noproxy '*' --fail --silent --show-error "$api/ops/clusters/$cluster_id/resources?kind=Deployment&namespace=$namespace&include_deleted=true")"
api_deleted="$(jq -r --arg name "$resource_deployment" '.data.items[] | select(.name==$name) | .deleted' <<<"$resource_api")"
[[ "$api_deleted" == "true" ]] || { echo "operator resource API did not expose the deletion tombstone" >&2; exit 1; }
if [[ "$resource_api" == *"PRIVATE KEY"* || "$resource_api" == *"stringData"* || "$resource_api" == *"kubeconfig"* ]]; then
  echo "operator resource API leaked forbidden Secret material" >&2
  exit 1
fi
default_visible="$(curl --noproxy '*' --fail --silent --show-error "$api/ops/clusters/$cluster_id/resources?kind=Deployment&namespace=$namespace" | jq -r --arg name "$resource_deployment" '[.data.items[] | select(.name==$name)] | length')"
[[ "$default_visible" == "0" ]] || { echo "operator resource API returned tombstones without include_deleted=true" >&2; exit 1; }

sequence_before_gap="$(docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -At -c "SELECT last_sequence FROM agent_registrations WHERE cluster_id='$cluster_id'::uuid;")"
[[ "$sequence_before_gap" =~ ^[2-9][0-9]*$ ]] || { echo "Agent sequence was too small for gap injection: $sequence_before_gap" >&2; exit 1; }
docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -v ON_ERROR_STOP=1 -c "BEGIN; UPDATE agent_registrations SET last_sequence=GREATEST(last_sequence-2,0) WHERE cluster_id='$cluster_id'::uuid; DELETE FROM agent_inbound_messages WHERE cluster_id='$cluster_id'::uuid AND sequence>(SELECT last_sequence FROM agent_registrations WHERE cluster_id='$cluster_id'::uuid); COMMIT;" >/dev/null
for _ in $(seq 1 30); do
  logs="$(kubectl --context "$context" -n "$namespace" logs "$pod_name" -c agent 2>/dev/null || true)"
  if [[ "$logs" == *"Hub requested Agent resync"* && "$logs" == *"Kubernetes resource resync snapshot acknowledged"* ]]; then break; fi
  sleep 1
done
logs="$(kubectl --context "$context" -n "$namespace" logs "$pod_name" -c agent 2>/dev/null || true)"
[[ "$logs" == *"Hub requested Agent resync"* && "$logs" == *"Kubernetes resource resync snapshot acknowledged"* ]] || { echo "Agent did not complete a full snapshot after sequence gap" >&2; echo "$logs" >&2; exit 1; }

before_restart_sequence="$(docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -At -c "SELECT last_sequence FROM agent_registrations WHERE cluster_id='$cluster_id'::uuid;")"
[[ "$before_restart_sequence" =~ ^[1-9][0-9]*$ ]] || { echo "Agent sequence was not persisted before Hub restart" >&2; exit 1; }
kubectl --context "$context" -n "$namespace" rollout restart deployment/kupilot-agent-hub >/dev/null
kubectl --context "$context" -n "$namespace" rollout status deployment/kupilot-agent-hub --timeout=120s >/dev/null
for _ in $(seq 1 60); do
  logs="$(kubectl --context "$context" -n "$namespace" logs "$pod_name" -c agent 2>/dev/null || true)"
  connection_count="$(grep -c 'Agent connection established' <<<"$logs" || true)"
  after_restart_sequence="$(docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -At -c "SELECT last_sequence FROM agent_registrations WHERE cluster_id='$cluster_id'::uuid;" 2>/dev/null || true)"
  if [[ "$connection_count" -ge 2 && "$after_restart_sequence" =~ ^[0-9]+$ && "$after_restart_sequence" -gt "$before_restart_sequence" ]]; then break; fi
  sleep 1
done
logs="$(kubectl --context "$context" -n "$namespace" logs "$pod_name" -c agent 2>/dev/null || true)"
connection_count="$(grep -c 'Agent connection established' <<<"$logs" || true)"
after_restart_sequence="$(docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -At -c "SELECT last_sequence FROM agent_registrations WHERE cluster_id='$cluster_id'::uuid;" 2>/dev/null || true)"
[[ "$connection_count" -ge 2 && "$after_restart_sequence" =~ ^[0-9]+$ && "$after_restart_sequence" -gt "$before_restart_sequence" ]] || { echo "Agent did not resume its durable sequence after Hub restart: before=$before_restart_sequence after=$after_restart_sequence connections=$connection_count" >&2; echo "$logs" >&2; exit 1; }
connection_response="$(curl --noproxy '*' --fail --silent --show-error "$api/ops/clusters/$cluster_id/agents")"
api_sequence="$(jq -r '.data.items[0].last_sequence' <<<"$connection_response")"
api_status="$(jq -r '.data.items[0].status' <<<"$connection_response")"
[[ "$api_status" == "connected" && "$api_sequence" == "$after_restart_sequence" ]] || { echo "Agent connection API disagrees with durable state: status=$api_status api_sequence=$api_sequence db_sequence=$after_restart_sequence" >&2; exit 1; }

command_response="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/ops/clusters/$cluster_id/agent-commands" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-command-$suffix" --data "{\"agent_id\":\"$agent_id\",\"type\":\"ping.v1\",\"payload\":{},\"ttl_seconds\":120}")"
command_id="$(jq -r '.data.command.id' <<<"$command_response")"
operation_id="$(jq -r '.data.operation.id' <<<"$command_response")"
[[ "$command_id" =~ ^[0-9a-f-]{36}$ && "$operation_id" =~ ^[0-9a-f-]{36}$ ]] || { echo "command queue did not return command and Operation IDs" >&2; exit 1; }
for _ in $(seq 1 30); do
  logs="$(kubectl --context "$context" -n "$namespace" logs "$pod_name" -c agent 2>/dev/null || true)"
  [[ "$logs" == *"Agent command prepared"* && "$logs" == *"\"replayed\":false"* ]] && break
  sleep 1
done
logs="$(kubectl --context "$context" -n "$namespace" logs "$pod_name" -c agent 2>/dev/null || true)"
[[ "$logs" == *"Agent command prepared"* && "$logs" == *"\"replayed\":false"* ]] || { echo "Agent did not durably execute the queued command" >&2; echo "$logs" >&2; exit 1; }
kubectl --context "$context" -n "$namespace" rollout restart deployment/kupilot-agent-hub >/dev/null
kubectl --context "$context" -n "$namespace" rollout status deployment/kupilot-agent-hub --timeout=120s >/dev/null
for _ in $(seq 1 60); do
  command_list="$(curl --noproxy '*' --fail --silent --show-error "$api/ops/clusters/$cluster_id/agent-commands")"
  command_status="$(jq -r --arg id "$command_id" '.data.items[] | select(.id==$id) | .status' <<<"$command_list")"
  [[ "$command_status" == "succeeded" ]] && break
  sleep 1
done
command_list="$(curl --noproxy '*' --fail --silent --show-error "$api/ops/clusters/$cluster_id/agent-commands")"
command_status="$(jq -r --arg id "$command_id" '.data.items[] | select(.id==$id) | .status' <<<"$command_list")"
delivery_attempts="$(jq -r --arg id "$command_id" '.data.items[] | select(.id==$id) | .delivery_attempts' <<<"$command_list")"
execution_count="$(jq -r --arg id "$command_id" '.data.items[] | select(.id==$id) | .result.execution_count' <<<"$command_list")"
operation_status="$(curl --noproxy '*' --fail --silent --show-error "$api/operations/$operation_id" | jq -r '.data.status')"
logs="$(kubectl --context "$context" -n "$namespace" logs "$pod_name" -c agent 2>/dev/null || true)"
[[ "$command_status" == "succeeded" && "$delivery_attempts" -ge 2 && "$execution_count" == "1" && "$operation_status" == "succeeded" && "$logs" == *"\"replayed\":true"* ]] || { echo "command recovery mismatch: status=$command_status attempts=$delivery_attempts executions=$execution_count operation=$operation_status" >&2; echo "$logs" >&2; exit 1; }

pause_ref="$(docker exec kupilot-dev-control-plane crictl images -o json | jq -r '[.images[] | select(any(.repoTags[]?; contains("pause"))) | .repoTags[]?][0] // empty')"
pause_digest="$(docker exec kupilot-dev-control-plane ctr -n k8s.io images list | awk -v ref="$pause_ref" '$1 == ref && !found { print $3; found=1 }')"
[[ "$pause_ref" == *:* && "$pause_digest" =~ ^sha256:[a-f0-9]{64}$ ]] || { echo "kind pause image does not expose an immutable manifest digest: ref=$pause_ref digest=$pause_digest" >&2; exit 1; }
release_image="${pause_ref%:*}@$pause_digest"
# kind preloads the pause image by tag but CRI does not always publish a repoDigest.
# Add the exact manifest reference locally so imagePullPolicy=Never still proves
# that the release path consumes an immutable image without a registry pull.
docker exec kupilot-dev-control-plane ctr -n k8s.io images tag --force "$pause_ref" "$release_image" >/dev/null
docker exec kupilot-dev-control-plane crictl inspecti "$release_image" >/dev/null
image_repository="${release_image%@sha256:*}"
image_digest="sha256:${release_image##*@sha256:}"
project_id="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/projects" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-project" --data "{\"name\":\"Release E2E $suffix\",\"slug\":\"release-$suffix\"}" | jq -r '.data.id')"
environment_id="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/projects/$project_id/environments" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-environment" --data '{"name":"Release Test","type":"test"}' | jq -r '.data.id')"
application_id="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/applications" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-application" --data "{\"project_id\":\"$project_id\",\"name\":\"Release App $suffix\",\"slug\":\"release-app-$suffix\",\"workload_kind\":\"Deployment\"}" | jq -r '.data.id')"
artifact_id="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/artifacts" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-artifact" --data "{\"application_id\":\"$application_id\",\"image_repository\":\"$image_repository\",\"image_digest\":\"$image_digest\"}" | jq -r '.data.id')"
app_namespace="kupilot-${environment_id:0:8}"
kubectl --context "$context" create namespace "$app_namespace" >/dev/null
kubectl --context "$context" label namespace "$app_namespace" kupilot.io/managed=true >/dev/null
sed "s/KUPILOT_MANAGED_NAMESPACE/$app_namespace/g" deploy/kubernetes/cluster-agent-release-role.yaml | kubectl --context "$context" apply -f - >/dev/null
[[ "$(kubectl --context "$context" auth can-i --as=system:serviceaccount:kupilot-system:kupilot-cluster-agent patch deployments -n "$app_namespace")" == "yes" ]] || { echo "Cluster Agent lacks managed namespace apply permission" >&2; exit 1; }
[[ "$(kubectl --context "$context" auth can-i --as=system:serviceaccount:kupilot-system:kupilot-cluster-agent delete deployments -n "$app_namespace")" == "yes" ]] || { echo "Cluster Agent lacks managed namespace compensation permission" >&2; exit 1; }
[[ "$(kubectl --context "$context" auth can-i --as=system:serviceaccount:kupilot-system:kupilot-cluster-agent patch deployments -n "$namespace")" == "no" ]] || { echo "Cluster Agent escaped managed namespace write boundary" >&2; exit 1; }
placement_target_id="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/ops/placement-targets" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-target" --data "{\"environment_id\":\"$environment_id\",\"cluster_id\":\"$cluster_id\",\"region\":\"kind\",\"capabilities\":{\"architecture\":\"amd64\"},\"capacity\":{\"cpu_millis\":2000,\"memory_bytes\":2147483648,\"replicas\":4}}" | jq -r '.data.id')"
quota_id="$(curl --noproxy '*' --fail --silent --show-error -X PUT "$api/ops/quotas/$environment_id" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-quota" --data '{"limit":{"cpu_millis":2000,"memory_bytes":2147483648,"replicas":4}}' | jq -r '.data.id')"
release_id="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/releases" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-create" --data "{\"application_id\":\"$application_id\",\"environment_id\":\"$environment_id\",\"artifact_id\":\"$artifact_id\",\"desired_spec\":{\"placement_target_id\":\"$placement_target_id\",\"required_capabilities\":{\"architecture\":\"amd64\"},\"replicas\":1,\"cpu_millis\":100,\"memory_bytes\":67108864}}" | jq -r '.data.id')"
curl --noproxy '*' --fail --silent --show-error -X POST "$api/releases/$release_id/submit" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-submit" --data '{}' >/dev/null
curl --noproxy '*' --fail --silent --show-error -X POST "$api/releases/$release_id/execute" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-execute" --data '{}' >/dev/null
for _ in $(seq 1 120); do
  release_status="$(curl --noproxy '*' --fail --silent --show-error "$api/releases?application_id=$application_id" | jq -r --arg id "$release_id" '.data.items[] | select(.id==$id) | .status')"
  ready="$(kubectl --context "$context" -n "$app_namespace" get deployment "release-app-$suffix" -o jsonpath='{.status.availableReplicas}' 2>/dev/null || true)"
  [[ "$release_status" == "observing" && "$ready" == "1" ]] && break
  sleep 1
done
release_status="$(curl --noproxy '*' --fail --silent --show-error "$api/releases?application_id=$application_id" | jq -r --arg id "$release_id" '.data.items[] | select(.id==$id) | .status')"
read -r reservation_status apply_commands apply_executions <<<"$(docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -At -F ' ' -c "SELECT pr.status,(SELECT count(*) FROM agent_commands WHERE type='apply_release.v1' AND payload->>'release_id'='$release_id'),COALESCE((SELECT (result->>'execution_count')::int FROM agent_commands WHERE type='apply_release.v1' AND payload->>'release_id'='$release_id'),0) FROM releases r JOIN placement_reservations pr ON pr.id=r.reservation_id WHERE r.id='$release_id'::uuid;")"
applied_image="$(kubectl --context "$context" -n "$app_namespace" get deployment "release-app-$suffix" -o jsonpath='{.spec.template.spec.containers[0].image}' 2>/dev/null || true)"
[[ "$release_status" == "observing" && "$reservation_status" == "committed" && "$apply_commands" == "1" && "$apply_executions" == "1" && "$applied_image" == "$release_image" ]] || { echo "release apply E2E mismatch: release=$release_status reservation=$reservation_status commands=$apply_commands executions=$apply_executions image=$applied_image expected=$release_image" >&2; kubectl --context "$context" -n "$app_namespace" describe deployment,pod >&2 || true; exit 1; }
for _ in $(seq 1 30); do
  release_observation="$(curl --noproxy '*' --fail --silent --show-error "$api/releases/$release_id/observations")"
  observed_kind="$(jq -r '.data.workload.kind // empty' <<<"$release_observation")"
  observed_ready="$(jq -r '.data.metrics.ready_replicas // 0' <<<"$release_observation")"
  observed_pods="$(jq -r '.data.metrics.ready_pods // 0' <<<"$release_observation")"
  [[ "$observed_kind" == "Deployment" && "$observed_ready" == "1" && "$observed_pods" == "1" ]] && break
  sleep 1
done
[[ "$observed_kind" == "Deployment" && "$observed_ready" == "1" && "$observed_pods" == "1" ]] || { echo "release observation did not converge: $release_observation" >&2; exit 1; }
for forbidden in "$cluster_id" "$app_namespace" 'pod_ip' 'node_name' 'message'; do
  [[ "$release_observation" != *"$forbidden"* ]] || { echo "tenant release observation leaked forbidden value $forbidden: $release_observation" >&2; exit 1; }
done
paused_release="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/releases/$release_id/pause" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-pause" --data '{"reason":"kind observation gate"}')"
[[ "$(jq -r '.data.status' <<<"$paused_release")" == "paused" ]] || { echo "release did not pause from observation: $paused_release" >&2; exit 1; }
resumed_release="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/releases/$release_id/resume" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-resume" --data '{}')"
[[ "$(jq -r '.data.status' <<<"$resumed_release")" == "observing" ]] || { echo "release did not resume into observation: $resumed_release" >&2; exit 1; }
release_report="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/releases/$release_id/complete" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-complete" --data '{}')"
report_id="$(jq -r '.data.id' <<<"$release_report")"
report_checksum="$(jq -r '.data.checksum' <<<"$release_report")"
[[ "$(jq -r '.data.result' <<<"$release_report")" == "succeeded" && "$(jq -r '.data.checksum_valid' <<<"$release_report")" == "true" && "$report_checksum" =~ ^[0-9a-f]{64}$ ]] || { echo "immutable release report was not generated: $release_report" >&2; exit 1; }
stored_report="$(curl --noproxy '*' --fail --silent --show-error "$api/releases/$release_id/report")"
[[ "$(jq -r '.data.id' <<<"$stored_report")" == "$report_id" && "$(jq -r '.data.checksum_valid' <<<"$stored_report")" == "true" ]] || { echo "stored release report checksum did not verify: $stored_report" >&2; exit 1; }
for forbidden in "$cluster_id" "$app_namespace" 'pod_ip' 'node_name'; do
  [[ "$stored_report" != *"$forbidden"* ]] || { echo "release report leaked forbidden value $forbidden: $stored_report" >&2; exit 1; }
done
if docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -v ON_ERROR_STOP=1 -c "UPDATE release_reports SET result='failed' WHERE id='$report_id'::uuid;" >/dev/null 2>&1; then
  echo "database allowed immutable ReleaseReport update" >&2
  exit 1
fi
release_pod_name="$(jq -r '.data.pods[0].name // empty' <<<"$release_observation")"
[[ -n "$release_pod_name" ]] || { echo "release observation did not expose a correlated Pod for logs" >&2; exit 1; }
[[ "$(kubectl --context "$context" auth can-i --as=system:serviceaccount:kupilot-system:kupilot-cluster-agent get pods --subresource=log -n "$app_namespace")" == "yes" ]] || { echo "Cluster Agent lacks managed namespace Pod log permission" >&2; exit 1; }
[[ "$(kubectl --context "$context" auth can-i --as=system:serviceaccount:kupilot-system:kupilot-cluster-agent get pods --subresource=log -n "$namespace")" == "no" ]] || { echo "Cluster Agent escaped Pod log namespace boundary" >&2; exit 1; }
log_submission="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/releases/$release_id/logs" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-logs" --data "{\"pod_name\":\"$release_pod_name\",\"tail_lines\":50,\"since_seconds\":600}")"
log_request_id="$(jq -r '.data.id' <<<"$log_submission")"
[[ "$log_request_id" =~ ^[0-9a-f-]{36}$ ]] || { echo "release log request did not return an ID: $log_submission" >&2; exit 1; }
for _ in $(seq 1 60); do
  release_log="$(curl --noproxy '*' --fail --silent --show-error "$api/releases/$release_id/logs/$log_request_id")"
  log_status="$(jq -r '.data.status' <<<"$release_log")"
  [[ "$log_status" == "succeeded" ]] && break
  sleep 1
done
log_container="$(jq -r '.data.container // empty' <<<"$release_log")"
read -r log_commands log_executions <<<"$(docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -At -F ' ' -c "SELECT count(*),COALESCE(max((result->>'execution_count')::int),0) FROM agent_commands WHERE type='get_release_logs.v1' AND payload->>'release_id'='$release_id';")"
[[ "$log_status" == "succeeded" && "$log_container" == "application" && "$log_commands" == "1" && "$log_executions" == "1" ]] || { echo "release log E2E mismatch: status=$log_status container=$log_container commands=$log_commands executions=$log_executions response=$release_log" >&2; exit 1; }
for forbidden in "$cluster_id" "$app_namespace" 'namespace' 'cluster_id'; do
  [[ "$release_log" != *"$forbidden"* ]] || { echo "tenant release log response leaked forbidden value $forbidden: $release_log" >&2; exit 1; }
done

exposure_response="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/exposures" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-exposure" --data "{\"application_id\":\"$application_id\",\"environment_id\":\"$environment_id\",\"type\":\"public\",\"protocol\":\"https\",\"service_port\":8080}")"
exposure_id="$(jq -r '.data.exposure.id' <<<"$exposure_response")"
exposure_fqdn="$(jq -r '.data.domain.fqdn' <<<"$exposure_response")"
[[ "$exposure_id" =~ ^[0-9a-f-]{36}$ ]] || { echo "exposure creation failed: $exposure_response" >&2; exit 1; }
[[ "$exposure_fqdn" == *.apps.kupilot.test && "$(jq -r '.data.domain.domain_type' <<<"$exposure_response")" == "managed" && "$(jq -r '.data.domain.ownership_status' <<<"$exposure_response")" == "verified" ]] || { echo "managed domain allocation failed: $exposure_response" >&2; exit 1; }
publish_response="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/exposures/$exposure_id/publish" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-exposure-publish" --data '{}')"
[[ "$(jq -r '.data.operation.status' <<<"$publish_response")" == "pending" ]] || { echo "exposure publish did not queue an Operation: $publish_response" >&2; exit 1; }
service_name="$(jq -r '.data.domain.service_name' <<<"$publish_response")"
route_name="$(jq -r '.data.domain.route_name' <<<"$publish_response")"
certificate_name="$(jq -r '.data.domain.certificate_name' <<<"$publish_response")"
for _ in $(seq 1 30); do
  if kubectl --context "$context" -n "$app_namespace" get httproute "$route_name" >/dev/null 2>&1 && kubectl --context "$context" -n "$app_namespace" get certificate "$certificate_name" >/dev/null 2>&1; then break; fi
  sleep 1
done
kubectl --context "$context" -n "$app_namespace" patch httproute "$route_name" --subresource=status --type=merge -p '{"status":{"parents":[{"conditions":[{"type":"Accepted","status":"True","reason":"Accepted"},{"type":"ResolvedRefs","status":"True","reason":"ResolvedRefs"},{"type":"Programmed","status":"True","reason":"Programmed"}]}]}}' >/dev/null
kubectl --context "$context" -n "$app_namespace" patch certificate "$certificate_name" --subresource=status --type=merge -p '{"status":{"conditions":[{"type":"Ready","status":"True","reason":"Ready"}]}}' >/dev/null
for _ in $(seq 1 60); do
  exposure_status="$(curl --noproxy '*' --fail --silent --show-error "$api/exposures/$exposure_id")"
  [[ "$(jq -r '.data.exposure.status' <<<"$exposure_status")" =~ ^(gateway_ready|active)$ ]] && break
  sleep 1
done
for _ in $(seq 1 30); do
  exposure_status="$(curl --noproxy '*' --fail --silent --show-error "$api/exposures/$exposure_id")"
  [[ "$(jq -r '.data.exposure.status' <<<"$exposure_status")" == "active" ]] && break
  sleep 1
done
if [[ "$(jq -r '.data.exposure.status' <<<"$exposure_status")" != "active" || "$(jq -r '.data.domain.gateway_status' <<<"$exposure_status")" != "ready" || "$(jq -r '.data.domain.backend_status' <<<"$exposure_status")" != "ready" || "$(jq -r '.data.domain.dns_status' <<<"$exposure_status")" != "ready" || "$(jq -r '.data.domain.tls_status' <<<"$exposure_status")" != "ready" ]]; then
  echo "exposure status dimensions diverged: $exposure_status" >&2
  docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -x -c "SELECT ac.id,ac.type,ac.status,ac.delivery_attempts,ac.lease_until,ac.completed_at,ac.error FROM exposures e LEFT JOIN agent_commands ac ON ac.id=e.command_id WHERE e.id='$exposure_id'::uuid;" >&2 || true
  kubectl --context "$context" -n "$namespace" logs "$pod_name" -c agent --tail=80 >&2 || true
  kubectl --context "$context" -n "$app_namespace" get service,httproute,certificate -o wide >&2 || true
  exit 1
fi
for forbidden in "$cluster_id" "$app_namespace" 'cluster_id' 'namespace' 'node_ip' 'pod_ip'; do
  [[ "$exposure_status" != *"$forbidden"* ]] || { echo "tenant exposure status leaked forbidden value $forbidden: $exposure_status" >&2; exit 1; }
done
[[ "$(kubectl --context "$context" -n "$app_namespace" get service "$service_name" -o jsonpath='{.spec.ports[0].port}')" == "8080" ]] || { echo "exposure Service was not applied" >&2; exit 1; }
[[ "$(kubectl --context "$context" -n "$app_namespace" get httproute "$route_name" -o jsonpath='{.spec.hostnames[0]}')" == "$exposure_fqdn" ]] || { echo "exposure HTTPRoute was not applied" >&2; exit 1; }
[[ "$(kubectl --context "$context" -n "$app_namespace" get certificate "$certificate_name" -o jsonpath='{.spec.dnsNames[0]}')" == "$exposure_fqdn" ]] || { echo "exposure Certificate was not applied" >&2; exit 1; }
[[ "$(kubectl --context "$context" auth can-i --as=system:serviceaccount:kupilot-system:kupilot-cluster-agent patch httproutes.gateway.networking.k8s.io -n "$app_namespace")" == "yes" ]] || { echo "Cluster Agent lacks managed namespace HTTPRoute permission" >&2; exit 1; }
[[ "$(kubectl --context "$context" auth can-i --as=system:serviceaccount:kupilot-system:kupilot-cluster-agent patch httproutes.gateway.networking.k8s.io -n "$namespace")" == "no" ]] || { echo "Cluster Agent escaped HTTPRoute namespace boundary" >&2; exit 1; }
[[ "$(kubectl --context "$context" auth can-i --as=system:serviceaccount:kupilot-system:kupilot-cluster-agent patch certificates.cert-manager.io -n "$app_namespace")" == "yes" ]] || { echo "Cluster Agent lacks managed namespace Certificate permission" >&2; exit 1; }
[[ "$(kubectl --context "$context" auth can-i --as=system:serviceaccount:kupilot-system:kupilot-cluster-agent patch certificates.cert-manager.io -n "$namespace")" == "no" ]] || { echo "Cluster Agent escaped Certificate namespace boundary" >&2; exit 1; }

[[ "$(kubectl --context "$context" auth can-i --as=system:serviceaccount:kupilot-system:kupilot-cluster-agent patch persistentvolumeclaims -n "$app_namespace")" == "yes" ]] || { echo "Cluster Agent lacks managed namespace PVC permission" >&2; exit 1; }
[[ "$(kubectl --context "$context" auth can-i --as=system:serviceaccount:kupilot-system:kupilot-cluster-agent delete persistentvolumeclaims -n "$app_namespace")" == "yes" ]] || { echo "Cluster Agent lacks managed namespace PVC delete permission" >&2; exit 1; }
[[ "$(kubectl --context "$context" auth can-i --as=system:serviceaccount:kupilot-system:kupilot-cluster-agent patch persistentvolumeclaims -n "$namespace")" == "no" ]] || { echo "Cluster Agent escaped PVC namespace boundary" >&2; exit 1; }
[[ "$(kubectl --context "$context" auth can-i --as=system:serviceaccount:kupilot-system:kupilot-cluster-agent delete persistentvolumeclaims -n "$namespace")" == "no" ]] || { echo "Cluster Agent escaped PVC delete namespace boundary" >&2; exit 1; }
for _ in $(seq 1 60); do
  storage_profiles="$(curl --noproxy '*' --fail --silent --show-error "$api/storage-profiles?environment_id=$environment_id")"
  storage_profile_id="$(jq -r --arg class "$expandable_storage_class" '.data.items[] | select(.storage_class==$class) | .id' <<<"$storage_profiles")"
  [[ "$storage_profile_id" =~ ^[0-9a-f-]{36}$ ]] && break
  sleep 1
done
[[ "$storage_profile_id" =~ ^[0-9a-f-]{36}$ ]] || { echo "Agent did not auto-discover the expandable StorageClass: $storage_profiles" >&2; exit 1; }
[[ "$(jq -r --arg id "$storage_profile_id" '.data.items[] | select(.id==$id) | .storage_class' <<<"$storage_profiles")" == "$expandable_storage_class" ]] || { echo "tenant StorageProfile listing failed: $storage_profiles" >&2; exit 1; }
for forbidden in "$cluster_id" 'cluster_id' 'namespace' 'pvc_name' 'pv_uid'; do
  [[ "$storage_profiles" != *"$forbidden"* ]] || { echo "tenant StorageProfile leaked forbidden value $forbidden: $storage_profiles" >&2; exit 1; }
done
volume_response="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/volumes" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-volume-create" --data "{\"application_id\":\"$application_id\",\"environment_id\":\"$environment_id\",\"name\":\"data-$suffix\",\"type\":\"dynamic\",\"capacity_bytes\":1073741824,\"access_mode\":\"RWO\",\"mount_path\":\"/data\",\"storage_profile_id\":\"$storage_profile_id\",\"retention_policy\":\"retain\"}")"
volume_id="$(jq -r '.data.id' <<<"$volume_response")"
[[ "$volume_id" =~ ^[0-9a-f-]{36}$ ]] || { echo "dynamic volume creation failed: $volume_response" >&2; exit 1; }
volume_submission="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/volumes/$volume_id/provision" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-volume-provision" --data '{}')"
volume_operation_id="$(jq -r '.data.operation.id' <<<"$volume_submission")"
[[ "$(jq -r '.data.volume.status' <<<"$volume_submission")" == "provisioning" && "$volume_operation_id" =~ ^[0-9a-f-]{36}$ ]] || { echo "dynamic PVC provision did not queue: $volume_submission" >&2; exit 1; }
pvc_name="data-$suffix-${volume_id:0:8}"
for _ in $(seq 1 60); do
  kubectl --context "$context" -n "$app_namespace" get pvc "$pvc_name" >/dev/null 2>&1 && break
  sleep 1
done
kubectl --context "$context" -n "$app_namespace" get pvc "$pvc_name" >/dev/null 2>&1 || { echo "Agent did not create dynamic PVC $pvc_name" >&2; exit 1; }
cat <<YAML | kubectl --context "$context" apply -f - >/dev/null
apiVersion: v1
kind: Pod
metadata:
  name: volume-consumer-$suffix
  namespace: $app_namespace
  labels: {kupilot.dev/e2e: "$suffix"}
spec:
  restartPolicy: Never
  containers:
    - name: consumer
      image: kupilot/web:dev
      imagePullPolicy: Never
      command: ["/bin/sh", "-c", "sleep 3600"]
      securityContext: {runAsUser: 0}
      volumeMounts: [{name: data, mountPath: /data}]
  volumes: [{name: data, persistentVolumeClaim: {claimName: $pvc_name}}]
YAML
for _ in $(seq 1 90); do
  volume_list="$(curl --noproxy '*' --fail --silent --show-error "$api/volumes?application_id=$application_id")"
  volume_status="$(jq -r --arg id "$volume_id" '.data.items[] | select(.id==$id) | .status' <<<"$volume_list")"
  pvc_phase="$(kubectl --context "$context" -n "$app_namespace" get pvc "$pvc_name" -o jsonpath='{.status.phase}' 2>/dev/null || true)"
  [[ "$volume_status" == "bound" && "$pvc_phase" == "Bound" ]] && break
  sleep 1
done
volume_operation="$(curl --noproxy '*' --fail --silent --show-error "$api/operations/$volume_operation_id")"
read -r volume_commands volume_executions binding_status <<<"$(docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -At -F ' ' -c "SELECT (SELECT count(*) FROM agent_commands WHERE type='apply_volume.v1' AND payload->>'volume_id'='$volume_id'),COALESCE((SELECT (result->>'execution_count')::int FROM agent_commands WHERE type='apply_volume.v1' AND payload->>'volume_id'='$volume_id'),0),(SELECT status FROM volume_bindings WHERE volume_id='$volume_id'::uuid);")"
[[ "$volume_status" == "bound" && "$pvc_phase" == "Bound" && "$(jq -r '.data.status' <<<"$volume_operation")" == "succeeded" && "$volume_commands" == "1" && "$volume_executions" == "1" && "$binding_status" == "bound" ]] || { echo "dynamic PVC E2E mismatch: volume=$volume_status pvc=$pvc_phase operation=$volume_operation commands=$volume_commands executions=$volume_executions binding=$binding_status" >&2; kubectl --context "$context" -n "$app_namespace" describe pvc,pod >&2 || true; exit 1; }
for forbidden in "$cluster_id" "$app_namespace" "$pvc_name" 'cluster_id' 'namespace' 'pvc_name' 'claim_uid'; do
  [[ "$volume_operation" != *"$forbidden"* ]] || { echo "tenant volume Operation leaked forbidden value $forbidden: $volume_operation" >&2; exit 1; }
done
kubectl --context "$context" -n "$app_namespace" wait --for=condition=Ready "pod/volume-consumer-$suffix" --timeout=90s >/dev/null
volume_marker="kupilot-volume-$suffix"
kubectl --context "$context" -n "$app_namespace" exec "volume-consumer-$suffix" -- /bin/sh -c "printf '%s' '$volume_marker' > /data/kupilot-marker"
kubectl --context "$context" -n "$app_namespace" delete pod "volume-consumer-$suffix" --wait=true >/dev/null

existing_pvc="existing-$suffix"
cat <<YAML | kubectl --context "$context" apply -f - >/dev/null
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: $existing_pvc
  namespace: $app_namespace
  labels: {kupilot.dev/e2e: "$suffix"}
spec:
  storageClassName: standard
  accessModes: [ReadWriteOnce]
  resources: {requests: {storage: 1Gi}}
---
apiVersion: v1
kind: Pod
metadata:
  name: existing-consumer-$suffix
  namespace: $app_namespace
  labels: {kupilot.dev/e2e: "$suffix"}
spec:
  restartPolicy: Never
  containers:
    - name: consumer
      image: $release_image
      imagePullPolicy: Never
      volumeMounts: [{name: data, mountPath: /existing}]
  volumes: [{name: data, persistentVolumeClaim: {claimName: $existing_pvc}}]
YAML
kubectl --context "$context" -n "$app_namespace" wait --for=jsonpath='{.status.phase}'=Bound "pvc/$existing_pvc" --timeout=90s >/dev/null
existing_response="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/volumes" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-existing-create" --data "{\"application_id\":\"$application_id\",\"environment_id\":\"$environment_id\",\"name\":\"existing-$suffix\",\"type\":\"existing\",\"capacity_bytes\":1073741824,\"access_mode\":\"RWO\",\"mount_path\":\"/existing\",\"existing_claim\":\"$existing_pvc\",\"retention_policy\":\"retain\"}")"
existing_volume_id="$(jq -r '.data.id' <<<"$existing_response")"
[[ "$existing_volume_id" =~ ^[0-9a-f-]{36}$ ]] || { echo "existing volume creation failed: $existing_response" >&2; exit 1; }
existing_submission="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/volumes/$existing_volume_id/provision" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-existing-provision" --data '{}')"
existing_operation_id="$(jq -r '.data.operation.id' <<<"$existing_submission")"
for _ in $(seq 1 60); do
  existing_volume_list="$(curl --noproxy '*' --fail --silent --show-error "$api/volumes?application_id=$application_id")"
  existing_volume_status="$(jq -r --arg id "$existing_volume_id" '.data.items[] | select(.id==$id) | .status' <<<"$existing_volume_list")"
  [[ "$existing_volume_status" == "bound" ]] && break
  sleep 1
done
existing_operation="$(curl --noproxy '*' --fail --silent --show-error "$api/operations/$existing_operation_id")"
read -r existing_commands existing_executions existing_binding <<<"$(docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -At -F ' ' -c "SELECT (SELECT count(*) FROM agent_commands WHERE type='bind_existing_volume.v1' AND payload->>'volume_id'='$existing_volume_id'),COALESCE((SELECT (result->>'execution_count')::int FROM agent_commands WHERE type='bind_existing_volume.v1' AND payload->>'volume_id'='$existing_volume_id'),0),(SELECT status FROM volume_bindings WHERE volume_id='$existing_volume_id'::uuid);")"
[[ "$existing_volume_status" == "bound" && "$(jq -r '.data.status' <<<"$existing_operation")" == "succeeded" && "$existing_commands" == "1" && "$existing_executions" == "1" && "$existing_binding" == "bound" ]] || { echo "existing PVC E2E mismatch: volume=$existing_volume_status operation=$existing_operation commands=$existing_commands executions=$existing_executions binding=$existing_binding" >&2; exit 1; }
for forbidden in "$cluster_id" "$app_namespace" "$existing_pvc" 'cluster_id' 'namespace' 'pvc_name' 'claim_uid'; do
  [[ "$existing_operation" != *"$forbidden"* ]] || { echo "existing PVC Operation leaked forbidden value $forbidden: $existing_operation" >&2; exit 1; }
done

rollback_source_id="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/releases" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-rollback-source" --data "{\"application_id\":\"$application_id\",\"environment_id\":\"$environment_id\",\"artifact_id\":\"$artifact_id\",\"desired_spec\":{\"placement_target_id\":\"$placement_target_id\",\"required_capabilities\":{\"architecture\":\"amd64\"},\"replicas\":1,\"cpu_millis\":100,\"memory_bytes\":67108864}}" | jq -r '.data.id')"
curl --noproxy '*' --fail --silent --show-error -X POST "$api/releases/$rollback_source_id/submit" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-rollback-source-submit" --data '{}' >/dev/null
curl --noproxy '*' --fail --silent --show-error -X POST "$api/releases/$rollback_source_id/execute" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-rollback-source-execute" --data '{}' >/dev/null
for _ in $(seq 1 90); do
  rollback_source_status="$(curl --noproxy '*' --fail --silent --show-error "$api/releases?application_id=$application_id" | jq -r --arg id "$rollback_source_id" '.data.items[] | select(.id==$id) | .status')"
  [[ "$rollback_source_status" == "observing" ]] && break
  sleep 1
done
[[ "$rollback_source_status" == "observing" ]] || { echo "rollback source did not reach observing: $rollback_source_status" >&2; exit 1; }
deployment_json="$(kubectl --context "$context" -n "$app_namespace" get deployment "release-app-$suffix" -o json)"
jq -e --arg dynamic "$pvc_name" --arg existing "$existing_pvc" '
  ([.spec.template.spec.volumes[].persistentVolumeClaim.claimName] | sort) == ([$dynamic, $existing] | sort)
  and ([.spec.template.spec.containers[] | select(.name == "application") | .volumeMounts[].mountPath] | sort) == (["/data", "/existing"] | sort)
' <<<"$deployment_json" >/dev/null || { echo "Release workload does not contain the immutable volume snapshot" >&2; echo "$deployment_json" >&2; exit 1; }
read -r snapshot_volumes command_volumes <<<"$(docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -At -F ' ' -c "SELECT jsonb_array_length(rs.config_refs),(SELECT jsonb_array_length(payload->'volumes') FROM agent_commands WHERE type='apply_release.v1' AND payload->>'release_id'='$rollback_source_id') FROM release_snapshots rs WHERE rs.release_id='$rollback_source_id'::uuid;")"
[[ "$snapshot_volumes" == "2" && "$command_volumes" == "2" ]] || { echo "immutable volume projection mismatch: snapshot=$snapshot_volumes command=$command_volumes" >&2; exit 1; }

mounted_pod="$(kubectl --context "$context" -n "$app_namespace" get pods -l "kupilot.io/application-id=$application_id" -o jsonpath='{.items[0].metadata.name}')"
mounted_pod_uid="$(kubectl --context "$context" -n "$app_namespace" get pod "$mounted_pod" -o jsonpath='{.metadata.uid}')"
kubectl --context "$context" -n "$app_namespace" delete pod "$mounted_pod" --wait=true >/dev/null
replacement_pod=""
for _ in $(seq 1 90); do
  replacement_pod="$(kubectl --context "$context" -n "$app_namespace" get pods -l "kupilot.io/application-id=$application_id" -o json | jq -r --arg uid "$mounted_pod_uid" '.items[] | select(.metadata.uid != $uid and any(.status.conditions[]?; .type == "Ready" and .status == "True")) | .metadata.name' | head -n 1)"
  [[ -n "$replacement_pod" ]] && break
  sleep 1
done
[[ -n "$replacement_pod" ]] || { echo "mounted application Pod was not recreated as Ready" >&2; kubectl --context "$context" -n "$app_namespace" get pods -o wide >&2; exit 1; }

cat <<YAML | kubectl --context "$context" apply -f - >/dev/null
apiVersion: v1
kind: Pod
metadata:
  name: volume-reader-$suffix
  namespace: $app_namespace
  labels: {kupilot.dev/e2e: "$suffix"}
spec:
  restartPolicy: Never
  containers:
    - name: reader
      image: kupilot/web:dev
      imagePullPolicy: Never
      command: ["/bin/sh", "-c", "sleep 3600"]
      securityContext: {runAsUser: 0}
      volumeMounts: [{name: data, mountPath: /data}]
  volumes: [{name: data, persistentVolumeClaim: {claimName: $pvc_name}}]
YAML
kubectl --context "$context" -n "$app_namespace" wait --for=condition=Ready "pod/volume-reader-$suffix" --timeout=90s >/dev/null
retained_marker="$(kubectl --context "$context" -n "$app_namespace" exec "volume-reader-$suffix" -- cat /data/kupilot-marker)"
[[ "$retained_marker" == "$volume_marker" ]] || { echo "PVC data did not survive Pod recreation: expected=$volume_marker actual=$retained_marker" >&2; exit 1; }
kubectl --context "$context" -n "$app_namespace" delete pod "volume-reader-$suffix" --wait=true >/dev/null

volume_before_expansion="$(curl --noproxy '*' --fail --silent --show-error "$api/volumes?application_id=$application_id" | jq -c --arg id "$volume_id" '.data.items[] | select(.id==$id)')"
volume_version="$(jq -r '.resource_version' <<<"$volume_before_expansion")"
commands_before_shrink="$(docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -At -c "SELECT count(*) FROM agent_commands WHERE type='expand_volume.v1' AND payload->>'volume_id'='$volume_id';")"
shrink_status="$(curl --noproxy '*' --silent --show-error -o "$temp_dir/shrink.json" -w '%{http_code}' -X POST "$api/volumes/$volume_id/expand" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-volume-shrink" -H "If-Match: \"$volume_version\"" --data '{"capacity_bytes":1073741824}')"
commands_after_shrink="$(docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -At -c "SELECT count(*) FROM agent_commands WHERE type='expand_volume.v1' AND payload->>'volume_id'='$volume_id';")"
[[ "$shrink_status" == "409" && "$commands_before_shrink" == "$commands_after_shrink" ]] || { echo "PVC shrink was not rejected before command creation: status=$shrink_status body=$(cat "$temp_dir/shrink.json")" >&2; exit 1; }

expansion_submission="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/volumes/$volume_id/expand" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-volume-expand" -H "If-Match: \"$volume_version\"" --data '{"capacity_bytes":2147483648}')"
expansion_operation_id="$(jq -r '.data.operation.id' <<<"$expansion_submission")"
[[ "$(jq -r '.data.volume.expansion_status' <<<"$expansion_submission")" == "expanding" && "$expansion_operation_id" =~ ^[0-9a-f-]{36}$ ]] || { echo "PVC expansion did not queue: $expansion_submission" >&2; exit 1; }
for _ in $(seq 1 60); do
  pvc_request="$(kubectl --context "$context" -n "$app_namespace" get pvc "$pvc_name" -o jsonpath='{.spec.resources.requests.storage}' 2>/dev/null || true)"
  [[ "$pvc_request" == "2Gi" ]] && break
  sleep 1
done
if [[ "$pvc_request" != "2Gi" ]]; then
  echo "Agent did not apply the expanded PVC request: $pvc_request" >&2
  kubectl --context "$context" -n "$namespace" logs "$pod_name" -c agent --tail=100 >&2 || true
  docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -x -c "SELECT id,type,status,payload,result,error FROM agent_commands WHERE type='expand_volume.v1' AND payload->>'volume_id'='$volume_id';" >&2 || true
  kubectl --context "$context" -n "$app_namespace" describe pvc "$pvc_name" >&2 || true
  exit 1
fi
# kind's local-path provisioner has no CSI resizer. Simulate only the controller's
# status write so the real Agent wait/reconciliation path can be proven locally.
kubectl --context "$context" -n "$app_namespace" patch pvc "$pvc_name" --subresource=status --type=merge -p '{"status":{"phase":"Bound","capacity":{"storage":"2Gi"}}}' >/dev/null
for _ in $(seq 1 60); do
  volume_after_expansion="$(curl --noproxy '*' --fail --silent --show-error "$api/volumes?application_id=$application_id" | jq -c --arg id "$volume_id" '.data.items[] | select(.id==$id)')"
  [[ "$(jq -r '.expansion_status' <<<"$volume_after_expansion")" == "succeeded" ]] && break
  sleep 1
done
expansion_operation="$(curl --noproxy '*' --fail --silent --show-error "$api/operations/$expansion_operation_id")"
[[ "$(jq -r '.capacity_bytes' <<<"$volume_after_expansion")" == "2147483648" && "$(jq -r '.requested_capacity_bytes' <<<"$volume_after_expansion")" == "2147483648" && "$(jq -r '.observed_capacity_bytes' <<<"$volume_after_expansion")" == "2147483648" && "$(jq -r '.data.status' <<<"$expansion_operation")" == "succeeded" ]] || { echo "PVC expansion did not converge: volume=$volume_after_expansion operation=$expansion_operation" >&2; exit 1; }

cat <<YAML | kubectl --context "$context" apply -f - >/dev/null
apiVersion: v1
kind: Pod
metadata: {name: volume-expanded-reader-$suffix, namespace: $app_namespace, labels: {kupilot.dev/e2e: "$suffix"}}
spec:
  restartPolicy: Never
  containers:
    - name: reader
      image: kupilot/web:dev
      imagePullPolicy: Never
      command: ["/bin/sh", "-c", "sleep 3600"]
      securityContext: {runAsUser: 0}
      volumeMounts: [{name: data, mountPath: /data}]
  volumes: [{name: data, persistentVolumeClaim: {claimName: $pvc_name}}]
YAML
kubectl --context "$context" -n "$app_namespace" wait --for=condition=Ready "pod/volume-expanded-reader-$suffix" --timeout=90s >/dev/null
[[ "$(kubectl --context "$context" -n "$app_namespace" exec "volume-expanded-reader-$suffix" -- cat /data/kupilot-marker)" == "$volume_marker" ]] || { echo "PVC data changed during expansion" >&2; exit 1; }
kubectl --context "$context" -n "$app_namespace" delete pod "volume-expanded-reader-$suffix" --wait=true >/dev/null

rollback_response="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/releases/$rollback_source_id/rollback" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-rollback" --data '{}')"
rollback_release_id="$(jq -r '.data.id' <<<"$rollback_response")"
[[ "$(jq -r '.data.status' <<<"$rollback_response")" == "deploying" && "$(jq -r '.data.rollback_of_release_id' <<<"$rollback_response")" == "$rollback_source_id" && "$(jq -r '.data.rollback_target_release_id' <<<"$rollback_response")" == "$release_id" ]] || { echo "rollback did not bind source and target: $rollback_response" >&2; exit 1; }
for _ in $(seq 1 90); do
  rollback_status="$(curl --noproxy '*' --fail --silent --show-error "$api/releases?application_id=$application_id" | jq -r --arg id "$rollback_release_id" '.data.items[] | select(.id==$id) | .status')"
  rollback_observation="$(curl --noproxy '*' --fail --silent --show-error "$api/releases/$rollback_release_id/observations")"
  rollback_ready="$(jq -r '.data.metrics.ready_replicas // 0' <<<"$rollback_observation")"
  [[ "$rollback_status" == "observing" && "$rollback_ready" == "1" ]] && break
  sleep 1
done
[[ "$rollback_status" == "observing" && "$rollback_ready" == "1" ]] || { echo "rollback did not converge: status=$rollback_status observation=$rollback_observation" >&2; exit 1; }
rollback_report="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/releases/$rollback_release_id/complete" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-rollback-complete" --data '{}')"
[[ "$(jq -r '.data.result' <<<"$rollback_report")" == "succeeded" && "$(jq -r '.data.checksum_valid' <<<"$rollback_report")" == "true" && "$(jq -r '.data.stage_results.rollback.rollback_target_release_id' <<<"$rollback_report")" == "$release_id" && "$(jq -r '.data.stage_results.rollback.target_report_checksum' <<<"$rollback_report")" == "$report_checksum" ]] || { echo "rollback report lacks immutable target evidence: $rollback_report" >&2; exit 1; }
unchanged_target_report="$(curl --noproxy '*' --fail --silent --show-error "$api/releases/$release_id/report")"
[[ "$(jq -r '.data.id' <<<"$unchanged_target_report")" == "$report_id" && "$(jq -r '.data.checksum' <<<"$unchanged_target_report")" == "$report_checksum" && "$(jq -r '.data.checksum_valid' <<<"$unchanged_target_report")" == "true" ]] || { echo "rollback mutated target report: $unchanged_target_report" >&2; exit 1; }
read -r rollback_source_status rollback_final_status committed_allocations <<<"$(docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -At -F ' ' -c "SELECT (SELECT status FROM releases WHERE id='$rollback_source_id'::uuid),(SELECT status FROM releases WHERE id='$rollback_release_id'::uuid),(SELECT count(*) FROM placement_reservations pr JOIN releases r ON r.id=pr.release_id WHERE r.application_id='$application_id'::uuid AND pr.status='committed');")"
[[ "$rollback_source_status" == "rolled_back" && "$rollback_final_status" == "succeeded" && "$committed_allocations" == "1" ]] || { echo "rollback did not close history/capacity: source=$rollback_source_status rollback=$rollback_final_status committed=$committed_allocations" >&2; exit 1; }

volume_before_detach="$(curl --noproxy '*' --fail --silent --show-error "$api/volumes?application_id=$application_id" | jq -c --arg id "$volume_id" '.data.items[] | select(.id==$id)')"
volume_version="$(jq -r '.resource_version' <<<"$volume_before_detach")"
detach_response="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/volumes/$volume_id/detach" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-volume-detach" -H "If-Match: \"$volume_version\"" --data '{}')"
[[ "$(jq -r '.data.status' <<<"$detach_response")" == "detached" ]] || { echo "Retain detach failed: $detach_response" >&2; exit 1; }
kubectl --context "$context" -n "$app_namespace" get pvc "$pvc_name" >/dev/null || { echo "Retain detach deleted the PVC" >&2; exit 1; }
binding_after_detach="$(docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -At -c "SELECT status FROM volume_bindings WHERE volume_id='$volume_id'::uuid;")"
[[ "$binding_after_detach" == "retained" ]] || { echo "Retain detach did not preserve the binding: $binding_after_detach" >&2; exit 1; }

after_detach_release_id="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/releases" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-after-detach" --data "{\"application_id\":\"$application_id\",\"environment_id\":\"$environment_id\",\"artifact_id\":\"$artifact_id\",\"desired_spec\":{\"placement_target_id\":\"$placement_target_id\",\"required_capabilities\":{\"architecture\":\"amd64\"},\"replicas\":1,\"cpu_millis\":100,\"memory_bytes\":67108864}}" | jq -r '.data.id')"
after_detach_refs="$(docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -At -c "SELECT jsonb_array_length(config_refs) FROM release_snapshots WHERE release_id='$after_detach_release_id'::uuid;")"
[[ "$after_detach_refs" == "1" ]] || { echo "future Release did not exclude the detached dynamic volume: refs=$after_detach_refs" >&2; exit 1; }

detached_version="$(jq -r '.data.resource_version' <<<"$detach_response")"
delete_commands_before="$(docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -At -c "SELECT count(*) FROM agent_commands WHERE type='delete_volume.v1' AND payload->>'volume_id'='$volume_id';")"
wrong_delete_status="$(curl --noproxy '*' --silent --show-error -o "$temp_dir/wrong-delete.json" -w '%{http_code}' -X POST "$api/volumes/$volume_id/delete" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-volume-delete-wrong" -H "If-Match: \"$detached_version\"" --data '{"confirmation_name":"wrong-name"}')"
delete_commands_after="$(docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -At -c "SELECT count(*) FROM agent_commands WHERE type='delete_volume.v1' AND payload->>'volume_id'='$volume_id';")"
[[ "$wrong_delete_status" == "400" && "$delete_commands_before" == "$delete_commands_after" ]] || { echo "wrong delete confirmation was not fenced: status=$wrong_delete_status body=$(cat "$temp_dir/wrong-delete.json")" >&2; exit 1; }

delete_submission="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/volumes/$volume_id/delete" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-volume-delete" -H "If-Match: \"$detached_version\"" --data "{\"confirmation_name\":\"data-$suffix\"}")"
delete_operation_id="$(jq -r '.data.operation.id' <<<"$delete_submission")"
[[ "$(jq -r '.data.volume.status' <<<"$delete_submission")" == "deleting" && "$delete_operation_id" =~ ^[0-9a-f-]{36}$ ]] || { echo "permanent PVC deletion did not queue: $delete_submission" >&2; exit 1; }
for _ in $(seq 1 60); do
  deleted_volume="$(curl --noproxy '*' --fail --silent --show-error "$api/volumes?application_id=$application_id" | jq -c --arg id "$volume_id" '.data.items[] | select(.id==$id)')"
  pvc_exists="$(kubectl --context "$context" -n "$app_namespace" get pvc "$pvc_name" --ignore-not-found -o name)"
  [[ "$(jq -r '.status' <<<"$deleted_volume")" == "deleted" && -z "$pvc_exists" ]] && break
  sleep 1
done
delete_operation="$(curl --noproxy '*' --fail --silent --show-error "$api/operations/$delete_operation_id")"
[[ "$(jq -r '.status' <<<"$deleted_volume")" == "deleted" && -z "$pvc_exists" && "$(jq -r '.data.status' <<<"$delete_operation")" == "succeeded" ]] || { echo "permanent PVC deletion did not converge: volume=$deleted_volume operation=$delete_operation pvc=$pvc_exists" >&2; exit 1; }
for forbidden in "$cluster_id" "$app_namespace" "$pvc_name" 'cluster_id' 'namespace' 'pvc_name' 'claim_uid'; do
  [[ "$delete_operation" != *"$forbidden"* ]] || { echo "delete Operation leaked physical identity $forbidden: $delete_operation" >&2; exit 1; }
done

existing_before_detach="$(curl --noproxy '*' --fail --silent --show-error "$api/volumes?application_id=$application_id" | jq -c --arg id "$existing_volume_id" '.data.items[] | select(.id==$id)')"
existing_detach="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/volumes/$existing_volume_id/detach" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-existing-detach" -H "If-Match: \"$(jq -r '.resource_version' <<<"$existing_before_detach")\"" --data '{}')"
[[ "$(jq -r '.data.status' <<<"$existing_detach")" == "detached" ]] || { echo "existing PVC detach failed: $existing_detach" >&2; exit 1; }
kubectl --context "$context" -n "$app_namespace" get pvc "$existing_pvc" >/dev/null || { echo "existing PVC was deleted during detach" >&2; exit 1; }
existing_delete_status="$(curl --noproxy '*' --silent --show-error -o "$temp_dir/existing-delete.json" -w '%{http_code}' -X POST "$api/volumes/$existing_volume_id/delete" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-existing-delete" -H "If-Match: \"$(jq -r '.data.resource_version' <<<"$existing_detach")\"" --data "{\"confirmation_name\":\"existing-$suffix\"}")"
[[ "$existing_delete_status" == "409" ]] || { echo "platform attempted to delete a user-owned existing PVC: status=$existing_delete_status body=$(cat "$temp_dir/existing-delete.json")" >&2; exit 1; }

zero_volume_release_id="$(curl --noproxy '*' --fail --silent --show-error -X POST "$api/releases" -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-release-$suffix-zero-volumes" --data "{\"application_id\":\"$application_id\",\"environment_id\":\"$environment_id\",\"artifact_id\":\"$artifact_id\",\"desired_spec\":{\"placement_target_id\":\"$placement_target_id\",\"required_capabilities\":{\"architecture\":\"amd64\"},\"replicas\":1,\"cpu_millis\":100,\"memory_bytes\":67108864}}" | jq -r '.data.id')"
zero_volume_refs="$(docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -At -c "SELECT jsonb_array_length(config_refs) FROM release_snapshots WHERE release_id='$zero_volume_release_id'::uuid;")"
[[ "$zero_volume_refs" == "0" ]] || { echo "future Release retained detached volumes: refs=$zero_volume_refs" >&2; exit 1; }

certificate_list="$(curl --noproxy '*' --fail --silent --show-error "$api/ops/clusters/$cluster_id/agent-certificates")"
if [[ "$certificate_list" == *"PRIVATE KEY"* || "$certificate_list" == *"certificate_pem"* ]]; then echo "certificate list leaked key or certificate PEM" >&2; exit 1; fi
active_serial="$(jq -r '.data.items[] | select(.status=="active") | .serial_hex' <<<"$certificate_list")"
[[ -n "$active_serial" ]] || { echo "rotated active certificate was not listed" >&2; exit 1; }
curl --noproxy '*' --fail --silent --show-error -X POST "$api/ops/clusters/$cluster_id/agent-certificates/$active_serial/revoke" \
  -H 'Content-Type: application/json' -H "Idempotency-Key: mtls-revoke-$suffix" --data '{"reason":"kind mTLS revocation E2E"}' >/dev/null

for _ in $(seq 1 20); do
  phase="$(kubectl --context "$context" -n "$namespace" get pod "$pod_name" -o jsonpath='{.status.phase}' 2>/dev/null || true)"
  [[ "$phase" == "Failed" ]] && break
  sleep 1
done
logs="$(kubectl --context "$context" -n "$namespace" logs "$pod_name" -c agent 2>/dev/null || true)"
[[ "$logs" == *"Unauthenticated"* ]] || { echo "revoked Agent stream was not rejected" >&2; echo "$logs" >&2; exit 1; }

read -r active_count superseded_count revoked_count rotation_events outbox_events <<<"$(docker exec "$postgres_container" psql -U kupilot_dev -d kupilot_dev -At -F ' ' -c "SELECT count(*) FILTER(WHERE status='active'),count(*) FILTER(WHERE status='superseded'),count(*) FILTER(WHERE status='revoked'),(SELECT count(*) FROM agent_registration_events WHERE cluster_id='$cluster_id'::uuid AND event_type='certificate.rotate' AND result='success'),(SELECT count(*) FROM outbox_events WHERE aggregate_id IN (SELECT id FROM agent_certificates WHERE cluster_id='$cluster_id'::uuid) AND event_type='agent_certificate.rotated.v1') FROM agent_certificates WHERE cluster_id='$cluster_id'::uuid;")"
[[ "$active_count" == "0" && "$superseded_count" == "1" && "$revoked_count" == "1" && "$rotation_events" == "1" && "$outbox_events" == "1" ]] || { echo "unexpected certificate state: active=$active_count superseded=$superseded_count revoked=$revoked_count events=$rotation_events outbox=$outbox_events" >&2; exit 1; }

echo "Agent kind mTLS, resource synchronization, StorageClass discovery, volume snapshot/mount/data retention/expansion/detach/delete, release apply, command recovery and revocation E2E passed: cluster=$cluster_id agent=$agent_id"
