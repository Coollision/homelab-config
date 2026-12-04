{{- /* vpnEgress: send ALL pod egress through the VPN-only VLAN, fail closed.
Values (see lib/shared-lib/README.md):
  vpnEgress:
    mac: 02:60:67:9d:64:<app>        # required, MAC scheme in _multus.yaml
    hostname: _stub_<fullname>-vpn   # optional
    parentInterface: vlan60          # optional
    nodeLabelKey: vlan60-trunk       # optional
    interface: net1                  # optional
    image: busybox:1.38              # optional
    dns: cluster | technitium        # optional, default cluster (no DNS change)
Adds a multusNetworks entry (macvlan on the VPN VLAN, DHCP, acceptRa false, no sbr on purpose) and a
leading `vpn-route` initContainer that keeps the cluster CIDRs on eth0 and deletes eth0's default route,
so a pod without a working VPN leg has no way out. Both are put BEFORE the app's own entries. */ -}}
{{- define "shared-lib.vpnEgress.script" -}}
i=0
until ip -4 route | grep -q '^default .* dev {{ .iface }}'; do
  i=$((i+1))
  [ "$i" -gt 60 ] && { echo "ERROR: no default route on {{ .iface }} after 60s"; exit 1; }
  sleep 1
done
GW=$(ip -4 route | awk '/^default .* dev eth0/ {print $3; exit}')
[ -n "$GW" ] || GW=$(ip -4 route | awk '/^10\.42\.0\.0\/16 .* dev eth0/ {print $3; exit}')
[ -n "$GW" ] || { echo "ERROR: no eth0 gateway found"; exit 1; }
ip route replace 10.43.0.0/16 via "$GW" dev eth0
ip route replace 10.42.0.0/16 via "$GW" dev eth0
while ip -4 route | grep -q '^default .* dev eth0'; do ip route del default dev eth0; done
ip -4 route
{{ end -}}

{{- /* Input: dict "root" <chart ctx> "values" <deep-copied Values to adjust in place>. */ -}}
{{- define "shared-lib.vpnEgress.apply" -}}
{{- $vals := .values -}}
{{- $e := $vals.vpnEgress -}}
{{- $full := include "helm.fullname" .root -}}
{{- $iface := $e.interface | default "net1" -}}
{{- $net := dict "name" (printf "%s-vlan60" $full) "interface" $iface "mac" $e.mac "dhcpHostname" ($e.hostname | default (printf "_stub_%s-vpn" $full)) "parentInterface" ($e.parentInterface | default "vlan60") "nodeLabelKey" ($e.nodeLabelKey | default "vlan60-trunk") "type" "macvlan" "mode" "bridge" "acceptRa" false "ipam" (dict "type" "dhcp") -}}
{{- $_ := set $vals "multusNetworks" (prepend ($vals.multusNetworks | default list) $net) -}}
{{- $defaultImage := "busybox:1.38" -}}{{- /* renovate: datasource=docker depName=busybox */ -}}
{{- $init := dict "name" "vpn-route" "image" ($e.image | default $defaultImage) "command" (list "sh" "-c") "args" (list (include "shared-lib.vpnEgress.script" (dict "iface" $iface))) "securityContext" (dict "runAsUser" 0 "runAsGroup" 0 "capabilities" (dict "add" (list "NET_ADMIN"))) -}}
{{- $_ := set $vals "initContainers" (prepend ($vals.initContainers | default list) $init) -}}
{{- $dns := $e.dns | default "cluster" -}}
{{- if eq $dns "technitium" -}}
{{- $_ := set $vals "dnsPolicy" "None" -}}
{{- $_ := set $vals "dnsConfig" (dict "nameservers" (list "<secret:kv/data/shared/network~technitium-1-ip>" "<secret:kv/data/shared/network~technitium-2-ip>" "<secret:kv/data/shared/network~technitium-3-ip>") "options" (list (dict "name" "ndots" "value" "1"))) -}}
{{- else if ne $dns "cluster" -}}
{{- fail (printf "vpnEgress.dns must be cluster or technitium, got %v" $dns) -}}
{{- end -}}
{{- end -}}
