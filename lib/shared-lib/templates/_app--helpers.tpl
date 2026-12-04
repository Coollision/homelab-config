{{- /* The ArgoCD sync-wave annotation line for the app's `syncWave` value, or nothing when it is unset.
       Input: the chart context (. / $root / .root). Use as
       `{{- with (include "shared-lib.syncWaveAnnotation" .) }}{{- . | nindent 4 }}{{- end }}`. */ -}}
{{- define "shared-lib.syncWaveAnnotation" -}}
{{- if .Values.syncWave -}}
argocd.argoproj.io/sync-wave: {{ .Values.syncWave | default 0 | quote }}
{{- end -}}
{{- end -}}

{{- /* Name of the workload block in use: "deployment" when set, else "statefulset". Use as
       `index .Values (include "shared-lib.workloadKey" .)` (keeps value types, unlike a fromYaml round trip). */ -}}
{{- define "shared-lib.workloadKey" -}}
{{- if .Values.deployment -}}deployment{{- else -}}statefulset{{- end -}}
{{- end -}}

{{- define "shared-lib.image" -}}
  {{- $config := index .Values (include "shared-lib.workloadKey" .) -}}
  {{- $i := $config.image -}}
  {{- if $i.digest -}}
    {{- printf "%s@sha256:%s" $i.repository $i.digest -}}
  {{- else if contains ":" $i.repository -}}
    {{- printf "%s" $i.repository -}}
  {{- else -}}
    {{- printf "%s:%s" $i.repository (default "latest" $i.tag) -}}
  {{- end -}}
{{- end -}}

{{- define "shared-lib.imagePullPolicy" -}}
{{- $config := index .Values (include "shared-lib.workloadKey" .) -}}
{{- $i := $config.image -}}
{{- $i.imagePullPolicy | default "IfNotPresent" | quote -}}
{{- end -}}

{{- define "shared-lib.env" -}}
{{- if .Values.config }}
env:
  {{- range $key, $value := .Values.config }}
  - name: {{ $key }}
    {{- if not (kindIs "map" $value) }}
    value: {{ $value | quote }}
    {{- else if hasKey $value "secretKeyRef" }}
    valueFrom:
      secretKeyRef:
        name: {{ $value.secretKeyRef.name }}
        key: {{ $value.secretKeyRef.key }}
    {{- else if hasKey $value "configMapKeyRef" }}
    valueFrom:
      configMapKeyRef:
        name: {{ $value.configMapKeyRef.name }}
        key: {{ $value.configMapKeyRef.key }}
    {{- else }}
    {{- fail (printf "config.%s: a map value must be {secretKeyRef: {name, key}} or {configMapKeyRef: {name, key}}" $key) }}
    {{- end }}
  {{- end }}
{{- end }}
{{- end -}}

{{- define "shared-lib.getPorts" }}
{{- (index .Values (include "shared-lib.workloadKey" .)).ports | toYaml -}}
{{- end }}

{{- /* A port value may be a scalar (the port number, protocol TCP) or a map
       {port: <n>, protocol: <TCP|UDP|...>}. These helpers normalise either form.
       Scalar input renders byte-identically to the previous hardcoded behaviour. */ -}}
{{- define "shared-lib.portNumber" -}}
{{- if kindIs "map" . }}{{ .port }}{{ else }}{{ . }}{{ end -}}
{{- end -}}

{{- define "shared-lib.portProtocol" -}}
{{- if kindIs "map" . }}{{ .protocol | default "TCP" }}{{ else }}TCP{{ end -}}
{{- end -}}


{{- define "shared-lib.podSecurityContext" -}}
{{- if .Values.podSecurityContext -}}
securityContext:
  {{- toYaml .Values.podSecurityContext | nindent 2 -}}
{{- end -}}
{{- end -}}

