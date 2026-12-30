#!/bin/sh
# Black-box tests: builds both binaries and drives them with a mock n8n and Slack, plus the n8n workflow against an
# in-memory Postgres. Needs go, node and openssl.
set -eu
cd "$(dirname "$0")"
mkdir -p bin
(cd ../images/guest-portal && go build -o ../../e2e/bin/guest-portal .)
(cd ../images/slack-bridge && go build -o ../../e2e/bin/slack-bridge .)
[ -d node_modules ] || npm ci --no-audit --no-fund
PORTAL_BIN=bin/guest-portal node test-portal.mjs
BRIDGE_BIN=bin/slack-bridge node test-bridge.mjs
node test-workflow.mjs ../n8n/workflow.json
