{{- define "portal.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "portal.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default .Chart.Name .Values.nameOverride -}}
{{- if contains $name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "portal.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{ include "portal.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{- define "portal.selectorLabels" -}}
app.kubernetes.io/name: {{ include "portal.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "portal.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- default (include "portal.fullname" .) .Values.serviceAccount.name -}}
{{- else -}}
{{- default "default" .Values.serviceAccount.name -}}
{{- end -}}
{{- end -}}

{{- define "portal.image" -}}
{{- if .Values.image.digest -}}
{{- printf "%s@%s" .Values.image.repository .Values.image.digest -}}
{{- else -}}
{{- printf "%s:%s" .Values.image.repository (default .Chart.AppVersion .Values.image.tag) -}}
{{- end -}}
{{- end -}}

{{/* The Secret the pod reads: the one the chart renders, or an existing one. Exactly one of the two. */}}
{{- define "portal.secretName" -}}
{{- if and .Values.secrets.create .Values.secrets.existingSecret -}}
{{- fail "set secrets.create or secrets.existingSecret, not both" -}}
{{- else if .Values.secrets.create -}}
{{- printf "%s-secrets" (include "portal.fullname" .) -}}
{{- else -}}
{{- required "secrets.existingSecret must name a Secret that holds the database URL and keys, or set secrets.create" .Values.secrets.existingSecret -}}
{{- end -}}
{{- end -}}

{{/* The blob store: an endpoint and a bucket together or neither, and keys in the chart's Secret only when it renders one. */}}
{{- define "portal.checkBlobs" -}}
{{- $s3 := .Values.blobs.s3 -}}
{{- if and $s3.endpoint (not $s3.bucket) -}}
{{- fail "blobs.s3.bucket is required with blobs.s3.endpoint" -}}
{{- end -}}
{{- if and $s3.bucket (not $s3.endpoint) -}}
{{- fail "blobs.s3.endpoint is required with blobs.s3.bucket" -}}
{{- end -}}
{{- if and (or $s3.accessKey $s3.secretKey) (not .Values.secrets.create) -}}
{{- fail "blobs.s3.accessKey and blobs.s3.secretKey go into the Secret secrets.create renders: with an existing Secret, put them in it under secrets.keys.blobsAccessKey and blobsSecretKey" -}}
{{- end -}}
{{- end -}}

{{/* The stop rule: a pod told to stop waits for traffic to move, then drains, and the grace period outlasts both. */}}
{{- define "portal.checkStop" -}}
{{- $need := add (int .Values.stop.waitSeconds) (int .Values.stop.drainSeconds) -}}
{{- if le (int .Values.terminationGracePeriodSeconds) $need -}}
{{- fail (printf "terminationGracePeriodSeconds (%d) must be longer than stop.waitSeconds + stop.drainSeconds (%d)" (int .Values.terminationGracePeriodSeconds) $need) -}}
{{- end -}}
{{- end -}}
