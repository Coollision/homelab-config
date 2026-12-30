{{- define "gastwifi.labels" -}}
app.kubernetes.io/name: {{ . }}
app.kubernetes.io/part-of: gastwifi
{{- end }}

{{- define "gastwifi.hardened" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities:
  drop: ["ALL"]
{{- end }}

{{- define "gastwifi.egressToN8n" -}}
- to:
    - namespaceSelector:
        matchLabels:
          kubernetes.io/metadata.name: {{ .Values.n8n.namespace }}
      podSelector:
        matchLabels:
          {{- toYaml .Values.n8n.podLabels | nindent 10 }}
  ports:
    - {protocol: TCP, port: 5678}
- to:
    - namespaceSelector:
        matchLabels:
          kubernetes.io/metadata.name: kube-system
      podSelector:
        matchLabels:
          k8s-app: kube-dns
  ports:
    - {protocol: UDP, port: 53}
    - {protocol: TCP, port: 53}
{{- end }}
