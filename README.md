# gastwifi

Guest Wi-Fi where every new device is let in by a resident, from Slack.

A guest joins the open guest network, gets a captive portal page (with a seasonal cat), types a name and waits.
The residents get a Slack message with buttons. One tap and UniFi authorizes the device.

```mermaid
flowchart LR
  guest([Guest device]) -->|80 / 443 only| portal[gastwifi-portal]
  portal -->|webhook| n8n[n8n workflow]
  n8n <--> db[(Postgres)]
  n8n -->|authorize / revoke| unifi[UniFi API]
  n8n -->|message with buttons| slack((Slack))
  slack -.->|clicks, over an outbound websocket| bridge[gastwifi-bridge]
  bridge -->|webhook| n8n
```

Nothing is exposed to the internet: the bridge uses Slack Socket Mode. Guests can reach the portal and nothing else.

## What it does

- Buttons: 12 hours, until tomorrow 23:00, 7 days, deny, and revoke afterwards.
- The page shows the time left, who approved and until when.
- A device that was let in before gets its name filled in and asks by itself (at most once per 12 hours). It is
  never approved automatically.
- Only listed Slack members can press the buttons.

## How a request flows

1. UniFi redirects a new guest to the portal (`:80` only redirects to `:443`).
2. The portal sends the guest's **source address** and name to n8n. n8n looks the device up in UniFi; a MAC from the
   redirect URL is never trusted.
3. n8n claims the request in Postgres (schema `gastwifi`): one open request per device, at most five at once.
4. Slack gets the message. The bridge checks team, channel and user of every click and forwards it to n8n.
5. n8n shows "being let in by ..." for a few seconds, then authorizes the device. Phones often drop the wifi for a
   moment at that point and close the sign-in window.
6. A minute job expires open requests after 15 minutes and marks ended access in Slack.

The `portal`, `status` and `action` webhooks require a header secret; the bridge has its own, so a compromised
portal cannot approve itself. Both containers run non-root on a read-only `scratch` image without a service account
token, behind a NetworkPolicy.

An overview page is in the wiki on `master` (`wiki/04-apps/guest-wifi.md`).

## Layout

| Path | What |
|---|---|
| `images/guest-portal` | portal in Go, standard library only, `FROM scratch` |
| `images/slack-bridge` | Socket Mode bridge in Go, `FROM scratch` |
| `chart/` | one Helm chart for both, Vault placeholders resolved by argocd-lovely-plugin |
| `argocd/application.yaml` | the ArgoCD app that follows this branch |
| `n8n/` | the workflow and the script that imports it with its credentials |
| `slack/manifest.yaml` | the Slack app |
| `scripts/cats.sh` | builds the animation ConfigMaps (artwork lives in a private repo) |
| `e2e/` | black-box tests: `./e2e/run.sh` |

## Deploy

1. **Slack**: create the app from `slack/manifest.yaml`, install it, make an app-level token, invite the bot to a
   private channel.
2. **Vault**: `kv/workload/smarthome/guest-portal` needs `host`, `lb-ip`, `guest-cidr`, `shared-secret`.
   `kv/workload/smarthome/slack-bridge` needs `app-token`, `bot-token`, `team-id`, `channel-id`, `allowed-users`
   (`ID:Name,ID:Name`) and its own `shared-secret`, different from the portal's.
3. **Images**: a push to this branch builds and publishes them. The two ghcr.io packages must be public.
4. **Cats**: `scripts/cats.sh ../cat-doorbell-animations` (optional, the page works without).
5. **App**: `kubectl apply -f argocd/application.yaml`.
6. **n8n**: `python3 -I n8n/setup.py`, run the "Setup (run once)" node, publish the workflow.
7. **UniFi**: for the guest network
   - a static DNS record for the portal host, pointing at its load balancer address;
   - a pre-authorization allowance for that address;
   - a firewall rule from the hotspot zone to that address, TCP 80 and 443, with return traffic;
   - the hotspot set to "External Portal Server" with the portal host name.

   To go back: restore the hotspot authentication type and remove the three additions.

## Known limits

The guest network is open and UniFi authorizes by MAC address. Approval decides who gets in the easy way; it is not
strong authentication.
