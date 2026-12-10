# Project status

The repository is an alpha Sentry operator with five public CRDs: `SentryConnection`,
`SentryProject`, `SentryAlertPolicy`, `SentryCronMonitor`, and `SentryUptimeMonitor`. The controller
supports guarded project create/adopt/retain/delete lifecycles; project behavior, filtering, PII,
grouping, notification, security, access, ownership, symbol, code-mapping, CODEOWNERS, Client Key,
and DSN configuration; reusable and project-local typed alerts; Cron Monitors; and modern Uptime
Monitors. Slack, PagerDuty, GitHub, and GitHub Enterprise references are resolved through readable
connection catalogs. Exact support differences are selected by the `24.7.1` or `26.10.1`
compatibility profile rather than guessed from a Sentry version range.

PagerDuty resolution is deliberately installation-neutral. Administrators install the integration
and add services in Sentry; the connection catalog only names those existing objects. A protected
service identity prevents silent replacement, but the service must remain visible through Sentry's
public integration response. An opaque service catalog fails closed.

The modern alert adapter also supports a bounded Application Metrics selector and one binary
equation without exposing raw Sentry query syntax. Local acceptance ingests counter, gauge, and
distribution fixtures through the official SDK and verifies their catalog visibility. Dynamic
detection probes Seer before mutation and reports a stable unavailable reason on the local stand.
Sentry's official self-hosted distribution does not include Seer, so positive dynamic detection is
a conditional Sentry SaaS capability rather than part of the accepted self-hosted 26.10.1 surface.
Modern issue workflows also support a typed, catalog-bound GitHub or GitHub Enterprise issue
action. The connection owns readable integration and repository aliases; the project and policy
never carry numeric integration IDs.

The bounded Application Metrics model is the final query surface for this release: raw Sentry
queries and arbitrary integration payloads remain intentionally unsupported. Seer workflow actions
remain outside the public API because their create, read-after-write, and deletion contracts are not
stable enough for controller ownership. Source-fetching credentials and organization-wide privacy
baselines are likewise explicit non-goals; adding either requires a separate product decision and a
new compatibility and secret-handling design.

The default chart installs the operator and one connection. Project, policy, and monitor instances
belong to application teams. Metrics use HTTP. The deployment has no admission server, certificate
manager, or network-policy dependency.

The controller also consumes a platform-owned authorization policy rendered by Helm. It binds the
single connection origin and token Secret/key, applies a convenient default team/credential grant
or a replacing namespace-specific grant, and checks all team, adoption, and credential-destination
operations before Secret reads or Sentry mutations. Existing-project adoption is disabled unless
the effective grant opts in and the observed remote identity and attached teams are authorized.
Connection credentials use an uncached reader after authorization; child resources and deletion
paths recheck the current parent-team grant rather than inheriting authority from stale Ready
status. Direct, Standby-promotion, and resumed adoption share the same immediate pre-mutation team
and identity checks.

Compatibility with a Kubernetes or Sentry version must be demonstrated by tests against that
version; the Helm chart does not block installation based on the Kubernetes server version.
Generated CRDs intentionally avoid CEL `x-kubernetes-validations` so older API servers can install
them. The chart renders CRD v1 resources as far back as Kubernetes 1.16, omits pod-level seccomp
fields before 1.19, and selects the appropriate PodDisruptionBudget API around the 1.21 boundary.
Controller runtime behavior is tested by envtest against Kubernetes 1.35 and 1.36; older runtime
compatibility remains best-effort until an envtest or cluster lane demonstrates it. Cross-field
errors are reported by controller reconciliation before any Sentry API call instead of by CEL
admission.

Project, destination, and alert compatibility claims require repeatable end-to-end evidence
against the declared Sentry versions. The operator does not ingest events or deliver third-party
notifications; those are Sentry responsibilities, not additional project components.

The local acceptance workflow covers both pinned alert API families. The recorded outcomes and
explicit external-integration limits are in the
[acceptance evidence report](acceptance-report.md); the reproducible checklist is the
[acceptance runbook](acceptance-runbook.md). Acceptance verifies the remote
project and alert objects through Sentry's API and UI, controller restart reconciliation without
CR changes, credential and Sentry outages, shared DSN Secret preservation, and `Retain` versus
`DeleteProject` lifecycle behavior. Legacy acceptance includes issue, static metric, change metric,
and project-local metric rules; a ready Kubernetes condition alone is not considered sufficient
evidence. The modern acceptance covers every managed project component and all five CRDs, including
create, update, disable, delete, Retain/no-adoption behavior, browser inspection, and repeated
operator restarts.

Sentry's automatically created Error Monitor is outside operator ownership. It is observed in
physical acceptance but is not disabled, modified, or deleted by `SentryProject` or
`SentryAlertPolicy`.

The task-oriented documentation entry point is `docs/README.md`. The complete feature inventory is
`docs/capabilities.md`, and the field guide is `docs/configuration.md`. Together they document
every public block of all five CRDs, typed alert and monitor examples, omitted-versus-empty
ownership semantics, version compatibility, and status troubleshooting. `docs/quickstart.md` uses
the same typed alert API. Deployable examples for both
pinned Sentry profiles live under `docs/examples` as independently copyable per-kind files and
application resource bundles; tests validate every manifest's schema, cross-field rules, and
profile-specific fields so documentation cannot silently drift from the generated CRDs.

CI runs `make lint` and the complete `make test` suite. The test target includes unit tests for
project validation, protected state, destination resolution, alert adapters, and audit state,
plus controller envtest coverage against a local Kubernetes API server.

The automated upgrade lane preserves a previous-release project and protected binding through the
documented breaking alpha object migration, chart/CRD upgrade, a current-controller restart, and
guarded deletion. Binary rollback across the schema break is intentionally unsupported.

The automated resource-matrix lane creates a fresh kind cluster for either exact Sentry profile and
exercises actionable invalid states, correction on the same object, update/disable, restart,
`Retain`/recreate, guarded deletion, public API counts, and cleanup for all five CRDs. It emits a
redacted JSON result and is the reproducible counterpart to the wider manual alert and project-field
coverage recorded in the acceptance report.

Uptime defaults `spec.environment` to `production`. This is required for reliable update and
disable behavior because Sentry 26.10.1 accepts a monitor without an environment but later fails its
own update path while resolving that missing environment. API failures expose a safe operation,
failure kind, and HTTP code in status without copying response bodies.
