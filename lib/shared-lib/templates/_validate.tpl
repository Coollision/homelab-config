{{- /* Values guard: fails the render on keys the library does not read (typos such as `livenessProbe:`
       instead of `probes.liveness`, `namesuffix` instead of `nameSuffix`), which would otherwise be dropped
       silently. Checked: top level, storage[], multusNetworks[], ingress_*, probes. The allowlists mirror the
       README values reference; add a key there AND here when a template starts reading it.
       Escape hatch: `allowUnknownValues: true` (top level) turns the whole check off.
       Called at the start of shared-lib.render, so it sees the final values (after vpnEgress/profile/arr-lib). */ -}}
{{- define "shared-lib.validateValues" -}}
{{- if not .Values.allowUnknownValues -}}
{{- $top := list "deployment" "statefulset" "replicaCount" "config" "resources" "securityContext" "podSecurityContext" "probes" "initContainers" "sidecars" "podAnnotations" "podLabels" "labels" "hostNetwork" "dnsPolicy" "dnsConfig" "hostAliases" "serviceAccountName" "automountServiceAccountToken" "priorityClassName" "avoidSlowNodes" "keel" "affinity" "multusAutoNodeAffinity" "nameOverride" "fullnameOverride" "syncWave" "imagePreSync" "disableService" "serviceIp" "externalTrafficPolicy" "clusterIP" "ingress_internal" "ingress_internal_secure" "ingress_external_secure" "homepage" "scaleToZero" "storage" "configMaps" "secrets" "multusNetworks" "networkPolicy" "vpnEgress" "profile" "arrXmlPostgres" "allowUnknownValues" "global" "shared-lib" "arr-lib" -}}
{{- $storage := list "type" "nameSuffix" "mountPath" "subPath" "readOnly" "size" "volumeName" "storageClass" "replicas" "protect" "backup" "snapshots" "dataLocality" "accessModes" "reclaimPolicy" "fsType" "volumeAccessMode" "staleReplicaTimeout" "annotations" "labels" "storagePath" "claimName" "secretName" "configMapName" "medium" "sizeLimit" -}}
{{- $multus := list "name" "interface" "parentInterface" "mac" "dhcpHostname" "dhcpHostnameFromPodName" "ipam" "type" "mode" "acceptRa" "chainedPlugins" "defaultRoute" "ips" "namespace" "cniArgs" "cniVersion" "nodeLabelKey" "syncWave" -}}
{{- $ingress := list "host" "port" "additionalRules" -}}
{{- $probes := list "liveness" "readiness" "startup" "preset" "port" "path" -}}
{{- range $k := keys .Values | sortAlpha -}}
{{- if not (has $k $top) -}}{{- fail (printf "unknown top-level value %q (typo? see lib/shared-lib/README.md; `allowUnknownValues: true` disables this check)" $k) -}}{{- end -}}
{{- end -}}
{{- range $i, $e := .Values.storage -}}
{{- if not (kindIs "map" $e) -}}{{- fail (printf "storage[%d] must be a map" $i) -}}{{- end -}}
{{- range $k := keys $e | sortAlpha -}}
{{- if not (has $k $storage) -}}{{- fail (printf "unknown key %q in storage[%d] (typo? e.g. nameSuffix is case-sensitive)" $k $i) -}}{{- end -}}
{{- end -}}
{{- end -}}
{{- range $i, $e := .Values.multusNetworks -}}
{{- if not (kindIs "map" $e) -}}{{- fail (printf "multusNetworks[%d] must be a map" $i) -}}{{- end -}}
{{- range $k := keys $e | sortAlpha -}}
{{- if not (has $k $multus) -}}{{- fail (printf "unknown key %q in multusNetworks[%d]" $k $i) -}}{{- end -}}
{{- end -}}
{{- end -}}
{{- range $b := list "ingress_internal" "ingress_internal_secure" "ingress_external_secure" -}}
{{- $cfg := index $.Values $b -}}
{{- if $cfg -}}
{{- if not (kindIs "map" $cfg) -}}{{- fail (printf "%s must be a map" $b) -}}{{- end -}}
{{- $allowed := $ingress -}}
{{- if eq $b "ingress_internal_secure" -}}{{- $allowed = append $ingress "serversTransport" -}}{{- end -}}
{{- range $k := keys $cfg | sortAlpha -}}
{{- if not (has $k $allowed) -}}{{- fail (printf "unknown key %q in %s (allowed: %s)" $k $b (join ", " $allowed)) -}}{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- if .Values.probes -}}
{{- if not (kindIs "map" .Values.probes) -}}{{- fail "probes must be a map" -}}{{- end -}}
{{- range $k := keys .Values.probes | sortAlpha -}}
{{- if not (has $k $probes) -}}{{- fail (printf "unknown key %q in probes (use liveness/readiness/startup, not livenessProbe/readinessProbe)" $k) -}}{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
