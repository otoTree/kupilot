#!/usr/bin/env bash
set -euo pipefail

dir=.dev/certs
mkdir -p "$dir"
if [[ -s "$dir/ca.crt" && -s "$dir/hub.crt" && -s "$dir/agent.crt" ]]; then
  echo "development certificates already exist"
  exit 0
fi

openssl req -x509 -newkey rsa:2048 -nodes -days 3650 -subj '/CN=KubePilot Dev CA' -keyout "$dir/ca.key" -out "$dir/ca.crt"
openssl req -newkey rsa:2048 -nodes -subj '/CN=agent-hub' -keyout "$dir/hub.key" -out "$dir/hub.csr"
printf 'subjectAltName=DNS:agent-hub,DNS:localhost,IP:127.0.0.1\nextendedKeyUsage=serverAuth\n' > "$dir/hub.ext"
openssl x509 -req -days 365 -in "$dir/hub.csr" -CA "$dir/ca.crt" -CAkey "$dir/ca.key" -CAserial "$dir/ca.srl" -CAcreateserial -extfile "$dir/hub.ext" -out "$dir/hub.crt"
openssl req -newkey rsa:2048 -nodes -subj '/CN=cluster-agent-dev' -keyout "$dir/agent.key" -out "$dir/agent.csr"
printf 'extendedKeyUsage=clientAuth\n' > "$dir/agent.ext"
openssl x509 -req -days 365 -in "$dir/agent.csr" -CA "$dir/ca.crt" -CAkey "$dir/ca.key" -CAserial "$dir/ca.srl" -CAcreateserial -extfile "$dir/agent.ext" -out "$dir/agent.crt"
chmod 600 "$dir"/*.key
echo "development mTLS certificates generated in $dir"
