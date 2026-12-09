#!/usr/bin/env bash
set -euo pipefail

if [[ -z "${CI:-}" ]]; then
  export https_proxy="${https_proxy:-http://127.0.0.1:7897}"
  export http_proxy="${http_proxy:-http://127.0.0.1:7897}"
  export all_proxy="${all_proxy:-socks5://127.0.0.1:7897}"
fi

components=(api-server worker scheduler provisioner agent-hub)
for component in "${components[@]}"; do
  docker build --build-arg "TARGET=cmd/$component" -f build/package/Dockerfile -t "kupilot/$component:dev" .
done
docker build --build-arg "TARGET=agent/cluster-agent" -f build/package/Dockerfile -t kupilot/cluster-agent:dev .
docker build -f build/package/migrator.Dockerfile -t kupilot/migrator:dev .
docker build -f build/package/web.Dockerfile -t kupilot/web:dev .

kind load docker-image --name kupilot-dev \
  kupilot/api-server:dev kupilot/worker:dev kupilot/scheduler:dev kupilot/provisioner:dev \
  kupilot/agent-hub:dev kupilot/cluster-agent:dev kupilot/migrator:dev kupilot/web:dev

helm upgrade --install kupilot-dev deploy/helm/kubepilot --namespace kupilot-system --create-namespace \
  --set global.imagePullPolicy=Never \
  --set global.runtimeMode=development \
  --set api.authMode=dev \
  --set web.runtime.authMode=dev \
  --set scheduler.dnsMode=fake \
  --set scheduler.gatewayTarget=shared-gateway.apps.kupilot.test \
  --set agentHub.insecureDev=true
for deployment in kupilot-api kupilot-web kupilot-worker kupilot-scheduler kupilot-provisioner kupilot-agent-hub; do
  kubectl --context kind-kupilot-dev -n kupilot-system rollout restart "deployment/$deployment"
done
for deployment in kupilot-api kupilot-web kupilot-worker kupilot-scheduler kupilot-provisioner kupilot-agent-hub; do
  kubectl --context kind-kupilot-dev -n kupilot-system rollout status "deployment/$deployment" --timeout=180s
done
