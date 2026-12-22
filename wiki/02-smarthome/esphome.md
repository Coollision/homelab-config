# ESPHome

[← Back to Home](../Home.md) · Smarthome: [Home Assistant](home-assistant.md) · See also: the `esphome-device-ops` skill

`workload/smarthome/esphome` runs the ESPHome dashboard — the firmware build/flash/manage
UI for ESP32/ESP8266-based devices. There's deliberately **no ESPHome MCP server** for
Claude Code to drive; all device operations go through `kubectl exec` into this pod plus
the dashboard's own JSON API. See the `esphome-device-ops` skill for the actual commands.

## Networking: mDNS, not ping

The dashboard is configured to discover devices via mDNS rather than ping, because ping
can't cross VLANs and multicast otherwise wouldn't reach IoT-VLAN devices from a
cluster-internal pod. This means the pod carries a MACVLAN leg on the IoT VLAN — and,
critically, that leg **must** use the `sbr` chained CNI plugin (see
[Networking](../01-platform/networking.md#multus--systemkube-systemmultus)). Without it,
the IoT VLAN's DHCP-assigned default route hijacks the pod's egress, and firmware
compiles start failing with DNS resolution errors for the exact packages they need to
download — a genuinely confusing failure mode if you don't already know to check routing
first.

## Resource sizing

The dashboard's device-catalog rewrite in a past ESPHome release roughly doubled its idle
memory footprint and made firmware-compile memory spikes much larger; a memory limit that
was fine for the old dashboard will OOMKill the new one on startup, presenting as a
"WebSocket not connected" error in the browser with no obvious cause. If you ever see
that symptom after an ESPHome version bump, check for an OOMKill before debugging
anything else.

## Scale-to-zero

Enrolled in Sablier with a deliberately long session duration (hours, not minutes) — so a
batch of firmware compiles and OTA pushes can run to completion without the pod scaling
down mid-job.

!!! warning "A long CLI session can still outlive the Sablier session"
    `kubectl exec` traffic does not refresh the Sablier session, only requests through the ingress do. A
    multi-device compile and OTA run that goes past the session duration loses its pod mid-compile and fails with
    `container not found`. Hit the dashboard URL between steps, or re-scale and resume; `/config` is on the PVC so
    nothing is lost.

## Logs to Loki (syslog)

All online devices send their logs (INFO and up) to the Alloy IoT syslog listener, see
[Observability](../01-platform/observability.md). They land in Loki as `source="iot"`, with `hostname` = the device
name and `app` = the ESPHome logger tag (`wifi`, `api`, `sensor`, ...).

The block each device YAML carries (the address is `!secret syslog_host` in the PVC-only `secrets.yaml`, the load
balancer address; never put it in this repo):

```yaml
time:
  - platform: homeassistant   # no NTP needed, so no extra firewall rule
    id: ha_time
udp:
  id: syslog_udp
  addresses:
    - !secret syslog_host
syslog:
  udp_id: syslog_udp
  time_id: ha_time
  port: 10556
  format: RFC5424             # RFC3164 (the default) would not parse on this listener
  level: INFO
```

- Needs no firewall change for new devices: the UniFi policy `IOT => SERVERS : syslog` allows the whole IoT zone to
  that one address and port. Alloy rate-limits per device and overall, so a noisy device loses lines, not the cluster.
- Measured cost on the ESP8266 boards: about 40% RAM and 41-43% flash with the block; ESP32 variants had room too, but
  the C6 boards sit near 86% flash and the S2 near 70% RAM, so check before adding more components.
- Without a valid time the timestamp is left out and Loki stamps the line on arrival.
