#!/bin/sh

set -eu

CLUSTER_NAME=${CLUSTER_NAME:-sko-helm-lifecycle}
KUBERNETES_IMAGE=${KUBERNETES_IMAGE:-kindest/node:v1.35.0}
SENTRY_URL=${SENTRY_URL:-http://host.docker.internal:26101}
SENTRY_ORGANIZATION=${SENTRY_ORGANIZATION:-sko-live-26-10-1}
SENTRY_COMPATIBILITY=${SENTRY_COMPATIBILITY:-26.10.1}
TOKEN_FILE=${TOKEN_FILE:-.cache/sentry-self-hosted/tokens/26.10.1.token}
KEEP_LIFECYCLE_CLUSTER=${KEEP_LIFECYCLE_CLUSTER:-false}
SKIP_IMAGE_BUILD=${SKIP_IMAGE_BUILD:-false}

RELEASE=helm-lifecycle
OPERATOR_NAMESPACE=helm-lifecycle-system
CONNECTION=helm-lifecycle-sentry
IMAGE=sentry-kubernetes-operator:helm-lifecycle-current
CONTEXT=kind-${CLUSTER_NAME}
SUCCESS=false
ORIGINAL_CONTEXT=$(kubectl config current-context 2>/dev/null || true)

cleanup() {
	if [ "${SUCCESS}" = true ] && [ "${KEEP_LIFECYCLE_CLUSTER}" != true ]; then
		kind delete cluster --name "${CLUSTER_NAME}" >/dev/null
	fi
	if [ -n "${ORIGINAL_CONTEXT}" ]; then
		kubectl config use-context "${ORIGINAL_CONTEXT}" >/dev/null 2>&1 || true
	else
		kubectl config unset current-context >/dev/null 2>&1 || true
	fi
}
trap cleanup EXIT INT TERM

for command_name in docker helm kind kubectl; do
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

install_release() {
	helm --kube-context "${CONTEXT}" install "${RELEASE}" charts/sentry-kubernetes-operator \
		--namespace "${OPERATOR_NAMESPACE}" \
		--set image.repository=sentry-kubernetes-operator \
		--set image.tag=helm-lifecycle-current \
		--set image.pullPolicy=IfNotPresent \
		--set sentryConnection.name="${CONNECTION}" \
		--set-string sentryConnection.spec.url="${SENTRY_URL}" \
		--set-string sentryConnection.spec.organization="${SENTRY_ORGANIZATION}" \
		--set-string sentryConnection.spec.credentials.tokenSecretRef.name=sentry-api-token \
		--set-string sentryConnection.spec.credentials.tokenSecretRef.key=token \
		--set-string sentryConnection.spec.projectManagement.unmanagedProjects=Reject \
		--set-string sentryConnection.spec.compatibility.alerts="${SENTRY_COMPATIBILITY}" \
		--set sentryConnection.spec.transport.allowInsecureHTTP=true \
		--wait --timeout 5m
}

assert_install() {
	stage=$1
	kubectl --context "${CONTEXT}" wait --for=condition=Established \
		crd/sentryalertpolicies.sentryconfiguration.io \
		crd/sentryconnections.sentryconfiguration.io \
		crd/sentrycronmonitors.sentryconfiguration.io \
		crd/sentryprojects.sentryconfiguration.io \
		crd/sentryuptimemonitors.sentryconfiguration.io \
		--timeout=120s
	kubectl --context "${CONTEXT}" wait --for=condition=Ready \
		"sentryconnection/${CONNECTION}" --timeout=300s
	crd_count=$(kubectl --context "${CONTEXT}" get crd -o name |
		grep -c 'sentryconfiguration.io')
	if [ "${crd_count}" != 5 ]; then
		echo "${stage}: expected five CRDs, got ${crd_count}" >&2
		exit 1
	fi
	if kubectl --context "${CONTEXT}" -n "${OPERATOR_NAMESPACE}" logs \
		"deployment/${RELEASE}-controller" |
		grep -Eq 'no matches for kind|should be installed before calling Start'; then
		echo "${stage}: controller started without an installed CRD" >&2
		exit 1
	fi
	echo "${stage}: CRDs=5; connection=Ready; controller log has no missing-kind error"
}

if [ "${SKIP_IMAGE_BUILD}" = true ]; then
	docker image inspect "${IMAGE}" >/dev/null
else
	docker build -t "${IMAGE}" .
fi
kind create cluster --name "${CLUSTER_NAME}" --image "${KUBERNETES_IMAGE}" --wait 180s
kind load docker-image --name "${CLUSTER_NAME}" "${IMAGE}"
kubectl --context "${CONTEXT}" create namespace "${OPERATOR_NAMESPACE}"
kubectl --context "${CONTEXT}" -n "${OPERATOR_NAMESPACE}" create secret generic sentry-api-token \
	--from-file=token="${TOKEN_FILE}"

install_release
assert_install fresh-install

helm --kube-context "${CONTEXT}" uninstall "${RELEASE}" \
	--namespace "${OPERATOR_NAMESPACE}" --wait --timeout 3m
if kubectl --context "${CONTEXT}" get sentryconnection "${CONNECTION}" >/dev/null 2>&1 ||
	kubectl --context "${CONTEXT}" -n "${OPERATOR_NAMESPACE}" get \
		"deployment/${RELEASE}-controller" >/dev/null 2>&1; then
	echo "uninstall left a release-owned resource" >&2
	exit 1
fi
crd_count=$(kubectl --context "${CONTEXT}" get crd -o name | grep -c 'sentryconfiguration.io')
if [ "${crd_count}" != 5 ]; then
	echo "uninstall removed Helm-managed CRDs unexpectedly" >&2
	exit 1
fi
echo "uninstall: release resources absent; five Helm CRDs intentionally remain"

install_release
assert_install reinstall
helm --kube-context "${CONTEXT}" uninstall "${RELEASE}" \
	--namespace "${OPERATOR_NAMESPACE}" --wait --timeout 3m

SUCCESS=true
echo "Fresh Helm install, uninstall, and reinstall passed."
