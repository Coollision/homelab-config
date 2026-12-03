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
{{- if (default dict .Values.vpnEgress).mac }}
{{- $ctx := deepCopy . -}}
{{- $vals := deepCopy .Values -}}
{{- include "shared-lib.vpnEgress.apply" (dict "root" . "values" $vals) -}}
{{- $_ := set $ctx "Values" $vals -}}
{{ include "shared-lib.render" $ctx }}
{{- else }}
{{ include "shared-lib.render" . }}
{{- end }}
{{- end }}

{{- define "shared-lib.render" -}}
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