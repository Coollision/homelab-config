#!/bin/bash
# Run inside the freshly built image; any failure stops the publish.
set -euo pipefail
claude --version
kubectl version --client
helm version --short
kustomize version
yq --version
jq --version
argocd.real version --client
gh --version
vault version
websocat --version
uv --version
# ha-mcp exits without HA credentials even for --help, so check that the installed package imports.
command -v ha-mcp >/dev/null
/opt/uv/tools/ha-mcp/bin/python -c 'import ha_mcp'
ansible --version
ansible-galaxy collection list | grep -q community.general
yamllint --version
python3 -c 'import websockets, paho.mqtt, yaml, requests'
for c in git ssh dig ping nc rsync shellcheck sqlite3 mosquitto_pub; do command -v "$c" >/dev/null; done
echo "smoke test ok"
