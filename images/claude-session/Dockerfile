# Image for the Claude self-hosted session and orchestrator pods (tests/claude/claude-self-hosted on the tests branch).
# Built by .github/workflows/claude-session-image.yml: on changes here, and weekly for base OS patches. Renovate bumps
# the versions below; session pods pull `latest`, so a merged bump reaches the next session without a manifest change.
# Build context is the repo root (it needs ansible/requirements.yml).
FROM node:22.24.0-bookworm

# renovate: datasource=npm depName=@anthropic-ai/claude-code
ARG CLAUDE_VERSION=2.1.358
# renovate: datasource=pypi depName=ha-mcp
ARG HA_MCP_VERSION=10.1.0
# renovate: datasource=github-releases depName=kubernetes/kubernetes
ARG KUBECTL_VERSION=v1.38.0
# renovate: datasource=github-releases depName=helm/helm
ARG HELM_VERSION=v4.3.3
# renovate: datasource=github-releases depName=kubernetes-sigs/kustomize extractVersion=^kustomize/(?<version>.+)$
ARG KUSTOMIZE_VERSION=v5.8.3
# renovate: datasource=github-releases depName=mikefarah/yq
ARG YQ_VERSION=v4.55.1
# renovate: datasource=github-releases depName=jqlang/jq versioning=regex:^jq-(?<major>\d+)\.(?<minor>\d+)(\.(?<patch>\d+))?$
ARG JQ_VERSION=jq-1.8.2
# renovate: datasource=github-releases depName=argoproj/argo-cd
ARG ARGOCD_VERSION=v3.6.7
# renovate: datasource=github-releases depName=cli/cli extractVersion=^v(?<version>.+)$
ARG GH_CLI_VERSION=2.108.0
# renovate: datasource=github-releases depName=hashicorp/vault extractVersion=^v(?<version>.+)$
ARG VAULT_VERSION=2.2.3
# renovate: datasource=github-releases depName=vi/websocat extractVersion=^v(?<version>.+)$
ARG WEBSOCAT_VERSION=1.14.2
# renovate: datasource=github-releases depName=astral-sh/uv
ARG UV_VERSION=0.14.0
# renovate: datasource=pypi depName=ansible-core
ARG ANSIBLE_CORE_VERSION=2.22.1
# renovate: datasource=pypi depName=yamllint
ARG YAMLLINT_VERSION=1.38.0
# renovate: datasource=pypi depName=websockets
ARG WEBSOCKETS_VERSION=17.4
# renovate: datasource=pypi depName=paho-mqtt
ARG PAHO_MQTT_VERSION=2.2.0
# renovate: datasource=pypi depName=PyYAML
ARG PYYAML_VERSION=6.0.5
# renovate: datasource=pypi depName=requests
ARG REQUESTS_VERSION=2.34.2

RUN apt-get update && apt-get install -y --no-install-recommends \
      dnsutils iputils-ping netcat-openbsd traceroute rsync openssh-client shellcheck zip unzip sqlite3 \
      mosquitto-clients tmux less \
  && rm -rf /var/lib/apt/lists/*

RUN set -eu; cd /tmp; \
  dl() { curl -fsSL --retry 3 "$1" -o "$2"; chmod 755 "$2"; }; \
  dl "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/amd64/kubectl" /usr/local/bin/kubectl; \
  dl "https://github.com/mikefarah/yq/releases/download/${YQ_VERSION}/yq_linux_amd64" /usr/local/bin/yq; \
  dl "https://github.com/jqlang/jq/releases/download/${JQ_VERSION}/jq-linux-amd64" /usr/local/bin/jq; \
  dl "https://github.com/vi/websocat/releases/download/v${WEBSOCAT_VERSION}/websocat.x86_64-unknown-linux-musl" /usr/local/bin/websocat; \
  dl "https://github.com/argoproj/argo-cd/releases/download/${ARGOCD_VERSION}/argocd-linux-amd64" /usr/local/bin/argocd.real; \
  curl -fsSL "https://get.helm.sh/helm-${HELM_VERSION}-linux-amd64.tar.gz" | tar -xz; mv linux-amd64/helm /usr/local/bin/helm; \
  curl -fsSL "https://github.com/kubernetes-sigs/kustomize/releases/download/kustomize%2F${KUSTOMIZE_VERSION}/kustomize_${KUSTOMIZE_VERSION}_linux_amd64.tar.gz" | tar -xz -C /usr/local/bin; \
  curl -fsSL "https://github.com/cli/cli/releases/download/v${GH_CLI_VERSION}/gh_${GH_CLI_VERSION}_linux_amd64.tar.gz" | tar -xz; \
  mv "gh_${GH_CLI_VERSION}_linux_amd64/bin/gh" /usr/local/bin/gh; \
  curl -fsSL "https://releases.hashicorp.com/vault/${VAULT_VERSION}/vault_${VAULT_VERSION}_linux_amd64.zip" -o vault.zip; \
  unzip -q vault.zip vault -d /usr/local/bin; \
  curl -fsSL "https://github.com/astral-sh/uv/releases/download/${UV_VERSION}/uv-x86_64-unknown-linux-musl.tar.gz" | tar -xz; \
  mv uv-x86_64-unknown-linux-musl/uv /usr/local/bin/uv; \
  printf '%s\n' '#!/bin/bash' 'export KUBECONFIG=/tmp/home/.kube/argocd-config' 'exec /usr/local/bin/argocd.real --core "$@"' > /usr/local/bin/argocd; \
  chmod 755 /usr/local/bin/argocd; rm -rf /tmp/*

ENV UV_LINK_MODE=copy UV_PYTHON_INSTALL_DIR=/opt/uv/python ANSIBLE_COLLECTIONS_PATH=/opt/ansible/collections
COPY ansible/requirements.yml /tmp/requirements.yml
RUN set -eu; \
  uv venv --python 3.14 /opt/venv; \
  uv pip install --no-cache --python /opt/venv/bin/python3 \
    "ansible-core==${ANSIBLE_CORE_VERSION}" "yamllint==${YAMLLINT_VERSION}" "websockets==${WEBSOCKETS_VERSION}" \
    "paho-mqtt==${PAHO_MQTT_VERSION}" "pyyaml==${PYYAML_VERSION}" "requests==${REQUESTS_VERSION}"; \
  /opt/venv/bin/ansible-galaxy collection install -r /tmp/requirements.yml -p /opt/ansible/collections; \
  UV_TOOL_DIR=/opt/uv/tools UV_TOOL_BIN_DIR=/usr/local/bin uv tool install --no-cache --python 3.14 "ha-mcp==${HA_MCP_VERSION}"; \
  npm install -g "@anthropic-ai/claude-code@${CLAUDE_VERSION}"; \
  npm cache clean --force; rm -rf /tmp/*

ENV PATH=/opt/venv/bin:$PATH DISABLE_AUTOUPDATER=1
# ha-mcp: service calls without first fetching a key from ha_get_skill_guide (same as workload/smarthome/ha-mcp)
ENV STRICT_BPS_UNGATED_TOOLS=ha_call_service
USER 1000
