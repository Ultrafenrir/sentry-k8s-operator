# Sentry Kubernetes Operator

Sentry configuration as code for Kubernetes.

Sentry Kubernetes Operator provides declarative, GitOps-ready automation for Sentry projects,
alerts, Client Keys, Cron Monitors, and Uptime Monitors. Platform teams configure one shared Sentry
connection; application teams keep their Sentry configuration beside their workloads as Kubernetes
custom resources. The controller continuously verifies remote state, repairs supported drift, and
uses protected ownership evidence before changing or deleting Sentry objects.

The project supports Sentry SaaS-compatible APIs and version-pinned self-hosted Sentry profiles.
It is currently alpha: the API may still change, and a compatibility claim requires repeatable
tests against the named Sentry and Kubernetes versions.

## Start here

| Goal | Document |
| --- | --- |
| Find the right guide for an object or task | [Documentation map](docs/README.md) |
| Install the chart and create the first project | [Quickstart](docs/quickstart.md) |
| Choose the correct Sentry version profile | [Compatibility matrix](docs/configuration.md#compatibility-summary) |
| Copy a versioned application bundle or one object | [Examples for Sentry 24.7.1 and 26.10.1](docs/examples/README.md) |
| See the complete supported feature inventory | [Capability catalog](docs/capabilities.md) |
| Look up every supported field | [Complete CRD configuration reference](docs/configuration.md) |
| Test Retain, adoption, bad references, and recovery | [Lifecycle and failure scenarios](docs/examples/scenarios.md) |
| Understand status, reasons, finalizers, and protected state | [Status and troubleshooting](docs/configuration.md#status-and-troubleshooting) |
| Upgrade from an earlier alpha chart | [Upgrade and rollback policy](docs/upgrades.md) |
| Reproduce the acceptance evidence | [Physical acceptance runbook](docs/acceptance-runbook.md) |
| Review the recorded acceptance results and limits | [Acceptance evidence report](docs/acceptance-report.md) |

## Acceptance-tested targets

The supported product surface has been exercised through Sentry's browser UI and API, Kubernetes
resource status, and controller logs. Acceptance includes create, update, guarded adoption,
retention and deletion, drift verification, and two-replica controller restarts.

| Sentry target | Acceptance coverage |
| --- | --- |
| Sentry SaaS | Tested against the live service on 2026-11-19 in an isolated disposable organization. Project, issue-workflow, Client Key/DSN, Cron, Uptime, adoption, policy cleanup, and lifecycle paths were verified. SaaS API limitations are recorded in the acceptance report. |
| Self-hosted 26.10.1 | Tested with the version-pinned feature-complete profile, including the complete managed resource graph, modern issue and metric workflows, Cron, Uptime, Application Metrics, installed-destination resolution, restart recovery, and lifecycle cleanup. |
| Self-hosted 24.7.1 | Tested with the version-pinned legacy profile, including project configuration, legacy alerts, Client Keys/DSN, access, Cron, adoption, restart recovery, and lifecycle cleanup. Uptime is rejected before mutation because this profile does not support the modern Uptime API. |

These are tested compatibility targets, not a claim that every Sentry release is supported. See
the [acceptance evidence report](docs/acceptance-report.md),
[current project status](docs/project-status.md), and
[acceptance runbook](docs/acceptance-runbook.md) for observed results, known limitations, and the
exact release checklist.

## What it manages

- `SentryConnection` selects one Sentry organization, credentials, compatibility profile,
  integration catalogs, adoption policy, and optional multi-operator fencing.
- `SentryProject` ensures a project exists, then manages selected settings, team access, Client
  Keys, public DSN publication, security token/header and TLS verification, ownership rules, code
  mappings, symbol sources, and project-local alerts.
- `SentryAlertPolicy` defines reusable typed alerts that projects consume without exposing raw
  Sentry queries or provider payloads.
- `SentryCronMonitor` manages Cron Monitor configuration while applications continue to emit
  check-ins.
- `SentryUptimeMonitor` manages bounded Sentry 26 Uptime Monitor configuration.

The default Helm release installs the CRDs, one controller, HTTP metrics, protected controller
state, RBAC, and one `SentryConnection`. Application teams create namespaced project and monitor
resources in their deployment repositories; cluster-scoped policies can be platform-owned or
delegated through Kubernetes RBAC.

### Capability map

This is the public surface at a glance. The [capability catalog](docs/capabilities.md) expands every
row into individual fields, alternatives, version support, ownership semantics, and a direct
example link.

| Resource or component | Managed surface |
| --- | --- |
| `SentryConnection` | Secret-backed API token and private CA; HTTPS validation and explicit development transport exceptions; organization probe; `24.7.1`/`26.10.1` profile; Slack, PagerDuty, GitHub, and GitHub Enterprise catalogs; `Reject`/`Standby`/`Adopt`; optional Active/Standby regional fencing. |
| Project identity and lifecycle | Stable slug, team and SDK platform; create, guarded bind/adopt, pause, drift repair, remote-disappearance recovery, `Retain` and same-resource reclaim, or ownership-verified `DeleteProject`. |
| Project behavior | Auto-resolve, default environment, crash-report limit, JavaScript source fetching, allowed domains, and modern release auto-creation. |
| Inbound filtering and privacy | Browser extensions, localhost, crawlers, filtered transactions, legacy browsers, hydration/chunk-load errors, IP/release/error/log/metric patterns; default/IP scrubbing, sensitive/safe fields, and bounded advanced PII rules. |
| Grouping and symbolication | Stack-trace grouping enhancements, fingerprint rules, Microsoft/Mozilla built-in sources, and managed HTTP/S3/GCS custom symbol sources with Secret-backed credentials. |
| Notifications and security | Email subject prefix/template, digest interval, project security token and header, and webhook TLS/SSL verification. |
| Access and source ownership | Additional project teams, issue ownership and auto-assignment, GitHub/GitHub Enterprise code mappings, optional CODEOWNERS import and synchronization. |
| Client Keys and DSN | Select an existing key or own multiple keys; active state, rotation revision, rate limits, loader options, one public DSN publisher, and shared `sentry-dsn` Secret maintenance. |
| Alert destinations | Catalog-bound Slack channels and PagerDuty services at policy or project scope; missing or changed readable references fail with an actionable status. |
| Typed alerts | Reusable policy alerts or project-local alerts; issue triggers/filters; error, transaction, logs, and bounded Application Metrics; static/change detection plus dynamic detection only when the target exposes Seer; email, Slack, PagerDuty, and GitHub issue actions. |
| `SentryCronMonitor` | Interval or five-field crontab schedule, timezone, check-in margin, maximum runtime, failure/recovery thresholds, owner team, enable/disable, `Delete`, and `Retain`. |
| `SentryUptimeMonitor` | GET/HEAD/POST/PUT/PATCH/DELETE/OPTIONS request, Secret-backed headers/body, interval/timeout, trace sampling, response capture, environment, thresholds, owner team, status/header/JSON assertions, enable/disable, `Delete`, and `Retain`. |

### Version-specific surface

| Surface | Sentry 24.7.1 | Sentry 26.10.1 |
| --- | --- | --- |
| Project lifecycle and common settings | Yes | Yes |
| Legacy-compatible typed issue/static/change metric alerts | Yes | Yes, through the modern detector/workflow API |
| Resolved/escalation workflows, issue priority/type filters | No | Yes |
| Logs and Application Metrics | No | Yes |
| Dynamic detection | No | Sentry SaaS or another target with working Seer; official self-hosted Sentry does not include Seer |
| Cron Monitors | Yes | Yes |
| Uptime Monitors | No; rejected before mutation | Yes |

The full field-by-field matrix is in the
[configuration reference](docs/configuration.md#compatibility-summary). Complete manifests for
both profiles are in [docs/examples](docs/examples/README.md).

## What it does not manage

The operator does not install Sentry, ingest application events or check-ins, deliver Slack or
PagerDuty notifications, create users or teams, install third-party integrations, or accept
arbitrary Sentry query and integration payloads. It never stores API tokens, secret keys, private
DSNs, or protected remote identities in custom resources or public status.

## Project example

The Kubernetes resource name is the Sentry project slug. The operator looks up that slug first: it
creates a missing project and continues managing a project already protected by the same operator.
An existing unmarked project follows the `SentryConnection.spec.projectManagement` policy.

```yaml
apiVersion: sentryconfiguration.io/v1alpha1
kind: SentryProject
metadata:
  name: checkout
  namespace: payments
spec:
  sentry: company-sentry
  team: payments
  platform: python
  displayName: Checkout API
  lifecycle:
    onDelete: Retain
```

`team` is required because deterministic Sentry project creation is team-scoped. `platform` is an
optional create-time SDK hint but is included in the quickstart so newly created projects have
useful onboarding metadata. `displayName` is optional and defaults to the project slug.

With `lifecycle.onDelete: Retain`, deleting this CR removes operator-owned children and outputs but
keeps the Sentry project plus a minimal protected reclaim reservation. Recreating the same
namespace/name resumes management of the same remote project even with the default
`projectManagement.unmanagedProjects: Reject`; a different resource cannot consume the reservation.

Sentry creates one default Client Key for a new project. When it is the only active key, the
operator creates the namespace-local `sentry-dsn` Secret when needed and publishes the public DSN
under the key `checkout`. Advanced users can declare operator-owned Client Keys for independent
rotation, rate limits, or loader settings and mark exactly one with `publishDSN: true`.

## Examples for every CRD

The versioned examples are deployable after replacing the Sentry URL, organization, team, and
optional integration catalog names. The chart values create the connection; the application
bundle creates the policy, project, and supported monitors. Standalone files are available when an
object is managed separately. Use this index instead of searching one large manifest:

| Public kind | Sentry 24.7.1 example | Sentry 26.10.1 example | Full reference |
| --- | --- | --- | --- |
| `SentryConnection` | [Standalone CR](docs/examples/sentry-24.7.1/connection.yaml) / [Helm values](docs/examples/values-24.7.1.yaml) | [Standalone CR](docs/examples/sentry-26.10.1/connection.yaml) / [Helm values](docs/examples/values-26.10.1.yaml) | [Connection](docs/configuration.md#sentryconnection) |
| `SentryAlertPolicy` | [Legacy alerts](docs/examples/sentry-24.7.1/alert-policy.yaml) | [Modern workflows](docs/examples/sentry-26.10.1/alert-policy.yaml) | [Policies and typed alerts](docs/configuration.md#sentryalertpolicy) |
| `SentryProject` | [Legacy-compatible project](docs/examples/sentry-24.7.1/project.yaml) | [Modern project](docs/examples/sentry-26.10.1/project.yaml) | [Projects and child resources](docs/configuration.md#sentryproject) |
| `SentryCronMonitor` | [Interval schedule](docs/examples/sentry-24.7.1/cron-monitor.yaml) | [Crontab schedule](docs/examples/sentry-26.10.1/cron-monitor.yaml) | [Cron Monitor](docs/configuration.md#sentrycronmonitor) |
| `SentryUptimeMonitor` | Unsupported and rejected before mutation | [Request and assertions](docs/examples/sentry-26.10.1/uptime-monitor.yaml) | [Uptime Monitor](docs/configuration.md#sentryuptimemonitor) |

The examples deliberately use every public kind. The 24.7.1 set avoids modern-only fields; the
26.10.1 set demonstrates modern issue/metric alerts, all monitor assertion types, Secret-backed
inputs, project security settings, Client Key/DSN management, ownership rules, symbol sources, and
code mappings. See the complete reference before enabling destructive `DeleteProject` behavior.

### Find an example by feature

Use this table when the Kubernetes kind is known but the configuration block is not. A link to a
versioned file means that the file is a schema-valid representative example, not that every value
is safe to copy unchanged into another organization.

| Feature | 24.7.1 example | 26.10.1 example or recipe |
| --- | --- | --- |
| Token, organization, compatibility, adoption policy, and integration catalogs | [Connection](docs/examples/sentry-24.7.1/connection.yaml) | [Connection](docs/examples/sentry-26.10.1/connection.yaml) |
| Project create, settings, filters, PII, grouping, and notifications | [Project](docs/examples/sentry-24.7.1/project.yaml) | [Project](docs/examples/sentry-26.10.1/project.yaml) |
| Client Keys, rotation, loader options, and public DSN output | [Project](docs/examples/sentry-24.7.1/project.yaml) | [Project](docs/examples/sentry-26.10.1/project.yaml) |
| Team access, issue ownership, symbol sources, and code mappings | [Project](docs/examples/sentry-24.7.1/project.yaml) | [Project](docs/examples/sentry-26.10.1/project.yaml) |
| CODEOWNERS import, update, disable, re-enable, and cleanup | Supported by the same code-mapping schema | [Focused lifecycle recipe](docs/examples/scenarios.md#codeowners-import-update-disable-and-cleanup) |
| Reusable issue and metric alerts | [Legacy policy](docs/examples/sentry-24.7.1/alert-policy.yaml) | [Modern policy](docs/examples/sentry-26.10.1/alert-policy.yaml) |
| Dynamic metric detection with Seer | Unsupported | [SaaS/Seer-enabled lifecycle recipe](docs/examples/scenarios.md#dynamic-detection-on-a-seer-enabled-target) |
| Project-local alert composition | Same schema as a policy | [Project-local log alert](docs/examples/sentry-26.10.1/project.yaml) |
| Slack, PagerDuty, email, and GitHub issue actions | [Email, Slack, and PagerDuty](docs/examples/sentry-24.7.1/alert-policy.yaml) | [Email, Slack, PagerDuty, and GitHub](docs/examples/sentry-26.10.1/alert-policy.yaml) |
| Interval and crontab Cron Monitors | [Interval](docs/examples/sentry-24.7.1/cron-monitor.yaml) | [Crontab and timezone](docs/examples/sentry-26.10.1/cron-monitor.yaml) |
| Uptime request, Secret inputs, and assertions | Unsupported; rejected before mutation | [Uptime Monitor](docs/examples/sentry-26.10.1/uptime-monitor.yaml) |
| Retain/recreate, Adopt, Standby, deletion, and invalid input recovery | [Lifecycle and failure recipes](docs/examples/scenarios.md) | [Lifecycle and failure recipes](docs/examples/scenarios.md) |

For accepted enum values and omitted-versus-empty behavior, use the
[field reference](docs/configuration.md). For proof of what was exercised against live Sentry, use
the [acceptance report](docs/acceptance-report.md); example presence alone is not acceptance
evidence.

### Common workflows and failure examples

| Task | Copyable recipe | Expected Kubernetes-visible result |
| --- | --- | --- |
| Keep a remote project, delete its CR, and reclaim it | [Retain and recreate](docs/examples/scenarios.md#retain-and-recreate-the-same-project) | The same resource resumes management of the retained project. |
| Bind an existing project intentionally | [Adopt an existing project](docs/examples/scenarios.md#adopt-an-existing-project-and-apply-alerts) | `origin: External`, `accessMode: Manage`, then normal child reconciliation. |
| Diagnose a bad token, organization, URL, or TLS setup | [Connection failures](docs/examples/scenarios.md#connection-failures-and-recovery) | `Ready=False` names the credential, organization, network, or TLS cause. |
| Diagnose a missing team, policy, destination, or repository | [Project and policy failures](docs/examples/scenarios.md#project-lifecycle-and-input-failures) | The exact readable reference and field are present in status and Events. |
| Recover after an invalid edit | [Invalid update and recovery](docs/examples/scenarios.md#invalid-update-and-recovery) | Correcting the same CR resumes reconciliation; recreation is unnecessary. |
| Test missing projects, owner teams, and profile mismatches for monitors | [Monitor failures](docs/examples/scenarios.md#monitor-failures-and-recovery) | The monitor remains deletable and reports an actionable reason. |
| Remove only operator-owned child objects | [Explicit child removal](docs/examples/scenarios.md#explicitly-remove-owned-children) | An explicit empty map deletes protected owned children; omission leaves them unmanaged. |

The [example coverage guide](docs/examples/README.md#what-each-example-covers) lists every major
block demonstrated by each file and its dependencies. The [documentation map](docs/README.md)
connects each feature family to its example, reference, status contract, and operational recipe.

## Install with Helm

### Create a Sentry API token

Create a dedicated organization-scoped **Internal Integration** token. Do not use a personal user
token or an owner token with every permission enabled.

In the Sentry organization UI:

1. Open **Settings**, then **Developer Settings** and **Custom Integrations**.
2. Select **Create New Integration**, choose **Internal Integration**, and continue.
3. Name it `sentry-kubernetes-operator`. Leave webhook URLs and webhook events empty because the
   operator polls and reconciles the Sentry API; it does not receive Sentry webhooks.
4. Select one of the permission profiles below, save the integration, and copy the generated token
   from the **Tokens** section.

Sentry SaaS exposes a separate **Alerts** permission row. Select **Read & Write** whenever the
operator manages reusable or project-local alerts; this adds `alerts:read` and `alerts:write`.
The tested self-hosted 26.10.1 Internal Integration UI does not expose that row, so its modern
alert workflow routes use the organization write permission. Do not look for an Alerts checkbox
on a self-hosted form that does not provide one.

| UI permission | Connection probe only | Recommended management | Complete feature set |
| --- | --- | --- | --- |
| Organization | Read | Read & Write | Read & Write |
| Integrations | No Access | No Access | Delete / Admin |
| Project | No Access | Read & Write | Admin |
| Team | No Access | Read | Read |
| Alerts | No Access | Read & Write on SaaS | Read & Write on SaaS |
| Member | No Access | No Access | No Access |
| Event & Issue | No Access | No Access | No Access |
| Release | No Access | No Access | No Access |

Use **Recommended management** when the operator will not delete Sentry projects or code mappings.
Its effective scope set is `org:read`, `org:write`, `team:read`, `project:read`, and
`project:write`; SaaS alert management additionally requires `alerts:read` and `alerts:write`.
Add **Integrations Delete/Admin** (`org:integrations`) whenever code mappings are managed, because
Sentry's public code-mapping DELETE endpoint requires that scope even when the token already has
Project Write. Add **Project Admin** (`project:admin`) only when at least one project uses
`spec.lifecycle.onDelete: DeleteProject`.

The complete SaaS feature set uses `alerts:read`, `alerts:write`, `org:read`, `org:write`,
`org:integrations`, `team:read`, `project:read`, `project:write`, and `project:admin`. If the
Internal Integration form has no separate **Integrations** row, Organization Admin is the only UI
choice that exposes `org:integrations` and unavoidably adds `org:admin`; that is the minimum the UI
can express for the complete code-mapping lifecycle, not permission to enable every Admin choice.
The tested self-hosted form omits the Alerts row, so its effective complete set also omits
`alerts:read` and `alerts:write`. Do not enable Admin on Team, Member, Event & Issue, Release, or
every other row.

Use `spec.lifecycle.onDelete: Retain` for projects and `spec.onDelete: Retain` for monitors when
remote deletion is not intended. The operator does not require member, event, or release access
for its documented resource model.

**Connection probe only** can verify `SentryConnection`, but all mutating resources will fail with
permission-denied status. It is a diagnostic profile, not a usable installation profile.

Sentry may label a write choice as either **Write** or **Read & Write** depending on the version.
The official Sentry references are [API authentication](https://docs.sentry.io/api/auth/),
[permissions and scopes](https://docs.sentry.io/api/permissions/), and
[creating an internal integration token](https://docs.sentry.io/api/guides/create-auth-token/).

Create a values file for the target Sentry organization. This example deploys
`ultrafenrir/sentry-k8s-operator:v0.1.0`:

```yaml
image:
  repository: ultrafenrir/sentry-k8s-operator
  tag: v0.1.0
  pullPolicy: IfNotPresent

sentryConnection:
  name: company-sentry
  spec:
    url: https://sentry.example.com
    organization: company
    credentials:
      tokenSecretRef:
        name: sentry-api-token
        key: token
    compatibility:
      alerts: 26.10.1
    projectManagement:
      unmanagedProjects: Reject

authorization:
  # Default allowlist for namespaces without an explicit override.
  allowedTeams: [payments]
  allowProjectAdoption: false
  credentials: []
  # An entry replaces the default grant for that namespace.
  namespaceGrants: {}

controllerMonitoring:
  enabled: false
```

For multi-region Sentry SaaS, use the organization's regional API URL, not the global
`https://sentry.io` URL. The organization read API exposes it as `links.regionUrl`; the EU service,
for example, reports `https://de.sentry.io`. This matters for region-local capabilities such as
Seer dynamic detection. Self-hosted installations continue to use their own configured base URL.

Create the token Secret in the release namespace without placing the token in shell history, then
install the chart:

```sh
export OPERATOR_NAMESPACE=observability

kubectl create namespace "$OPERATOR_NAMESPACE" --dry-run=client -o yaml | kubectl apply -f -

read -r -s SENTRY_OPERATOR_TOKEN
echo
printf '%s' "$SENTRY_OPERATOR_TOKEN" | \
  kubectl -n "$OPERATOR_NAMESPACE" create secret generic sentry-api-token \
    --from-file=token=/dev/stdin \
    --dry-run=client \
    -o yaml | kubectl apply --server-side --field-manager=sentry-operator-token-setup -f -
unset SENTRY_OPERATOR_TOKEN

helm upgrade --install sentry-operator ./charts/sentry-kubernetes-operator \
  --namespace "$OPERATOR_NAMESPACE" \
  --create-namespace \
  -f values-production.yaml
```

Use server-side apply for the token Secret. Client-side `kubectl apply` writes the complete
base64-encoded Secret manifest into the `kubectl.kubernetes.io/last-applied-configuration`
annotation, creating an unnecessary second copy of the credential.

Verify the clean installation before applying application resources:

```sh
kubectl wait --for=condition=Established --timeout=60s \
  crd/sentryconnections.sentryconfiguration.io \
  crd/sentryprojects.sentryconfiguration.io \
  crd/sentryalertpolicies.sentryconfiguration.io \
  crd/sentrycronmonitors.sentryconfiguration.io \
  crd/sentryuptimemonitors.sentryconfiguration.io

kubectl wait --for=condition=Ready --timeout=120s \
  sentryconnection/company-sentry
kubectl get sentryconnection company-sentry -o yaml
```

The first command must report all five CRDs as established. The second succeeds only after the
token, TLS connection, and exact organization slug have been verified against Sentry. If it times
out, the `Ready=False` reason and message identify whether the failing input is the Secret/key,
token authorization, organization slug, URL, private CA, or TLS handshake; see
[status and troubleshooting](docs/configuration.md#status-and-troubleshooting).

Helm installs CRDs from the chart's `crds/` directory before starting the controller. Helm keeps
those CRDs during uninstall so custom resources are not silently destroyed; a later reinstall
reuses them. Apply the versioned CRDs before a chart upgrade as described in the
[upgrade guide](docs/upgrades.md).

The controller automatically creates one fixed `sentry-dsn` Secret in each application namespace
that needs DSN publication. It patches only the key named after each `SentryProject`. Removing a
publisher removes only that key; the Secret itself is deleted only when it is empty and carries the
operator-created `sentryconfiguration.io/dsn-output=true` label. An unlabelled or shared Secret is
preserved. Existing Secret get/update/delete access is restricted to the exact `sentry-dsn` name.
Kubernetes cannot constrain Secret `create` authorization by `resourceNames`, so the ClusterRole
contains a create-only Secret rule; controller code fixes the created name to `sentry-dsn`. The
operator has no application-namespace Secret list/watch permission and cannot delete a differently
named Secret. Connection credentials are read directly only after the connection binding is
authorized and are polled for rotation; they are never loaded into a shared Secret informer cache.
Optional project inputs and Uptime request values use the separately pre-created, read-only
`sentry-project-inputs` and `sentry-uptime-inputs` Secrets. Reading a key also requires an exact
platform-owned `authorization.credentials` grant for its purpose and destination.

The chart binds the generated connection name, Sentry origin, and token Secret/key into the
controller's immutable authorization policy. `authorization.allowedTeams` is a convenient default
for all namespaces. A matching `authorization.namespaceGrants.<namespace>` entry replaces that
default with a stricter namespace-specific team, credential, and adoption grant. With neither a
usable default nor an override, namespaced reconciliation fails closed with
`Ready=False/AuthorizationDenied` before any Sentry request.

Protected controller Secrets are bounded recovery state, not an audit history. Successful alert
operations are removed after the project binding is durable; leader-only startup maintenance
removes verified orphan journals left by an older controller, while `Planned`, `Submitted`, and
`Failed` intents are retained for safe recovery. External mutations are recorded as redacted
structured `mutation-audit` logs instead of one Secret per event.

## Ownership and adoption

`SentryConnection.spec.ownership` coordinates multiple operator installations. `Active` may
mutate, `Standby` observes without taking ownership, and a monotonically increasing `revision`
fences stale writers. `spec.projectManagement.unmanagedProjects` independently controls what an
active installation does when the requested slug already exists without recognized ownership:
`Reject`, `Standby`, or guarded `Adopt`.

`Adopt` additionally requires `authorization.allowProjectAdoption: true` in the effective grant.
Before writing ownership evidence, the operator reads the existing project's remote identity and
attached teams, requires the requested primary team to be attached, and rejects any attached team
outside the effective allowlist. The same checks run for direct adoption, promotion from an
external Standby binding, and every pre-mutation recovery attempt.

A managed project on a Standby connection reports `accessMode: ReadOnly` and
`Ready=False/ConnectionStandby`; applicable component conditions report `Unknown/ReadOnly` instead
of false validation errors. The operator verifies identity but defers all desired mutations until
the connection returns to Active. See the [Active/Standby recipe](docs/examples/scenarios.md#active-to-standby-and-back).

## Documentation

- [Documentation map by task, object, and feature](docs/README.md)
- [Quickstart](docs/quickstart.md)
- [Complete CRD configuration reference](docs/configuration.md)
- [Complete capability and compatibility catalog](docs/capabilities.md)
- [Versioned examples for every CRD](docs/examples/README.md)
- [Physical acceptance runbook](docs/acceptance-runbook.md)
- [Upgrade and rollback policy](docs/upgrades.md)
- [Development runbook](docs/development-runbook.md)
- [Current project status](docs/project-status.md)

## Development

```sh
make help
make generate manifests
make test
make lint
make verify-english
git diff --check
```