{{- /* Probes. `probes.liveness` / `readiness` / `startup` are passed through as given. `probes.preset:
       slow-start` (with `probes.port`, optional `probes.path` -> httpGet, else tcpSocket) fills in the common
       slow-booting-app triplet: startup every 5s x 60, readiness every 10s, liveness every 30s x 5; an explicit
       liveness/readiness/startup map is merged over the preset's; if it sets its own handler (exec, httpGet,
       tcpSocket or grpc) the preset's handler is dropped, so a probe never ends up with two handlers. */ -}}
{{- define "shared-lib.probes" -}}
{{- $p := .Values.probes | default dict -}}
{{- if and (not $p.preset) (or $p.port $p.path) -}}{{- fail "probes.port/probes.path only apply together with probes.preset" -}}{{- end -}}
{{- if $p.preset -}}
{{- if ne (toString $p.preset) "slow-start" -}}{{- fail (printf "unknown probes.preset %q (supported: slow-start)" (toString $p.preset)) -}}{{- end -}}
{{- if not $p.port -}}{{- fail "probes.preset needs probes.port" -}}{{- end -}}
{{- $h := dict "tcpSocket" (dict "port" $p.port) -}}
{{- if $p.path -}}{{- $h = dict "httpGet" (dict "path" $p.path "port" $p.port) -}}{{- end -}}
{{- $eff := dict -}}
{{- range $k, $t := dict "startup" (dict "periodSeconds" 5 "failureThreshold" 60) "readiness" (dict "periodSeconds" 10) "liveness" (dict "periodSeconds" 30 "failureThreshold" 5) -}}
{{- $o := index $p $k | default dict -}}
{{- $base := deepCopy $h -}}
{{- if or $o.exec $o.httpGet $o.tcpSocket $o.grpc -}}{{- $base = dict -}}{{- end -}}
{{- $_ := set $eff $k (mergeOverwrite $base $t $o) -}}
{{- end -}}
{{- $p = $eff -}}
{{- end -}}
{{- if $p -}}
{{- if $p.liveness -}}
livenessProbe:
  {{- toYaml $p.liveness | nindent 2 -}}
{{- end -}}
{{- if $p.readiness }}
readinessProbe:
  {{- toYaml $p.readiness | nindent 2 -}}
{{- end -}}
{{- /* A startupProbe suspends the liveness/readiness probes until it first succeeds,
       so slow-booting apps can't be killed mid-startup by a liveness failure. Prefer
       this over inflating livenessProbe.initialDelaySeconds: the delay has to cover
       the worst-case boot, which then also delays detection of a real hang. */ -}}
{{- if $p.startup }}
startupProbe:
  {{- toYaml $p.startup | nindent 2 -}}
{{- end -}}
{{- end }}
{{- end -}}

{{- define "shared-lib.hostNetwork" -}}
{{- if .Values.hostNetwork -}}
hostNetwork: true
{{- end -}}
{{- end -}}

{{- define "shared-lib.dnsPolicy" -}}
{{- if .Values.dnsPolicy -}}
dnsPolicy: {{ .Values.dnsPolicy }}
{{- end -}}
{{- end -}}

{{- /* Pod-template checksums of the chart's own `configMaps` / `secrets` values (the common Helm
checksum/config pattern): editing their content changes the pod template, so the Deployment or
StatefulSet rolls on the next ArgoCD sync. Only emitted when the chart defines any, so charts without
them keep an unchanged pod template. ConfigMaps/Secrets created elsewhere are not covered. */ -}}
{{- define "shared-lib.configChecksumAnnotations" -}}
{{- $out := dict -}}
{{- if .Values.configMaps -}}
{{- $_ := set $out "checksum/configmaps" (toYaml .Values.configMaps | sha256sum) -}}
{{- end -}}
{{- if .Values.secrets -}}
{{- $_ := set $out "checksum/secrets" (toYaml .Values.secrets | sha256sum) -}}
{{- end -}}
{{- toYaml $out -}}
{{- end -}}

{{- /* Port KEY an ingress block targets: its `port`, else the workload's only port. Input: dict "root" . "cfg" <ingress map>. */ -}}
{{- define "shared-lib.ingressPortKey" -}}
{{- $ports := include "shared-lib.getPorts" .root | fromYaml -}}
{{- if .cfg.port -}}{{ .cfg.port }}
{{- else if eq (len $ports) 1 -}}{{ keys $ports | first }}
{{- else -}}{{ fail "ingress block needs `port:` unless the workload defines exactly one port" }}
{{- end -}}
{{- end -}}
