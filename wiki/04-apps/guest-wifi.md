# Guest Wi-Fi approval

Every new device on the guest network is let in by a resident, with a button in Slack.

!!! info "The code is not on `master`"
    The whole setup lives in the orphan branch
    [`guest-wifi`](https://github.com/Coollision/homelab-config/tree/guest-wifi): Go sources, Helm chart, ArgoCD
    application, n8n workflow, Slack manifest, tests and the install steps (its README). This page is the overview.

## Architecture

```mermaid
flowchart LR
  subgraph guestnet[Guest VLAN]
    guest([Guest device])
  end
  subgraph cluster[K3s]
    portal["gastwifi-portal<br/>(ns default, own LB IP)"]
    bridge["gastwifi-bridge<br/>(ns smarthome)"]
    n8n[n8n workflow]
    db[(Postgres<br/>schema gastwifi)]
  end
  unifi[UniFi gateway]
  slack((Slack<br/>private channel))

  guest -- "1. connects, gets redirected" --> unifi
  guest -- "2. HTTPS, 80/443 only" --> portal
  portal -- "3. webhook + shared secret" --> n8n
  n8n <--> db
  n8n -- "4. message with buttons" --> slack
  bridge <-. "5. Socket Mode, outbound" .-> slack
  bridge -- "6. webhook + own secret" --> n8n
  n8n -- "7. authorize / revoke" --> unifi
```

## A request from start to end

```mermaid
sequenceDiagram
  participant G as Guest
  participant P as Portal
  participant N as n8n
  participant S as Slack
  participant U as UniFi
  G->>P: name
  P->>N: guest-request (source IP, name)
  N->>U: which guest device has this IP?
  N->>N: claim (one open request per MAC, max 5)
  N->>S: message with buttons
  loop page polls
    G->>P: status
    P->>N: guest-status
  end
  S->>N: click (through the bridge)
  N->>S: "being let in by ..."
  N->>U: authorize for the chosen time
  N->>S: final message with a revoke button
  P-->>G: approved by ..., valid until ...
```

A request expires after 15 minutes. A device that was let in during the last 90 days gets its name filled in and
asks by itself, at most once per 12 hours; approval is never automatic.

## Parts

| Part | Where | Notes |
|---|---|---|
| Portal | Deployment `gastwifi-portal`, ns `default` | Go on `scratch`; in `default` because the wildcard certificate Secret lives there, so no new name in CT logs |
| Bridge | Deployment `gastwifi-bridge`, ns `smarthome` | Go on `scratch`; holds the Slack app token, nothing connects to it |
| Workflow | n8n, "Gastwifi goedkeuring" | webhooks `guest-request`, `guest-status`, `guest-action`; minute job for expiry |
| State | n8n's Postgres, schema `gastwifi` | tables `requests` and `devices` |
| ArgoCD app | `gastwifi`, project `tests`, branch `guest-wifi` | applied once by hand from `argocd/application.yaml`; not part of any ApplicationSet |
| Images | `ghcr.io/coollision/guest-portal`, `.../slack-bridge` | built by the workflow in the branch; Renovate does not follow it |
| Secrets | `kv/workload/smarthome/guest-portal`, `.../slack-bridge` | key list in the branch README |
| Cat animations | ConfigMaps `guest-portal-cat-*`, ns `default` | private artwork, not in git: `scripts/cats.sh` in the branch |

## Security boundaries

- Guests reach only the portal's address, on TCP 80 and 443. It holds no UniFi or Slack credentials.
- The portal and the bridge use different webhook secrets, so the portal cannot approve anything.
- Nothing is reachable from the internet: Slack is reached outbound (Socket Mode).
- Only the Slack members in `allowed-users` can use the buttons.
- The guest network is open and UniFi authorizes by MAC address: approval controls who gets in the easy way, it is
  not strong authentication.

## UniFi settings

Set by hand, not in git: a static DNS record for the portal host, a pre-authorization allowance and a
hotspot firewall rule for the portal address (80/443), and the hotspot set to an external portal server. WPA3 /
Enhanced Open is **off** on the guest SSID: in transition mode guest devices did not get an IP address.

## Operations

| What | How |
|---|---|
| Logs | `kubectl logs -n default deploy/gastwifi-portal`, `kubectl logs -n smarthome deploy/gastwifi-bridge` |
| Add an approver | add `ID:Name` to `allowed-users`, then hard-refresh and sync `gastwifi` |
| New version | push to the branch, then raise the image tag in `chart/values.yaml` |
| Withdraw access | the revoke button in Slack, or in UniFi |
| Turn it off | restore the hotspot authentication type in UniFi, then delete the `gastwifi` app and its resources |
