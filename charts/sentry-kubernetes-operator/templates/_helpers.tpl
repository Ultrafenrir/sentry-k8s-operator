{{- define "sentry-kubernetes-operator.image" -}}
{{ printf "%s:%s" .Values.image.repository .Values.image.tag }}
{{- end -}}

{{- define "sentry-kubernetes-operator.fullname" -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "sentry-kubernetes-operator.clusterRoleName" -}}
{{- printf "%s-%s-manager" .Release.Namespace .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "sentry-kubernetes-operator.labels" -}}
app.kubernetes.io/name: sentry-kubernetes-operator
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
{{- end -}}

{{- define "sentry-kubernetes-operator.selectorLabels" -}}
app.kubernetes.io/name: sentry-kubernetes-operator
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "sentry-kubernetes-operator.authorizationArg" -}}
{{- $connectionName := default (include "sentry-kubernetes-operator.fullname" .) .Values.sentryConnection.name -}}
{{- $binding := dict "name" $connectionName "origin" .Values.sentryConnection.spec.url "tokenSecretRef" .Values.sentryConnection.spec.credentials.tokenSecretRef -}}
{{- $defaultGrant := dict "allowedTeams" .Values.authorization.allowedTeams "allowProjectAdoption" .Values.authorization.allowProjectAdoption "credentials" .Values.authorization.credentials -}}
{{- $config := dict "connection" $binding "defaultGrant" $defaultGrant "namespaceGrants" .Values.authorization.namespaceGrants -}}
{{- printf "--authorization-config=%s" ($config | toJson) -}}
{{- end -}}
