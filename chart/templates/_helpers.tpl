{{/*
Optional admin-provided CA bundle for outbound TLS. The images contain no CA
certificates and expect the cluster to supply them, as the codemowers
platform's workload-trusted-ca admission policy does. These paths match that
policy, which leaves existing mounts and SSL_CERT_FILE untouched.
*/}}
{{- /* The MCP's RFC 8707 resource: its public URL plus /mcp. The short host is
expanded by admission in OIDCClient allowedResources, like the MCP
OIDCClient's own URI. */ -}}
{{- define "driftmower.mcp.resource" -}}
{{- printf "%s/mcp" (trimSuffix "/" (.Values.mcp.publicUrl | default "https://mcp")) -}}
{{- end -}}

{{- /* platform-manager's RFC 8707 resource for the dashboard, or empty. */ -}}
{{- define "driftmower.ui.platformManagerResource" -}}
{{- with .Values.ui.platformManager }}{{ with .url }}{{ $.Values.ui.platformManager.resource | default (printf "%s/api" (trimSuffix "/" .)) }}{{ end }}{{ end }}
{{- end -}}

{{- define "driftmower.trustedCA.env" -}}
{{- if .Values.trustedCA.configMapName }}
- name: SSL_CERT_FILE
  value: /etc/ssl/certs/ca.pem
{{- end }}
{{- end }}

{{- define "driftmower.trustedCA.volumeMount" -}}
{{- if .Values.trustedCA.configMapName }}
- name: trusted-ca
  mountPath: /etc/ssl/certs/ca.pem
  subPath: ca.pem
  readOnly: true
{{- end }}
{{- end }}

{{- define "driftmower.trustedCA.volume" -}}
{{- with .Values.trustedCA.configMapName }}
- name: trusted-ca
  configMap:
    name: {{ . | quote }}
    items:
      - key: {{ $.Values.trustedCA.key | quote }}
        path: ca.pem
{{- end }}
{{- end }}
