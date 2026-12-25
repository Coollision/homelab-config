{{- define "shared-lib.workloadMeta" }}
{{- $root := . }}
metadata:
  name: {{ include "helm.fullname" . }}
  namespace: {{ .Release.Namespace }}
  labels:
    {{- include "helm.labels" . | nindent 4 }}
    {{- if (default dict .Values.scaleToZero).enabled }}
    sablier.enable: "true"
    sablier.group: {{ include "helm.fullname" . }}
    {{- end }}
  {{- if or .Values.syncWave .Values.keel }}
  annotations:
    {{- with (include "shared-lib.syncWaveAnnotation" .) }}
    {{- . | nindent 4 }}
    {{- end }}
    {{- if .Values.keel -}}
    {{- if eq .Values.keel.policy "force" }}
    keel.sh/match-tag: "true"
    {{- end }}
    keel.sh/policy: {{ .Values.keel.policy }}
    keel.sh/pollSchedule: {{ .Values.keel.pollSchedule | default "@hourly" | quote }}
    keel.sh/trigger: poll
    {{- end }}
  {{- end }}
{{- end }}

{{- define "shared-lib.podTemplate" }}
{{- $root := . }}
    metadata:
      {{- $annotations := (include "shared-lib.configChecksumAnnotations" . | fromYaml) -}}
      {{- if .Values.podAnnotations -}}
      {{- $annotations = mergeOverwrite $annotations .Values.podAnnotations -}}
      {{- end -}}
      {{- if .Values.multusNetworks -}}
      {{- $annotations = mergeOverwrite $annotations (dict "k8s.v1.cni.cncf.io/networks" (include "shared-lib.multusNetworkAnnotation" .)) -}}
      {{- end -}}
      {{- with $annotations }}
      annotations:
{{ toYaml . | nindent 8 }}
      {{ end }}
      labels:
        {{- include "helm.labels" . | nindent 8 }}
        {{- with .Values.podLabels }}
        {{- toYaml . | nindent 8 }}
        {{- end }}
    spec:
      {{- /* automountServiceAccountToken (top-level value, default false): pods get NO ServiceAccount token unless a chart opts in with `automountServiceAccountToken: true` because it talks to the Kubernetes API. Shared by initContainers and sidecars. Applies to Deployment and StatefulSet. */}}
      automountServiceAccountToken: {{ .Values.automountServiceAccountToken | default false }}
      {{- with .Values.serviceAccountName }}
      serviceAccountName: {{ . }}
      {{- end }}
      {{- with .Values.priorityClassName }}
      priorityClassName: {{ . }}
      {{- end }}
      {{- with (include "shared-lib.podSecurityContext" .) }}
      {{- . | nindent 6 }}
      {{- end }}
      {{- with (include "shared-lib.hostNetwork" .) }}
      {{- . | nindent 6 }}
      {{- end }}
      {{- with (include "shared-lib.dnsPolicy" .) }}
      {{- . | nindent 6 }}
      {{- end }}
      {{- with .Values.dnsConfig }}
      dnsConfig:
        {{- toYaml . | nindent 8 }}
      {{- end }}
      {{- with (include "shared-lib.affinity" .) }}
      {{- . | nindent 6 }}
      {{- end }}
      {{- if .Values.hostAliases }}
      hostAliases:
        {{- toYaml .Values.hostAliases | nindent 8 }}
      {{- end }}
      {{- with .Values.initContainers }}
      initContainers:
{{ toYaml . | nindent 8 }}
      {{- end }}
      containers:
        - {{ include "shared-lib.container" . | indent 10 | trim }}
        {{- with .Values.sidecars }}
{{ toYaml . | indent 8 }}
        {{- end }}
      {{- if .Values.storage }}
      volumes:
        {{- range .Values.storage }}
        - name: {{ include "shared-lib.storage.pvcName" (dict "root" $root "storage" .) }}
          {{- if eq .type "secret" }}
          secret:
            secretName: {{ .secretName }}
          {{- else if eq .type "configMap" }}
          configMap:
            name: {{ .configMapName }}
          {{- else if eq .type "emptyDir" }}
          emptyDir:
            {{- with .medium }}
            medium: {{ . }}
            {{- end }}
            {{- with .sizeLimit }}
            sizeLimit: {{ . }}
            {{- end }}
          {{- else }}
          persistentVolumeClaim:
            {{- if eq .type "existingClaim" }}
            claimName: {{ .claimName }}
            {{- else }}
            claimName: {{ include "shared-lib.storage.pvcName" (dict "root" $root "storage" .) }}
            {{- end }}
          {{- end }}
        {{- end }}
      {{- end }}
{{- end }}
