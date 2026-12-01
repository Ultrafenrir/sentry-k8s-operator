# Development runbook

Prerequisites are Go 1.26, Make, Docker, kubectl, Helm, `controller-gen`, and the custom
`golangci-lint` binary built from `.custom-gcl.yml` with `golangci-lint custom`.
Controller tests also need envtest binaries. `make test` uses `KUBEBUILDER_ASSETS`, a local
`.tools/envtest/1.35.0` installation, or `setup-envtest`, in that order.
The Makefile keeps the Go build cache separate for every patch version so switching Go toolchains
cannot reuse incompatible standard-library archives.

```sh
git status --short
make help
make generate manifests
make test
make lint
make verify-helm-lifecycle
make verify-english
git diff --check
```

Generated CRDs come from API markers and are written directly into the Helm chart. All runtime
resources are ordinary Helm templates. Render them with:

```sh
helm template my-sentry-operator charts/sentry-kubernetes-operator \
  --namespace observability \
  --include-crds
```

The repository's versioned examples are under `docs/examples`. `make test` decodes every CR into
the public Go types and runs cross-field plus 24.7.1/26.10.1 compatibility validation. `make
helm-lint` lints and renders both example values files. For a release candidate, also apply each
manifest with `kubectl apply --dry-run=server` against the generated CRDs.

Build the release image with
`make docker-build IMG=ultrafenrir/sentry-k8s-operator:v0.1.0`.

## Local Sentry

The Makefile manages a pinned, version-scoped self-hosted Sentry checkout. `sentry-up` recreates
only that version's local runtime and volumes. The default `errors-only` profile starts the
API-facing core and direct databases. The Sentry 26 `feature-complete` profile additionally starts
the bounded task, Cron, Uptime, and Application Metrics ingestion/subscription services required by
physical acceptance. It also enables Sentry's organization-scoped GitHub issue-form prefetch flag;
this keeps the local non-delivery source-code fixture deterministic while still exercising the
real workflow form.

Run the same workflow for either pinned compatibility target:

```sh
for version in 24.7.1 26.10.1; do
  make verify-sentry-compose SENTRY_VERSION="$version"
  make sentry-up SENTRY_VERSION="$version" SENTRY_SKIP_PULL=true
  make sentry-bootstrap SENTRY_VERSION="$version"
  make sentry-smoke SENTRY_VERSION="$version"
  make sentry-status SENTRY_VERSION="$version"
  make sentry-down SENTRY_VERSION="$version"
done
```

Use `SENTRY_PROFILE=feature-complete` for Sentry 26 Cron/Uptime acceptance. Follow
`docs/acceptance-runbook.md`; in particular, asynchronous Cron deletion is not complete until the
task services process Sentry's `pending_deletion` tombstone.

After the accepted project has published its DSN, ingest three deterministic catalog metrics with
`make sentry-metrics-fixture`. The script streams the DSN directly into the SDK process and prints
only the catalog result. Run `make verify-upgrade` to build the pinned previous controller, upgrade
it in an isolated kind cluster, migrate the breaking alpha `SentryProject` schema while the old
controller is stopped, restart the current controller, and verify guarded remote deletion. The
target restores the caller's kubectl context and deletes its successful temporary cluster.
Run `make verify-helm-lifecycle` separately to prove a brand-new chart install creates all five
CRDs before controller startup and that uninstall/reinstall follows Helm's CRD retention contract.
Override `SENTRY_URL`, `SENTRY_ORGANIZATION`, `SENTRY_COMPATIBILITY`, and `TOKEN_FILE` to run the
same lifecycle against either exact self-hosted compatibility target.
Set `SKIP_IMAGE_BUILD=true` only after tagging an already verified current-source image as
`sentry-kubernetes-operator:helm-lifecycle-current`.
The upgrade verifier accepts the same setting when both
`sentry-kubernetes-operator:upgrade-previous` and
`sentry-kubernetes-operator:upgrade-current` already contain the exact revisions under test.
Run `make verify-resource-matrix` against each supported compatibility target after the chart
lifecycle check. It creates a separate kind cluster and verifies actionable connection, policy,
project, Cron, and Uptime failures; correction; update and disable; controller restart;
Retain/recreate; guarded deletion; public Sentry project counts; and final cleanup. Override
`SENTRY_URL`, `SENTRY_HOST_URL`, `SENTRY_ORGANIZATION`, `SENTRY_TEAM`, `SENTRY_COMPATIBILITY`, and
`TOKEN_FILE` together. A 24.7.1 run requires Uptime to fail before mutation with
`SpecIncompatible`; a 26.10.1 run exercises the complete Uptime lifecycle.

The selected core-service list is version-specific. Sentry 24.7.1 does not define the
`pgbouncer` or `seaweedfs` Compose services that are part of the 26.10.1 core profile.

Bootstrap creates a local organization, team, API user, and non-delivery catalog fixtures. Its
API token is stored under the ignored `.cache/sentry-self-hosted/tokens` directory with mode
`0600`; commands must never print or commit it. Slack acceptance still requires an installed
Slack integration or a test double for Slack's external API. The operator verifies Sentry
configuration, not third-party message delivery.

`sentry-down` removes only the selected stand's containers, network, token, and version-scoped
volumes.

## Kubernetes support matrix

| Kubernetes | Helm render | CRD install | Controller startup | Full reconcile |
| --- | --- | --- | --- | --- |
| 1.16 | CI | best effort | not claimed | not claimed |
| 1.20 | CI, `policy/v1beta1` PDB | best effort | not claimed | not claimed |
| 1.21 | CI, `policy/v1` PDB | best effort | not claimed | not claimed |
| 1.35 | CI | CI | envtest CI | envtest CI |
| 1.36 | CI | CI | envtest CI | envtest CI |

Rendering does not establish runtime compatibility. A Kubernetes release becomes supported for
controller startup or reconciliation only after a continuously running envtest or cluster lane is
added. Remove a release from the claimed matrix when that lane can no longer run.
