#!/bin/sh

set -eu

CLUSTER_NAME=${CLUSTER_NAME:-sko-resource-matrix}
KUBERNETES_IMAGE=${KUBERNETES_IMAGE:-kindest/node:v1.35.0}
SENTRY_URL=${SENTRY_URL:-http://host.docker.internal:26101}
SENTRY_HOST_URL=${SENTRY_HOST_URL:-http://127.0.0.1:26101}
SENTRY_ORGANIZATION=${SENTRY_ORGANIZATION:-sko-live-26-10-1}
SENTRY_TEAM=${SENTRY_TEAM:-sko-live}
SENTRY_COMPATIBILITY=${SENTRY_COMPATIBILITY:-26.10.1}
TOKEN_FILE=${TOKEN_FILE:-.cache/sentry-self-hosted/tokens/26.10.1.token}
SKIP_IMAGE_BUILD=${SKIP_IMAGE_BUILD:-false}
KEEP_MATRIX_CLUSTER=${KEEP_MATRIX_CLUSTER:-false}
MATRIX_ID=${MATRIX_ID:-$(date +%s)}

RELEASE=resource-matrix
OPERATOR_NAMESPACE=resource-matrix-system
APP_NAMESPACE=resource-matrix-fixture
CONNECTION=resource-matrix-sentry
POLICY=resource-matrix-policy
PROJECT=resource-matrix-${MATRIX_ID}
CRON=resource-matrix-cron
UPTIME=resource-matrix-uptime
IMAGE=sentry-kubernetes-operator:resource-matrix-current
CONTEXT=kind-${CLUSTER_NAME}
SUCCESS=false
ORIGINAL_CONTEXT=$(kubectl config current-context 2>/dev/null || true)

case "${MATRIX_ID}" in
	"" | *[!a-z0-9-]*)
		echo "MATRIX_ID must contain only lowercase letters, digits, and hyphens" >&2
		exit 1
		;;
esac
if [ "${#MATRIX_ID}" -gt 47 ]; then
	echo "MATRIX_ID must be at most 47 characters" >&2
	exit 1
fi

cleanup() {
	if [ "${SUCCESS}" = true ] && [ "${KEEP_MATRIX_CLUSTER}" != true ]; then
		kind delete cluster --name "${CLUSTER_NAME}" >/dev/null
	fi
	if [ -n "${ORIGINAL_CONTEXT}" ]; then
		kubectl config use-context "${ORIGINAL_CONTEXT}" >/dev/null 2>&1 || true
	else
		kubectl config unset current-context >/dev/null 2>&1 || true
	fi
}
trap cleanup EXIT INT TERM

for command_name in curl docker helm jq kind kubectl; do
	command -v "${command_name}" >/dev/null 2>&1 || {
		echo "missing required command: ${command_name}" >&2
		exit 1
	}
done

test -s "${TOKEN_FILE}" || {
	echo "missing local Sentry token file: ${TOKEN_FILE}" >&2
	exit 1
}

if kind get clusters | grep -qx "${CLUSTER_NAME}"; then
	echo "kind cluster ${CLUSTER_NAME} already exists; choose another CLUSTER_NAME or remove it" >&2
	exit 1
fi

kube() {
	kubectl --context "${CONTEXT}" "$@"
}

wait_condition() {
	namespace=$1
	resource=$2
	condition=$3
	status=$4
	kube -n "${namespace}" wait --for="condition=${condition}=${status}" "${resource}" --timeout=300s
}

wait_reason() {
	namespace=$1
	resource=$2
	condition=$3
	reason=$4
	message_fragment=$5
	for attempt in $(seq 1 60); do
		object=$(kube -n "${namespace}" get "${resource}" -o json)
		observed=$(printf '%s' "${object}" | jq -r '.status.observedGeneration // 0')
		generation=$(printf '%s' "${object}" | jq -r '.metadata.generation')
		actual_reason=$(printf '%s' "${object}" | jq -r --arg type "${condition}" '.status.conditions[]? | select(.type == $type) | .reason')
		message=$(printf '%s' "${object}" | jq -r --arg type "${condition}" '.status.conditions[]? | select(.type == $type) | .message')
		if [ "${observed}" = "${generation}" ] && [ "${actual_reason}" = "${reason}" ] &&
			printf '%s' "${message}" | grep -Fq "${message_fragment}"; then
			echo "${resource}: ${condition}=False/${reason}; actionable message verified"
			return 0
		fi
		sleep 2
	done
	echo "${resource}: expected ${condition}=False/${reason} with message containing ${message_fragment}" >&2
	kube -n "${namespace}" get "${resource}" -o json |
		jq '{generation:.metadata.generation, observedGeneration:.status.observedGeneration, conditions:.status.conditions}' >&2
	return 1
}

project_count() {
	token=$(cat "${TOKEN_FILE}")
	curl --fail --silent --show-error \
		-H "Authorization: Bearer ${token}" \
		"${SENTRY_HOST_URL}/api/0/organizations/${SENTRY_ORGANIZATION}/projects/" |
		jq --arg slug "${PROJECT}" '[.[] | select(.slug == $slug)] | length'
}

wait_project_count() {
	expected=$1
	for attempt in $(seq 1 60); do
		if [ "$(project_count)" = "${expected}" ]; then
			echo "public Sentry API: project count=${expected}"
			return 0
		fi
		sleep 2
	done
	echo "public Sentry API did not reach project count ${expected}" >&2
	return 1
}

if [ "${SKIP_IMAGE_BUILD}" = true ]; then
	docker image inspect "${IMAGE}" >/dev/null
else
	docker build -t "${IMAGE}" .
fi

kind create cluster --name "${CLUSTER_NAME}" --image "${KUBERNETES_IMAGE}" --wait 180s
kind load docker-image --name "${CLUSTER_NAME}" "${IMAGE}"
kube create namespace "${OPERATOR_NAMESPACE}"
kube create namespace "${APP_NAMESPACE}"

helm --kube-context "${CONTEXT}" install "${RELEASE}" charts/sentry-kubernetes-operator \
	--namespace "${OPERATOR_NAMESPACE}" \
	--set image.repository=sentry-kubernetes-operator \
	--set image.tag=resource-matrix-current \
	--set image.pullPolicy=IfNotPresent \
	--set-string sentryConnection.name="${CONNECTION}" \
	--set-string sentryConnection.spec.url="${SENTRY_URL}" \
	--set-string sentryConnection.spec.organization="${SENTRY_ORGANIZATION}" \
	--set-string sentryConnection.spec.credentials.tokenSecretRef.name=matrix-missing-token \
	--set-string sentryConnection.spec.credentials.tokenSecretRef.key=token \
	--set-string sentryConnection.spec.projectManagement.unmanagedProjects=Reject \
	--set-string sentryConnection.spec.compatibility.alerts="${SENTRY_COMPATIBILITY}" \
	--set-string sentryConnection.spec.ownership.region=resource-matrix \
	--set-string sentryConnection.spec.ownership.role=Active \
	--set sentryConnection.spec.ownership.revision=1 \
	--set sentryConnection.spec.transport.allowInsecureHTTP=true \
	--wait --timeout 5m

kube wait --for=condition=Established \
	crd/sentryalertpolicies.sentryconfiguration.io \
	crd/sentryconnections.sentryconfiguration.io \
	crd/sentrycronmonitors.sentryconfiguration.io \
	crd/sentryprojects.sentryconfiguration.io \
	crd/sentryuptimemonitors.sentryconfiguration.io --timeout=120s

cat <<EOF | kube apply -f -
apiVersion: sentryconfiguration.io/v1alpha1
kind: SentryAlertPolicy
metadata:
  name: ${POLICY}
spec:
  sentry: missing-matrix-connection
  alerts:
    first-error:
      enabled: true
      ownerTeam: ${SENTRY_TEAM}
      throttleMinutes: 10
      issue:
        triggerMatch: any
        triggers:
          - type: first-seen
        filterMatch: all
        filters:
          - type: level
            operator: gte
            value: error
      actions:
        - status: triggered
          email:
            target: team
            team: ${SENTRY_TEAM}
---
apiVersion: sentryconfiguration.io/v1alpha1
kind: SentryProject
metadata:
  name: ${PROJECT}
  namespace: ${APP_NAMESPACE}
spec:
  sentry: ${CONNECTION}
  team: matrix-team-does-not-exist
  platform: python
  displayName: Resource Matrix Project
  alertPolicies:
    - ${POLICY}
  settings:
    behavior:
      autoResolveHours: 24
    notifications:
      subjectPrefix: "[Resource Matrix]"
      subjectTemplate: "\$project: \$title"
    security:
      tokenSecretRef:
        name: sentry-project-inputs
        key: security-token
      tokenHeader: X-Resource-Matrix
      verifySSL: true
  lifecycle:
    onDelete: Retain
---
apiVersion: sentryconfiguration.io/v1alpha1
kind: SentryCronMonitor
metadata:
  name: ${CRON}
  namespace: ${APP_NAMESPACE}
spec:
  projectRef: matrix-project-does-not-exist
  interval:
    value: 15
    unit: minute
  enabled: true
  onDelete: Retain
EOF

wait_reason default "sentryconnection/${CONNECTION}" Ready SecretInputInvalid matrix-missing-token
wait_reason default "sentryalertpolicy/${POLICY}" Ready SentryConnectionNotFound missing-matrix-connection
wait_reason "${APP_NAMESPACE}" "sentryproject/${PROJECT}" Ready ConnectionNotReady "${CONNECTION}"
wait_reason "${APP_NAMESPACE}" "sentrycronmonitor/${CRON}" Ready ProjectNotFound matrix-project-does-not-exist

kube -n "${OPERATOR_NAMESPACE}" create secret generic matrix-missing-token \
	--from-file=token="${TOKEN_FILE}"
wait_condition default "sentryconnection/${CONNECTION}" Ready true
kube patch "sentryalertpolicy/${POLICY}" --type=merge \
	-p="{\"spec\":{\"sentry\":\"${CONNECTION}\"}}"
wait_condition default "sentryalertpolicy/${POLICY}" Ready true

kube -n "${APP_NAMESPACE}" create secret generic sentry-project-inputs \
	--from-literal="security-token=matrix-${MATRIX_ID}-$$"
wait_reason "${APP_NAMESPACE}" "sentryproject/${PROJECT}" Ready AlertPolicyInvalid spec.alerts.first-error.ownerTeam
kube -n "${APP_NAMESPACE}" patch "sentryproject/${PROJECT}" --type=merge \
	-p="{\"spec\":{\"grantAccess\":{\"teams\":[\"${SENTRY_TEAM}\"]}}}"
wait_reason "${APP_NAMESPACE}" "sentryproject/${PROJECT}" Ready ProjectTeamNotFoundOrInaccessible matrix-team-does-not-exist
kube -n "${APP_NAMESPACE}" patch "sentryproject/${PROJECT}" --type=merge \
	-p="{\"spec\":{\"team\":\"${SENTRY_TEAM}\"}}"
wait_reason "${APP_NAMESPACE}" "sentryproject/${PROJECT}" Ready SpecInvalid spec.grantAccess.teams
kube -n "${APP_NAMESPACE}" patch "sentryproject/${PROJECT}" --type=merge \
	-p='{"spec":{"grantAccess":null}}'
wait_condition "${APP_NAMESPACE}" "sentryproject/${PROJECT}" Ready true
wait_project_count 1

kube -n "${APP_NAMESPACE}" patch "sentrycronmonitor/${CRON}" --type=merge \
	-p="{\"spec\":{\"projectRef\":\"${PROJECT}\"}}"
wait_condition "${APP_NAMESPACE}" "sentrycronmonitor/${CRON}" Ready true
kube -n "${APP_NAMESPACE}" patch "sentrycronmonitor/${CRON}" --type=merge -p='{"spec":{"enabled":false}}'
wait_condition "${APP_NAMESPACE}" "sentrycronmonitor/${CRON}" Ready true
kube -n "${APP_NAMESPACE}" patch "sentrycronmonitor/${CRON}" --type=merge -p='{"spec":{"enabled":true}}'
wait_condition "${APP_NAMESPACE}" "sentrycronmonitor/${CRON}" Ready true

cat <<EOF | kube apply -f -
apiVersion: sentryconfiguration.io/v1alpha1
kind: SentryUptimeMonitor
metadata:
  name: ${UPTIME}
  namespace: ${APP_NAMESPACE}
spec:
  projectRef: ${PROJECT}
  url: http://uptime-matrix.example.com/
  method: GET
  intervalSeconds: 600
  timeoutMilliseconds: 5000
  ownerTeam: ${SENTRY_TEAM}
  headers:
    - name: X-Resource-Matrix
      valueFrom:
        name: sentry-uptime-inputs
        key: header
  assertions:
    - type: statusCode
      comparison: equals
      value: "200"
  enabled: true
  onDelete: Retain
EOF

if [ "${SENTRY_COMPATIBILITY}" = 24.7.1 ]; then
	wait_reason "${APP_NAMESPACE}" "sentryuptimemonitor/${UPTIME}" Ready SpecIncompatible spec.compatibility.alerts
	kube -n "${APP_NAMESPACE}" delete "sentryuptimemonitor/${UPTIME}" --wait=true --timeout=300s
else
	wait_reason "${APP_NAMESPACE}" "sentryuptimemonitor/${UPTIME}" Ready InputUnavailable sentry-uptime-inputs
	kube -n "${APP_NAMESPACE}" create secret generic sentry-uptime-inputs \
		--from-literal="header=matrix-${MATRIX_ID}-$$"
	wait_condition "${APP_NAMESPACE}" "sentryuptimemonitor/${UPTIME}" Ready true
	kube -n "${APP_NAMESPACE}" patch "sentryuptimemonitor/${UPTIME}" --type=merge -p='{"spec":{"enabled":false}}'
	wait_condition "${APP_NAMESPACE}" "sentryuptimemonitor/${UPTIME}" Ready true
	kube -n "${APP_NAMESPACE}" patch "sentryuptimemonitor/${UPTIME}" --type=merge -p='{"spec":{"enabled":true}}'
	wait_condition "${APP_NAMESPACE}" "sentryuptimemonitor/${UPTIME}" Ready true
	kube -n "${APP_NAMESPACE}" delete "sentryuptimemonitor/${UPTIME}" --wait=true --timeout=300s
	cat <<EOF | kube apply -f -
apiVersion: sentryconfiguration.io/v1alpha1
kind: SentryUptimeMonitor
metadata:
  name: ${UPTIME}
  namespace: ${APP_NAMESPACE}
spec:
  projectRef: ${PROJECT}
  url: http://uptime-matrix.example.com/
  method: GET
  intervalSeconds: 600
  timeoutMilliseconds: 5000
  ownerTeam: ${SENTRY_TEAM}
  enabled: true
  onDelete: Delete
EOF
	wait_condition "${APP_NAMESPACE}" "sentryuptimemonitor/${UPTIME}" Ready true
	kube -n "${APP_NAMESPACE}" delete "sentryuptimemonitor/${UPTIME}" --wait=true --timeout=300s
fi

kube -n "${APP_NAMESPACE}" delete "sentrycronmonitor/${CRON}" --wait=true --timeout=300s
cat <<EOF | kube apply -f -
apiVersion: sentryconfiguration.io/v1alpha1
kind: SentryCronMonitor
metadata:
  name: ${CRON}
  namespace: ${APP_NAMESPACE}
spec:
  projectRef: ${PROJECT}
  crontab:
    expression: "*/20 * * * *"
    timezone: Europe/Nicosia
  enabled: true
  onDelete: Delete
EOF
wait_condition "${APP_NAMESPACE}" "sentrycronmonitor/${CRON}" Ready true
kube -n "${APP_NAMESPACE}" delete "sentrycronmonitor/${CRON}" --wait=true --timeout=300s

kube -n "${OPERATOR_NAMESPACE}" rollout restart "deployment/${RELEASE}-controller"
kube -n "${OPERATOR_NAMESPACE}" rollout status "deployment/${RELEASE}-controller" --timeout=5m
wait_condition "${APP_NAMESPACE}" "sentryproject/${PROJECT}" Ready true
wait_project_count 1

kube -n "${APP_NAMESPACE}" delete "sentryproject/${PROJECT}" --wait=true --timeout=300s
wait_project_count 1
cat <<EOF | kube apply -f -
apiVersion: sentryconfiguration.io/v1alpha1
kind: SentryProject
metadata:
  name: ${PROJECT}
  namespace: ${APP_NAMESPACE}
spec:
  sentry: ${CONNECTION}
  team: ${SENTRY_TEAM}
  platform: python
  displayName: Resource Matrix Project Reclaimed
  alertPolicies:
    - ${POLICY}
  lifecycle:
    onDelete: DeleteProject
EOF
wait_condition "${APP_NAMESPACE}" "sentryproject/${PROJECT}" Ready true
wait_project_count 1
kube -n "${APP_NAMESPACE}" delete "sentryproject/${PROJECT}" --wait=true --timeout=300s
wait_project_count 0

kube delete "sentryalertpolicy/${POLICY}" --wait=true --timeout=300s
kube delete "sentryconnection/${CONNECTION}" --wait=true --timeout=300s

logs=$(kube -n "${OPERATOR_NAMESPACE}" logs "deployment/${RELEASE}-controller" --since=30m)
if printf '%s' "${logs}" | grep -Eiq 'no matches for kind|should be installed before calling Start|CreationOutcomeUnknown|safely blocked|no unverified mutation'; then
	echo "controller logs contain a forbidden generic or missing-CRD diagnostic" >&2
	exit 1
fi
if kube -n "${APP_NAMESPACE}" get sentryprojects,sentrycronmonitors,sentryuptimemonitors -o name | grep -q .; then
	echo "namespaced matrix resources remain after cleanup" >&2
	exit 1
fi

SUCCESS=true
jq -nc \
	--arg sentryCompatibility "${SENTRY_COMPATIBILITY}" \
	--arg cluster "${CLUSTER_NAME}" \
	--arg project "${PROJECT}" \
	'{result:"passed",sentryCompatibility:$sentryCompatibility,cluster:$cluster,project:$project,crds:5,checks:{failureRecovery:true,updateDisable:true,retainRecreate:true,restart:true,guardedDelete:true,publicAPICleanup:true,secretValuesEmitted:false}}'
echo "Resource matrix passed for Sentry ${SENTRY_COMPATIBILITY}: failure, recovery, update, disable, Retain/recreate, restart, and Delete."
