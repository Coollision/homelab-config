{{/*
Main entrypoint for the shared library chart. It will render all underlying templates based on the provided values.
*/}}

{{- define "shared-lib.all" -}}
{{- if and (hasKey .Values "vpnEgress") .Values.vpnEgress (not (kindIs "map" .Values.vpnEgress)) }}
{{- fail "vpnEgress must be a map (e.g. vpnEgress: {mac: \"02:60:67:9d:64:XX\"})" }}
{{- end }}
{{- if and (kindIs "map" .Values.vpnEgress) .Values.vpnEgress (not .Values.vpnEgress.mac) }}
{{- fail "vpnEgress.mac is required (refusing to render a pod without the VPN leg)" }}
{{- end }}
{{- $root := . -}}
{{- if .Values.profile }}
{{- $root = deepCopy . -}}
{{- $pvals := deepCopy .Values -}}
{{- include "shared-lib.profile.apply" (dict "values" $pvals) -}}
{{- $_ := set $root "Values" $pvals -}}
{{- end }}
{{- if (default dict $root.Values.vpnEgress).mac }}
{{- $ctx := deepCopy $root -}}
{{- $vals := deepCopy $root.Values -}}
{{- include "shared-lib.vpnEgress.apply" (dict "root" $root "values" $vals) -}}
{{- $_ := set $ctx "Values" $vals -}}
{{ include "shared-lib.render" $ctx }}
{{- else }}
{{ include "shared-lib.render" $root }}
{{- end }}
{{- end }}

{{- /* `profile: linuxserver` adds the env every linuxserver.io-style image takes (TZ, PUID, PGID) under
       `config`; keys the chart sets itself win. Input: dict "values" <deep-copied Values to adjust in place>. */ -}}
{{- define "shared-lib.profile.apply" -}}
{{- if eq (toString .values.profile) "linuxserver" -}}
{{- $_ := set .values "config" (mergeOverwrite (dict "TZ" "Europe/Brussels" "PUID" 1000 "PGID" 1000) (.values.config | default dict)) -}}
{{- else -}}
{{- fail (printf "unknown profile %q (supported: linuxserver)" (toString .values.profile)) -}}
{{- end -}}
{{- end -}}

{{- define "shared-lib.render" -}}
{{- include "shared-lib.validateValues" . -}}
{{- if .Values.secrets }}
{{ include "shared-lib.secrets" . }}
---
{{- end }}
{{- if .Values.configMaps }}
{{ include "shared-lib.configmaps" . }}
---
{{- end }}
{{- if .Values.deployment }}
{{ include "shared-lib.deployment" . }}
{{- else if .Values.statefulset }}
{{ include "shared-lib.statefulset" . }}
{{- else }}
{{- "need to have a deployment or statefulset" | fail -}}
{{- end }}
{{- if not .Values.disableService }}
---
{{ include "shared-lib.service" . }}
{{- end }}
{{- if (default dict .Values.scaleToZero).enabled }}
---
{{ include "shared-lib.middleware_sablier" . }}
{{- end }}
{{- if .Values.ingress_internal }}
---
{{ include "shared-lib.ingress_internal" . }}
{{- end }}
{{- if .Values.ingress_internal_secure }}
---
{{ include "shared-lib.ingress_internal_secure" . }}
{{- end }}
{{- if .Values.ingress_external_secure }}
---
{{ include "shared-lib.ingress_external_secure" . }}
{{- end }}
{{- if and .Values.networkPolicy (not (kindIs "map" .Values.networkPolicy)) }}
{{- fail "networkPolicy must be a map (e.g. networkPolicy: {enabled: true})" }}
{{- end }}
{{- if (default dict .Values.networkPolicy).enabled }}
---
{{ include "shared-lib.networkPolicy" . }}
{{- end }}
{{- if .Values.multusNetworks }}
---
{{ include "shared-lib.multusNads" . }}
{{- end }}
{{- if .Values.storage }}
---
{{ include "shared-lib.storage" . }}
{{- end }}
{{- if .Values.imagePreSync }}
---
{{ include "shared-lib.imagePreSync" . }}
{{- end }}
{{- end }}