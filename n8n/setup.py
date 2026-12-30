#!/usr/bin/env python3
"""Creates the guest Wi-Fi credentials in n8n and imports the workflow (inactive). Prints no secrets."""
import json
import subprocess
import sys
from pathlib import Path

VAULT = "/opt/homebrew/bin/vault"
WORKFLOW = Path(__file__).parent / "workflow.json"
UNIFI_CRED = "5rICpjGadg5NX7VT"  # existing "Unifi api Key"
WORKFLOW_ID = "gastwifiApprove1"
CREDS = {
    "portal": ("gwPortalHeader01", "Gastwifi portal secret"),
    "bridge": ("gwBridgeHeader01", "Gastwifi bridge secret"),
    "slack": ("gwSlackBearer001", "Gastwifi Slack bot"),
    "pg": ("gwPostgres000001", "Gastwifi Postgres"),
}
secrets = []


def run(args, data=None, what=""):
    r = subprocess.run(args, input=data, capture_output=True, text=True)
    if r.returncode != 0:
        msg = (r.stderr or r.stdout)[-400:]
        for s in secrets:
            msg = msg.replace(s, "***")
        sys.exit(f"mislukt: {what}: {msg}")
    return r.stdout.strip()


def vault(path, field):
    return run([VAULT, "kv", "get", f"-field={field}", path], what=f"vault {path} {field}")


def secret(path, field):
    value = vault(path, field)
    secrets.append(value)
    return value


def pod(script, data=None, what=""):
    return run(["kubectl", "exec", "-i", "-n", "smarthome", "n8n-0", "-c", "n8n", "--", "sh", "-c", script], data, what)


domain = vault("kv/shared/domains", "domain")
unifi = f"https://unifi.{domain}/proxy/network/integration/v1"
portal_secret = secret("kv/workload/smarthome/guest-portal", "shared-secret")
bridge_secret = secret("kv/workload/smarthome/slack-bridge", "shared-secret")
bot_token = secret("kv/workload/smarthome/slack-bridge", "bot-token")
channel = vault("kv/workload/smarthome/slack-bridge", "channel-id")
prefix = vault("kv/workload/smarthome/guest-portal", "guest-cidr").rsplit(".", 1)[0] + "."
pg_user = vault("kv/workload/smarthome/n8n", "user")
pg_password = secret("kv/workload/smarthome/n8n", "password")
pg_host = run(["kubectl", "get", "cm", "-n", "smarthome", "smarthome-db", "-o", "jsonpath={.data.host}"], what="db host")


def header(key, name, value):
    cid, label = CREDS[key]
    return {"id": cid, "name": label, "type": "httpHeaderAuth", "data": {"name": name, "value": value}}


credentials = [
    header("portal", "X-Guest-Secret", portal_secret),
    header("bridge", "X-Guest-Secret", bridge_secret),
    header("slack", "Authorization", f"Bearer {bot_token}"),
    {"id": CREDS["pg"][0], "name": CREDS["pg"][1], "type": "postgres",
     "data": {"host": pg_host, "port": 5432, "database": "n8n", "user": pg_user, "password": pg_password, "ssl": "disable"}},
]

# the UniFi key is only decrypted inside the pod; only the site id comes out
site_js = r"""
const c = require('/tmp/gw-u.json')[0].data;
fetch(process.argv[1] + '/sites', {headers: {[c.name]: c.value}})
  .then(r => r.json()).then(j => console.log(j.data.map(s => s.id + ' ' + s.internalReference).join('\n')))
  .catch(() => process.exit(1));
"""
sites = pod(
    f"umask 077; n8n export:credentials --id={UNIFI_CRED} --decrypted --output=/tmp/gw-u.json >/dev/null 2>&1; "
    f"cat > /tmp/gw-s.js; node /tmp/gw-s.js '{unifi}'; rc=$?; rm -f /tmp/gw-u.json /tmp/gw-s.js; exit $rc",
    site_js.replace("process.argv[1]", "process.argv[2]"),
    "UniFi site ophalen")
rows = [line.split() for line in sites.splitlines() if line]
site_id = next((r[0] for r in rows if len(r) > 1 and r[1] == "default"), rows[0][0])

wf = json.loads(WORKFLOW.read_text())
wf["id"] = WORKFLOW_ID
wf["active"] = False
wf.setdefault("settings", {})["availableInMCP"] = True
config = {"unifi": unifi, "siteId": site_id, "channel": channel, "guestPrefix": prefix}


def attach(node, kind, cid, label):
    node["credentials"] = {kind: {"id": cid, "name": label}}


for node in wf["nodes"]:
    name, ntype = node["name"], node["type"]
    if name == "Config":
        for a in node["parameters"]["assignments"]["assignments"]:
            a["value"] = config[a["name"]]
    elif ntype.endswith(".postgres"):
        attach(node, "postgres", *CREDS["pg"])
    elif ntype.endswith(".webhook"):
        attach(node, "httpHeaderAuth", *CREDS["bridge" if name == "Action" else "portal"])
    elif ntype.endswith(".httpRequest"):
        if name.startswith("UniFi"):
            attach(node, "httpHeaderAuth", UNIFI_CRED, "Unifi api Key")
        else:
            attach(node, "httpHeaderAuth", *CREDS["slack"])


def import_file(command, payload, what):
    out = pod(f"umask 077; cat > /tmp/gw-i.json; n8n {command} --input=/tmp/gw-i.json >/tmp/gw-o 2>&1; rc=$?; "
              "tail -3 /tmp/gw-o; rm -f /tmp/gw-i.json /tmp/gw-o; exit $rc", json.dumps(payload), what)
    for s in secrets:
        out = out.replace(s, "***")
    print(f"{what}: {out.splitlines()[-1] if out else 'ok'}")


import_file("import:credentials", credentials, "credentials")
import_file("import:workflow", [wf], "workflow")
print(f"workflow id: {WORKFLOW_ID}")
