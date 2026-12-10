# Configuration reference

This guide documents the complete public configuration surface of the five CRDs. The generated
CRDs remain the machine-readable source of validation constraints; this document explains how to
choose values and what the operator owns.

## Common rules

| Kind | Scope | Typical owner | Remote deletion control |
| --- | --- | --- | --- |
| `SentryConnection` | Cluster | Platform team | Kubernetes object only; it never deletes the organization. |
| `SentryAlertPolicy` | Cluster | Platform or delegated policy team | Finalizer removes policy-owned rules from consuming projects. |
| `SentryProject` | Namespace | Application team | `spec.lifecycle.onDelete`: `Retain` or `DeleteProject`. |
| `SentryCronMonitor` | Namespace | Application team | `spec.onDelete`: `Retain` or `Delete`. |
| `SentryUptimeMonitor` | Namespace | Application team | `spec.onDelete`: `Retain` or `Delete`. |

The default Helm chart installs the operator, all five CRDs, and one connection. Project, policy,
and monitor instances are applied separately; Kubernetes RBAC decides which teams may create each
cluster-scoped or namespaced kind.
- An omitted optional field is unmanaged. For owned maps and lists, an explicitly empty value
  removes only children previously created and protected by this operator.
- Cross-field and Sentry-version checks run in the controller before external mutation. The CRDs
  intentionally avoid CEL validation so they can be installed on older Kubernetes API servers.
- Public DSNs are written only to the operator-created `sentry-dsn` Secret in the project
  namespace. The key is the `SentryProject` name. Optional symbol-source credentials are read only from the
  pre-created `sentry-project-inputs` Secret. Uptime request values can only be read from the
  pre-created `sentry-uptime-inputs` Secret in the monitor namespace.
- API tokens, secret keys, private DSNs, and protected Sentry identities never belong in a CR or
  status field.

## Platform authorization

Helm values provide the authorization boundary used before Secret reads and Sentry API calls. The
chart derives the only allowed connection name, origin, and token Secret/key from
`sentryConnection`. Application resources cannot select another connection even if a second
`SentryConnection` object exists.

```yaml
authorization:
  # Default grant for namespaces without an explicit override.
  allowedTeams: [payments, payments-platform]
  allowProjectAdoption: false
  credentials:
    - secretName: sentry-uptime-inputs
      key: probe-header
      purposes: [UptimeHeader]
      destinations: [https://checkout.example.com/health]
  namespaceGrants:
    billing:
      # Replaces, rather than extends, the default grant.
      allowedTeams: [billing]
      allowProjectAdoption: false
      credentials: []
```

The effective grant is the exact namespace entry when present; otherwise it is the default grant.
If neither authorizes the operation, reconciliation reports `AuthorizationDenied` without a
remote mutation. Team checks cover the project primary team, `grantAccess`, issue ownership,
alert owner teams, team email actions (including reusable policies), and monitor owner teams.

Credential grants match all four fields exactly. Supported purposes are
`ProjectSecurityToken`, `HTTPSymbolPassword`, `S3SymbolAccessKey`, `S3SymbolSecretKey`,
`GCSSymbolPrivateKey`, `UptimeHeader`, and `UptimeBody`. HTTPS and Uptime destinations are the
declared URL; S3 and GCS destinations use `s3://bucket/prefix` and `gcs://bucket/prefix`;
`ProjectSecurityToken` uses the configured Sentry origin. This preserves credential-backed
features while preventing a CR from selecting another key, purpose, or destination. Cloud object
prefixes are opaque and matched byte-for-byte; `a/../b`, `a//b`, and `b` are distinct destinations.

The current grant is rechecked against the primary team pinned in protected state for monitor child
operations and before any remote deletion. Changing `spec.team` cannot replace that authorization
identity. If a platform change revokes the pinned team while one of its CRs is terminating, the
finalizer remains and reports `AuthorizationDenied`; restoring the grant lets the same deletion
resume. This fail-closed behavior avoids using an old Ready status as continuing authority while
preserving the normal self-service lifecycle for authorized namespaces. A monitor `Retain` release
and deletion of an unverified or external read-only project binding perform only local cleanup, so
they remain available after grant revocation.

## `SentryConnection`

A connection selects one Sentry organization and defines platform-owned credentials, transport,
compatibility, regional fencing, and readable aliases for integrations that already exist in
Sentry. It never creates users, teams, repositories, or integrations.

Token and optional CA Secret values are fetched through a direct API reader only after the
platform-owned connection name, origin, and token Secret/key binding is authorized. The controller
polls a Ready connection every five minutes (and failures every thirty seconds), so credential
rotation remains automatic without a namespace-wide Secret watch.

```yaml
apiVersion: sentryconfiguration.io/v1alpha1
kind: SentryConnection
metadata:
  name: company-sentry
spec:
  url: https://sentry.example.com
  organization: company
  credentials:
    tokenSecretRef:
      name: sentry-api-token
      key: token
    caBundleSecretRef:
      name: sentry-private-ca
      key: ca.crt
  compatibility:
    alerts: 26.10.1
  ownership:
    region: eu-central
    role: Active
    revision: 1
  projectManagement:
    unmanagedProjects: Reject
  integrations:
    slack:
      workspaces:
        - name: company-slack
          sentryName: Company Workspace
    pagerDuty:
      accounts:
        - name: company-pagerduty
          sentryName: Company PagerDuty
    sourceCode:
      installations:
        - name: company-github
          provider: github
          sentryName: Company GitHub
          repositories:
            - name: checkout
              sentryName: company/checkout
```

### Connection fields

| Path | Meaning |
| --- | --- |
| `spec.url` | Sentry base URL. For multi-region SaaS use the organization API's `links.regionUrl` (for example `https://de.sentry.io` for EU), not the global URL. HTTPS is required unless the local-development exception is enabled. |
| `spec.organization` | Exact Sentry organization slug. |
| `spec.credentials.tokenSecretRef` | API token key in a Secret in the operator namespace. |
| `spec.credentials.caBundleSecretRef` | Optional PEM CA bundle key in the operator namespace. |
| `spec.transport.allowInsecureHTTP` | Allows plain HTTP for a trusted local stand only. |
| `spec.transport.insecureSkipTLSVerify` | Disables HTTPS certificate and hostname verification. It cannot be combined with a CA bundle. |
| `spec.compatibility.alerts` | Exact tested Sentry API profile: `24.7.1` or `26.10.1`. |
| `spec.ownership.region` | Stable regional installation name used for fencing. |
| `spec.ownership.role` | `Active` may mutate; `Standby` observes protected ownership and does not steal it. |
| `spec.ownership.revision` | Monotonically increasing platform fencing revision. |
| `spec.projectManagement.unmanagedProjects` | `Reject`, `Standby`, or guarded `Adopt` behavior for an existing project with no recognized ownership marker. |

Integration catalog entries use a stable lowercase local `name` and the exact display name visible
in Sentry as `sentryName`. Source-code providers are `github`, `github_enterprise`, `gitlab`,
`bitbucket`, or `vsts`. Declaring a catalog entry only makes it selectable by projects and policies.
It never installs Slack, PagerDuty, or source-code integrations and never creates PagerDuty
services or routing keys. PagerDuty resolution requires Sentry's public integration response to
expose the selected service table. If that table is absent, including after a restart, the target
fails closed instead of treating a previously pinned identity as proof that the service still
exists.

For a normal single-region installation, omit `ownership`. Use `Reject` unless there is a reviewed
migration requirement for existing Sentry projects. `Adopt` also requires
`allowProjectAdoption: true` in the effective platform grant. Adoption reads the existing remote
identity and attached team list before creating protected ownership state; the requested primary
team must be attached and every attached team must be allowed.

## `SentryAlertPolicy`

A policy is a reusable alert template. Creating the policy does not call Sentry. A project opts in
with the backward-compatible `spec.alertPolicy` or ordered `spec.alertPolicies`, after which policy
alerts and project-local alerts are merged by stable map key. Policy order is durable, but does not
imply override precedence: any duplicate destination or alert key fails closed before Sentry I/O.

```yaml
apiVersion: sentryconfiguration.io/v1alpha1
kind: SentryAlertPolicy
metadata:
  name: backend-alerts
spec:
  sentry: company-sentry
  notificationTargets:
    pagerDuty:
      company-pagerduty:
        - Backend On-call
  alerts:
    new-production-issues:
      enabled: true
      description: New production issue
      ownerTeam: backend
      throttleMinutes: 10
      issue:
        triggerMatch: any
        triggers:
          - type: first-seen
          - type: regression
        filterMatch: all
        filters:
          - type: level
            operator: gte
            value: error
        environment: production
      actions:
        - status: triggered
          email:
            target: team
            team: backend
    error-volume:
      enabled: true
      description: Elevated production errors
      ownerTeam: backend
      throttleMinutes: 30
      metric:
        preset: error-count
        environment: production
        intervalMinutes: 5
        detection:
          static:
            direction: above
            high: 100
            medium: 50
            resolve: 10
      actions:
        - status: high
          destination: pagerDuty/Backend On-call
          pagerDutySeverity: critical
```

### Policy fields

| Path | Meaning |
| --- | --- |
| `spec.sentry` | Name of the connection this policy is valid for. |
| `spec.notificationTargets` | Readable Slack channels and PagerDuty services used by policy actions. |
| `spec.alerts` | Up to 100 alert rules keyed by stable local name. |

`notificationTargets.slack` maps a connection workspace alias to channel names.
`notificationTargets.pagerDuty` maps an account alias to service names. Actions refer to flattened
names such as `slack/backend-alerts` or `pagerDuty/Backend On-call`. A channel or service name must
be unique within its provider in one effective project.

### Common alert fields

| Field | Meaning |
| --- | --- |
| `enabled` | Enables or mutes the managed rule. Defaults to `true`. `false` requires 26.10.1 because the 24.7.1 issue and metric APIs do not expose a reversible disable operation. |
| `issue` / `metric` | Exactly one typed rule kind for new manifests. |
| `actions` | Ordered email or destination actions. |
| `ownerTeam` | Sentry team slug shown as the alert owner. |
| `description` | Human-readable purpose of the rule. |
| `throttleMinutes` | Notification interval. The 24.7.1 issue-alert API requires one of `5`, `10`, `30`, `60`, `180`, `720`, `1440`, `10080`, or `43200`; omission/zero is rejected before Sentry I/O for that profile. |

The older `trigger`, `windowMinutes`, `threshold`, and `notify` fields remain only for compatibility
with existing manifests. New configuration should use typed `issue`, `metric`, and `actions` blocks.

### Issue alerts

`issue.triggerMatch` and `issue.filterMatch` are `all` or `any`. Supported trigger types are:

| Type | Additional fields |
| --- | --- |
| `first-seen`, `regression`, `resolved`, `escalation` | None. |
| `event-count`, `user-count`, `session-percentage` | Positive `windowMinutes` and `threshold`. |

`resolved` and `escalation` require the 26.10.1 profile. The Sentry 24.7.1 rule catalog does not
publish either condition, so the operator rejects them before mutation with the exact alert key
and trigger index.

For the 24.7.1 profile, `event-count` and `user-count` windows are `1`, `5`, `15`, `60`, `1440`,
or `10080` minutes; `session-percentage` windows are `5`, `10`, `30`, or `60` minutes. The adapter
serializes the hour/day/week choices using Sentry's exact `1h`, `1d`, and `1w` values.

Filters have `type`, `operator`, optional `key`, and string `value`. Types are `age`, `assignment`,
`category`, `frequency`, `priority`, `type`, `event-attribute`, `tag`, `latest-release`,
`release-age`, and `level`. The valid operator and value are deliberately type-specific:

| Type | Operator and value |
| --- | --- |
| `age` | `gt`, `gte`, `lt`, or `lte`; `value` is a positive number of minutes. |
| `assignment` | `eq`; `value` is `unassigned`. |
| `category` | `eq`; `value` is a category supported by the selected Sentry profile. |
| `frequency` | `gte`; `value` is a positive occurrence count. |
| `priority` | `gte`; `value` is `high`, `medium`, or `low` (26.10.1 only). |
| `event-attribute`, `tag` | `eq`, `neq`, or `contains`; `key` names the attribute or tag. |
| `latest-release` | `eq`; `value` is `true`. |
| `release-age` | `gt`, `gte`, `lt`, or `lte`; `key` is the environment and `value` is `oldest` or `newest` (26.10.1 only). |
| `level` | `eq`, `gte`, or `lte`; `value` is `fatal`, `error`, `warning`, `info`, `debug`, or `sample`. |
| `type` | `eq`; value support depends on the 26.10.1 issue-type catalog. |

The controller rejects invalid combinations and profile-specific fields before Sentry I/O.

`issue.environment` is optional. On Sentry 24, the environment must already exist in Sentry before
an alert can reference it; environments are normally created by ingested events.

### Metric alerts

Metric presets are `error-count`, `affected-users`, `throughput`, `duration`, `failure-rate`,
`largest-contentful-paint`, and modern-profile `crash-free-sessions`, `crash-free-users`, `logs`,
and `application-metric`. Sentry 24.7.1 does not map its Sessions dataset in the metric-alert
endpoint, so the two crash-free presets are rejected before API mutation for that profile instead
of surfacing Sentry's internal server error.
`intervalMinutes` is the evaluation window and `environment` is optional.

Exactly one detection block is required:

```yaml
detection:
  static:
    direction: above
    high: 100
    medium: 50       # optional
    resolve: 10      # optional
```

```yaml
detection:
  change:
    direction: above
    highPercent: 50
    mediumPercent: 25    # optional
    compareMinutes: 60
    resolvePercent: 5    # optional
```

```yaml
detection:
  dynamic:
    responsiveness: medium
    direction: both
```

Directions are `above` or `below`. Dynamic responsiveness is `high`, `medium`, or `low`; dynamic
direction is `above`, `below`, or `both`. Dynamic detection requires the modern profile and a Sentry
deployment with the required Seer support. Sentry SaaS exposes that service; the
[official self-hosted distribution](https://develop.sentry.dev/self-hosted/#differences-between-self-hosted-and-saas)
does not include Seer. A normal unavailable capability is rejected as
`DynamicDetectionUnavailable` before a workflow or detector is created. A capability endpoint is
not sufficient evidence by itself: acceptance also requires a saved detector with a non-null
anomaly condition group and complete update/deletion lifecycle.

The `application-metric` preset selects one exact catalog metric without accepting Sentry query
syntax:

```yaml
metric:
  preset: application-metric
  applicationMetric:
    left:
      name: checkout.latency
      type: distribution
      unit: millisecond
      aggregation: p95
  intervalMinutes: 5
  detection:
    static:
      direction: above
      high: 500
      resolve: 100
```

Types are `counter`, `gauge`, and `distribution`. Counter metrics support `sum`, `per-second`, and
`per-minute`; gauges support `count`, `sum`, `avg`, `min`, `max`, and the two rate aggregations;
distributions additionally support `p50`, `p75`, `p90`, `p95`, and `p99`. A bounded two-term
equation supplies `operator` (`add`, `subtract`, `multiply`, or `divide`) and `right` with the same
shape as `left`. Nested expressions, raw filters, and arbitrary aggregate strings are not accepted.

### Alert actions

`status` is `triggered`, `high`, `medium`, or `resolved`. A destination action uses
`destination`; PagerDuty may also set `pagerDutySeverity` to `default`, `critical`, `warning`,
`error`, or `info`. An email action is either:

```yaml
email:
  target: suggested-assignees
```

or:

```yaml
email:
  target: team
  team: backend
```

Legacy metric alerts do not support `suggested-assignees`; use a team there.

Modern issue workflows may create a GitHub or GitHub Enterprise issue through a source-code
catalog owned by the referenced `SentryConnection`:

```yaml
actions:
  - status: triggered
    githubIssue:
      integration: company-github
      repository: checkout
      labels:
        - sentry
        - production
      assignee: backend-oncall
```

`integration` and `repository` are the readable aliases declared under
`SentryConnection.spec.integrations.sourceCode`; they are not Sentry numeric IDs. `labels` is
optional and bounded to 20 entries, and `assignee` is optional. This action is available only for
typed `issue` alerts with the `26.10.1` profile. It is deliberately separate from Slack,
PagerDuty, and email delivery, and it is rejected before Sentry I/O for metric alerts, legacy
profiles, unknown aliases, or non-GitHub providers.

The operator persists Sentry's bounded issue-form metadata so the workflow UI exposes Repository,
Assignee, and Labels. A real integration can populate the async choices. The local acceptance
fixture proves the saved values through the workflow API and the visible form fields without
calling GitHub.

## `SentryProject`

The Kubernetes resource name is the stable Sentry project slug. Reconciliation is ensure-style:
the operator creates a missing project and continues with a recognized managed project. An
existing project without recognized ownership follows the referenced connection's
`projectManagement.unmanagedProjects` policy. Application manifests do not select separate create
or use modes.

```yaml
apiVersion: sentryconfiguration.io/v1alpha1
kind: SentryProject
metadata:
  name: checkout
  namespace: payments
spec:
  sentry: company-sentry
  alertPolicy: backend-alerts
  team: payments
  platform: python
  displayName: Checkout API
  lifecycle:
    onDelete: Retain
  grantAccess:
    teams:
      - backend
```

### Project identity and lifecycle

| Path | Meaning |
| --- | --- |
| `spec.sentry` | Connection name. |
| `spec.alertPolicy` | Optional reusable policy name. |
| `spec.alertPolicies` | Optional ordered list of reusable policies. It is mutually exclusive with `alertPolicy`; duplicate effective destination or alert keys fail closed. |
| `spec.team` | Required Sentry team slug used for deterministic creation and project ownership. |
| `spec.platform` | Optional create-time Sentry SDK platform hint. |
| `spec.displayName` | Optional UI name; it does not change the stable slug. The slug is used when this field is omitted. |
| `spec.paused` | Suspends project mutation while preserving protected state. |
| `spec.lifecycle.onDelete` | `Retain` removes operator-owned children and outputs, keeps the project and a minimal reclaim reservation, and allows the same namespace/name to be created again without enabling global adoption. `DeleteProject` guardedly deletes an operator-owned project. |

After a managed `Retain` deletion, the operator keeps one protected manager-claim record containing
only the project identity and ownership metadata; it contains no token, DSN, or Secret payload from
Sentry. The remote project keeps its operator marker but is not reconciled while no CR exists. A
new `SentryProject` with the same namespace, name, connection installation, organization, owner,
and remote identity atomically consumes that reservation and resumes management. A different
namespace/name or a replaced remote project is rejected. This makes delete-and-recreate work with
the safe default `projectManagement.unmanagedProjects: Reject` without turning every unmarked
Sentry project into an adoption candidate.

Connection-wide `ownership.role` and `ownership.revision` determine which operator installation may
mutate. `projectManagement.unmanagedProjects` determines whether an unmarked existing project is
rejected, observed in standby, or explicitly adopted. These platform controls are not duplicated
on each project.

When a verified managed project moves from `Active` to `Standby`, the controller continues to
verify its remote identity and ownership evidence but performs no project or child mutation.
`status.accessMode` becomes `ReadOnly`, `ProjectReady=True/ProjectReadOnly`, and the top-level
condition becomes `Ready=False/ConnectionStandby`. Applicable component conditions become
`Unknown/ReadOnly` rather than reporting false validation failures. Desired edits made during
Standby remain in the CR and are applied to the same protected project after the connection returns
to a valid `Active` configuration. A Standby ownership role must use
`projectManagement.unmanagedProjects: Standby`; pairing Standby with `Adopt` is rejected as
`SpecInvalid` because a standby installation cannot claim an external project.

`grantAccess.teams` belongs on each project, not on the connection. It grants additional teams
access to this project. User membership and team creation remain outside the operator.

### Client keys and DSN output

```yaml
spec:
  clientKeys:
    browser:
      active: true
      rotationRevision: 1
      publishDSN: true
      rateLimit:
        count: 100
        windowSeconds: 60
      loader:
        tracing: true
        replay: true
        logsAndMetrics: true
        userFeedback: true
        debug: false
```

Client-key map keys such as `browser` are arbitrary local aliases, not Sentry key types. Declaring
an entry creates and fully manages a new Sentry Client Key. Increasing `rotationRevision` creates a server-generated
replacement. Removing `rateLimit` disables the owned per-key limit. Loader booleans that are
omitted are unmanaged. `logsAndMetrics` and `userFeedback` require the modern profile.

For the normal single-key project, omit `clientKeys`: Sentry creates its default Client Key and the
operator automatically publishes that key's public DSN. With multiple keys, exactly one managed
entry may set `publishDSN: true`. The operator creates `sentry-dsn` when missing, writes only the
public DSN under the `SentryProject` name, and preserves all other keys and metadata. Removing a
publisher removes only its project key. The Secret is deleted only when it becomes empty and has
the operator-created `sentryconfiguration.io/dsn-output=true` label; an unlabelled or shared Secret
is preserved.

To publish a Client Key that is managed outside the operator:

```yaml
spec:
  existingClientKey:
    name: Default
    publishDSN: true
```

The external key is selected by its exact readable Sentry name. It is never updated, rotated, or
deleted by the operator. External and operator-managed DSN publication are mutually exclusive. If
multiple active keys exist and no source is selected, reconciliation reports
`DSNClientKeyAmbiguous` instead of publishing an arbitrary credential.

### Project behavior and notification defaults

```yaml
settings:
  behavior:
    autoResolveHours: 24
    defaultEnvironment: production
    crashReportLimit: 5
    scrapeJavaScript: true
    allowedDomains:
      - https://app.example.com
      - https://*.example.net:443
    releaseAutoCreation: true
  notifications:
    subjectPrefix: "[Checkout]"
    subjectTemplate: "$project: $title"
    minimumDigestMinutes: 5
    maximumDigestMinutes: 30
  security:
    tokenSecretRef:
      name: sentry-project-inputs
      key: security-token
    tokenHeader: X-Sentry-Security
    verifySSL: true
```

`autoResolveHours: 0` disables auto-resolution. `crashReportLimit` uses `-1` for unlimited, `0` to
disable storage, or a positive limit. An empty `defaultEnvironment` clears the selection without
deleting an environment. `allowedDomains` owns a non-empty origin set; `*` allows every origin.
`releaseAutoCreation` is modern-only.

`security.tokenSecretRef` manages Sentry's project security token without placing its value in the
CR, status, logs, or protected state. The reference must use the namespace-local
`sentry-project-inputs` Secret. Removing the reference stops managing the remote token; rotate the
Secret value to rotate the token. `security.tokenHeader` may be an empty string to restore Sentry's
default header behavior. `security.verifySSL` controls certificate verification for outbound
webhooks and service hooks.

### Inbound filters

```yaml
settings:
  filters:
    browserExtensions: true
    localhost: true
    webCrawlers: true
    filteredTransactions: true
    legacyBrowsers: [ie, safari]
    hydrationErrors: true
    chunkLoadErrors: true
    ipAddresses: [192.0.2.0/24]
    releases: [legacy-*]
    errorMessages: ["*ResizeObserver loop limit exceeded*"]
    logMessages: ["*health-check-noise*"]
    applicationMetrics: ["internal.*"]
```

Legacy browser values are `ie`, `edge`, `safari`, `firefox`, `chrome`, `opera`, `android`, and
`opera_mini`. An explicit empty list disables every managed browser filter. `logMessages` and
`applicationMetrics` are modern-only.

### PII scrubbing

```yaml
settings:
  pii:
    scrubData: true
    scrubDefaults: true
    scrubIPAddresses: true
    sensitiveFields: [customer_token]
    safeFields: [request_id]
    advancedRules:
      - dataset: events
        type: email
        redaction: mask
        applications:
          - root: user
            path: [email]
```

Advanced detector types are `anything`, `creditcard`, `password`, `ip`, `imei`, `email`, `uuid`,
`pemkey`, `url_auth`, `us_ssn`, `userpath`, and `mac`. Redactions are `mask`, `remove`, `hash`, or
`replace`; `replace` may use `replacement`. Selector roots are `message`, `extra`, `request`,
`user`, `contexts`, `tags`, `breadcrumbs`, modern `log-body`, and modern `metric-attribute`.
Datasets are `events`, modern `logs`, or modern `application-metrics`.

### Grouping and symbolication

```yaml
settings:
  grouping:
    enhancements:
      - matcher: module
        pattern: third_party.*
        action: MarkOutOfApp
    fingerprints:
      - matcher: error.type
        pattern: PaymentError
        values: [payment-error]
        includeDefault: true
  symbolication:
    builtinSources: [microsoft, mozilla]
```

Enhancement matchers are `path`, `module`, `function`, or `package`; actions are `MarkInApp`,
`MarkOutOfApp`, `Include`, or `Exclude`. `negate` is optional. Fingerprint matchers are
`error.type`, `error.value`, `message`, `logger`, `level`, `stack.module`, `stack.abs_path`,
`stack.package`, or `stack.function`. Explicit empty rule lists clear the owned Sentry rule text.

Built-in symbol sources are `amd`, `autodesk`, `chromium`, `citrix`, `electron`, `intel`,
`microsoft`, `mozilla`, `nuget`, `nvidia`, `ubuntu`, and `unity`.

Custom `symbolSources` are keyed by local alias and contain exactly one of `http`, `s3`, or `gcs`:

```yaml
symbolSources:
  public-symbols:
    layout:
      type: native
      casing: default
    http:
      url: https://symbols.example.com/
      username: optional-user
      passwordSecretRef:
        name: sentry-project-inputs
        key: symbols-password
```

Layouts are `native`, `symstore`, `symstore_index2`, `ssqp`, `unified`, or `debuginfod`; casing is
`default`, `uppercase`, or `lowercase`. S3 requires `bucket`, AWS `region`, optional `prefix`,
`accessKeySecretRef`, and `secretKeySecretRef`. GCS requires `bucket`, `clientEmail`, optional
`prefix`, and `privateKeySecretRef`. HTTP basic authentication uses `passwordSecretRef`. Every
reference must point into the fixed `sentry-project-inputs` Secret and contains only `name` and
`key`; credential values never enter the custom resource.

### Team ownership and source mappings

```yaml
issueOwnership:
  fallthrough: AllMembers
  autoAssignment: IssueOwner
  codeownersAutoSync: false
  rules:
    - matcher:
        type: path
        pattern: src/checkout/*
      teams: [payments]
    - matcher:
        type: tag
        tagKey: component
        pattern: checkout
      teams: [backend]
codeMappings:
  checkout-source:
    integration: company-github
    repository: checkout
    stackRoot: /app
    sourceRoot: src
    defaultBranch: main
    importCodeowners: false
```

Ownership matcher types are `path`, `module`, `url`, and `tag`. Every referenced team must be the
primary team or appear in `grantAccess`. `fallthrough` is `AllMembers` or `NoOne`;
`autoAssignment` is `IssueOwner`, `SuspectCommits`, or `Disabled`.

Code mappings select aliases from `SentryConnection.spec.integrations.sourceCode`. Enabling
`importCodeowners` also owns the corresponding Sentry CODEOWNERS child. Provider content is
normalized at the Sentry serialization boundary so a conventional final newline does not cause a
false drift loop. Setting the field back to `false` removes only the owned CODEOWNERS child and
keeps the mapping. See the
[complete lifecycle recipe](examples/scenarios.md#codeowners-import-update-disable-and-cleanup).

### Project-local destinations and alerts

`SentryProject.spec.notificationTargets` and `spec.alerts` use exactly the same schema as a policy.
Use them for a project-specific rule; use `SentryAlertPolicy` for shared defaults. Project-local and
policy rule keys must not conflict.

## `SentryCronMonitor`

A Cron Monitor is an independently owned namespaced resource. `projectRef` must name a managed
`SentryProject` in the same namespace. The controller manages configuration; the application still
emits check-ins. Remote IDs and check-in history stay out of status.

```yaml
apiVersion: sentryconfiguration.io/v1alpha1
kind: SentryCronMonitor
metadata:
  name: checkout-settlement
  namespace: payments
spec:
  projectRef: checkout
  displayName: Checkout settlement
  crontab:
    expression: "0 */2 * * *"
    timezone: Europe/Nicosia
  checkInMarginMinutes: 10
  maxRuntimeMinutes: 30
  failureThreshold: 2
  recoveryThreshold: 1
  ownerTeam: payments
  enabled: true
  onDelete: Delete
```

Use `interval` instead of `crontab` for a bounded interval, for example
`interval: {value: 15, unit: minute}`. Units are `minute`, `hour`, `day`, `week`, `month`, and
`year`. A five-field crontab and an IANA timezone are required for the crontab form. Sentry creates
environments from application check-ins, so environment selection is deliberately not claimed as
monitor configuration. Sentry's public monitor API also has no description field.

`onDelete: Delete` verifies the protected remote identity and deletes it. `Retain` leaves the
remote monitor in Sentry and releases only protected operator state.

Sentry 24.7.1 accepts Cron deletion asynchronously: the direct object becomes a
`pending_deletion` tombstone and disappears from active project lists before background deletion
finishes. The operator keeps the finalizer and protected binding, verifies both direct and list
views, retries if the monitor becomes active again, and requires a continuous 30-second deleted
window before reporting `DeletionVerified` and releasing the CR.

## `SentryUptimeMonitor`

Uptime uses the experimental Sentry 26 API and is rejected on the legacy compatibility profile.
The controller runs Sentry's preflight before create or update and verifies the saved object after
each mutation.

```yaml
apiVersion: sentryconfiguration.io/v1alpha1
kind: SentryUptimeMonitor
metadata:
  name: checkout-health
  namespace: payments
spec:
  projectRef: checkout
  displayName: Checkout health
  url: https://checkout.example.com/health
  method: GET
  intervalSeconds: 300
  timeoutMilliseconds: 5000
  failureThreshold: 3
  recoveryThreshold: 1
  environment: production
  ownerTeam: payments
  traceSampling: false
  responseCaptureEnabled: true
  assertions:
    - type: statusCode
      comparison: equals
      value: "200"
  enabled: true
  onDelete: Delete
```

Allowed intervals are 60, 300, 600, 1200, 1800, and 3600 seconds. Assertions are combined with
AND and support `statusCode`, `responseHeader`, and a bounded `jsonPath`, using `equals`,
`notEquals`, `lessThan`, or `greaterThan`. `environment` defaults to `production`; the controller
always sends that explicit value because Sentry 26.10.1 cannot update a monitor that was created
without an environment.

Request header values and a body are never placed in the CR:

```yaml
headers:
  - name: X-Uptime-Probe
    valueFrom:
      name: sentry-uptime-inputs
      key: probe-token
bodyFrom:
  name: sentry-uptime-inputs
  key: request-body
```

Only `sentry-uptime-inputs` is readable. `Authorization`, `Proxy-Authorization`, `Cookie`, and
`Host` headers are rejected to prevent the controller from becoming a general Secret forwarding
primitive. URL userinfo, fragments, localhost names, `.local`/`.internal` names, and literal
private, loopback, link-local, multicast, or unspecified addresses are rejected. Sentry's checker
remains responsible for DNS re-resolution, redirects, and destination enforcement at request time;
the operator never connects to the monitored URL itself.

Sentry 26.10.1 does not render `responseCaptureEnabled` in its edit form. The controller still
round-trips and verifies the field through the public API; physical acceptance verifies every other
field in the browser and this one field through read-after-write API evidence.

Uptime `Delete` uses the same protected-identity and continuous deletion verification contract as
Cron. `Retain` removes only the operator binding and keeps the remote Uptime monitor.

## Compatibility summary

| Feature | `24.7.1` | `26.10.1` |
| --- | --- | --- |
| Project lifecycle, teams, ownership, code mappings, client keys | Yes | Yes |
| Common filters, event PII, grouping, symbols, notification defaults | Yes | Yes |
| Typed issue and static/change metric alerts | Yes | Yes |
| Dynamic metric detection | No | Conditional on a real Seer backend; unavailable on official self-hosted Sentry |
| `logs` metric preset | No | Yes |
| Bounded Application Metrics detector | No | Yes |
| Log/application-metric filters and PII datasets | No | Yes |
| Loader logs/metrics and user feedback | No | Yes |
| Release auto-creation | No | Yes |
| Legacy metric email to suggested assignees | No | Yes |
| Cron Monitor configuration | Yes | Yes |
| Uptime Monitor configuration | No | Yes |

Compatibility is validated before Sentry mutation. A field appearing in the Sentry UI is not a
guarantee that the self-hosted backend enabled the required service.

## Protected state, finalizers, and audit logs

The operator namespace contains bounded protected Secrets for project bindings, slug claims,
monitor bindings, and active mutation journals. These records contain remote identities and
ownership evidence, are not public API, and must be included in the cluster's protected backup.
Do not edit or decode them during normal operation. Successful steady state prunes verified alert
and obsolete revision journals after the protected binding is durable. Planned or submitted
intents are retained until exact read-after-write evidence proves their outcome. Definitively
failed alert intents remain while the resource reports failure; after a later successful
reconciliation verifies all current remote alert state and persists its binding, those settled
records are pruned. Records are never removed merely to reduce a Secret count.

After `DeleteProject` has verified that the remote project is absent, the finalizer removes every
project-scoped operation journal before releasing the CR. If that local cleanup fails, the
finalizer retries cleanup without issuing another remote project delete. `Retain` does not apply
this project-wide cleanup because the remote project still exists and may need bounded recovery
evidence for explicitly managed children.

The operator does not create one audit Secret per event. External mutations emit structured
`mutation-audit` log entries with `component`, `action`, `outcome`, `reason`, `localResource`, and
bounded `revision` fields. They never contain API tokens, Secret values, DSNs, raw response bodies,
or protected remote identities.

Project, policy, and monitor finalizers protect only verified remote ownership and bounded cleanup.
An invalid spec or an unverified create outcome does not make a CR undeletable: the controller
cleans the local binding/claim when it cannot prove a remote mutation, or reports the exact remote
ownership evidence that must be restored. Policy deletion keeps its finalizer until every
policy-owned destination and alert is removed. Modern metric workflows may be shared by multiple
detectors; cleanup verifies live detector relationships rather than trusting Sentry's potentially
stale `workflow.detectorIds` list, and deletes the workflow after its final live detector is gone.

## Status and troubleshooting

Start with the top-level `Ready` condition and compare `metadata.generation` with
`status.observedGeneration`:

```sh
kubectl get sentryconnection company-sentry
kubectl get sentryalertpolicy backend-alerts -o yaml
kubectl -n payments get sentryproject checkout -o yaml
kubectl -n payments get sentrycronmonitor,sentryuptimemonitor
```

`SentryProject` also reports component conditions for the policy, project, DSN, client keys,
settings, access, ownership, destinations, alerts, code mappings, and symbol sources. Child maps in
status contain bounded state and reason values but never external IDs or credentials.

### Ready contract by kind

| Kind | Successful condition | Additional status to inspect |
| --- | --- | --- |
| `SentryConnection` | `Ready=True`, reason `ConnectionVerified` | Observed organization, effective regional role, and observed fencing revision. |
| `SentryAlertPolicy` | `Ready=True`, reason `PolicyValid`; separate `RolloutComplete=True` | `status.rollout` counts desired, ready, failed, and pending consuming projects. |
| `SentryProject` | `Ready=True`, reason `ProjectVerified`; separate `ProjectReady=True` | Component conditions and bounded child maps identify the exact failing setting, target, rule, key, source, or mapping. Intentional read-only operation reports `ProjectReady=True/ProjectReadOnly` plus top-level `Ready=False/ConnectionStandby` or `ProjectStandby`. |
| `SentryCronMonitor` | `Ready=True`, reason `MonitorReady` | `status.externalURL` is set only after verified remote read-back. |
| `SentryUptimeMonitor` | `Ready=True`, reason `MonitorReady` | The same verified read-back contract as Cron; legacy profiles return `SpecIncompatible` before mutation. |

### Public status fields

Status is observed output and must not be copied into desired manifests. All kinds expose
`status.observedGeneration` and `status.conditions`; compare the observed generation with
`metadata.generation` before interpreting a condition.

| Kind | Additional safe status fields |
| --- | --- |
| `SentryConnection` | `serverVersion`, `organization`, bounded `capabilities`, `region`, `effectiveRole`, and `observedRevision`. |
| `SentryAlertPolicy` | `rollout.desiredProjects`, `readyProjects`, `failedProjects`, and `pendingProjects`; no consumer names or protected identities. |
| `SentryProject` | `origin`, `accessMode`, `requestedRole`, `effectiveRole`, safe `projectURL`, `dsnSecret`, readable `dsnClientKey`, and bounded `clientKeys`, `symbolSources`, `codeMappings`, `notificationTargets`, and `alerts` maps. |
| `SentryCronMonitor` | Safe `externalURL` after verified remote read-back. |
| `SentryUptimeMonitor` | Safe `externalURL` after verified remote read-back. |

The project child maps expose local keys plus bounded `state`, `reason`, and safe desired revision
metadata where applicable. They never expose numeric Sentry identities, private or public DSNs,
Secret values, repository identities, or adapter payloads.

Every terminal spec, credential, permission, compatibility, or missing-reference failure sets
`Ready=False` with a stable reason and an actionable message containing the concrete field or
reference. A retryable Sentry outage or an ambiguous submitted mutation remains visible as a
pending/recovery reason and is retried without inventing success. Routine successful reconciles are
compact INFO records; full component maps and controller internals are DEBUG-only.

Expected project states such as an existing unmanaged slug, ownership conflict, Standby, rejected
4xx request, rate limit, or externally deleted protected project emit one concise INFO transition
without a stack trace. Unexpected protected-state corruption, Sentry 5xx responses, transport
failures, timeouts, and incompatible response decoding remain ERROR records with diagnostic stack
context.

Common reasons:

- `CredentialsRejected`: Sentry returned HTTP 401; rotate the referenced token.
- `AlertCredentialsRejected` on `probe-dynamic-detection`: first verify that SaaS `spec.url` is the
  organization's regional `links.regionUrl` and that the token has Alerts Read & Write. The global
  SaaS URL cannot probe a region-local Seer backend even when organization access succeeds.
- `DynamicDetectionUnavailable`: the selected Sentry deployment cannot reach a working Seer
  backend. Configure Seer for that self-hosted installation or use static/change detection. The
  capability probe runs before detector or workflow mutation.
- `OrganizationAccessDenied`: the token authenticated but lacks access to the named organization.
- `OrganizationNotFoundOrInaccessible`: verify the exact organization slug and token visibility.
- `TLSCertificateRejected`, `TLSHandshakeFailed`, or `CABundleInvalid`: correct the URL/port,
  certificate hostname, or the exact referenced CA Secret/key. A malformed PEM is never reported as
  a generic connection failure.
- `AlertPolicyNotFound`, `AlertPolicySentryMismatch`, or `PolicyLocalConflict`: the message names
  the policy/reference and whether to create, remove, or rename it.
- `SentryConnectionNotFound`: the project names the missing cluster-scoped connection from
  `spec.sentry`, preserves its protected remote identity, and resumes automatically after that
  connection is restored.
- `ProjectCreationVerificationPending`: Sentry did not return a verifiable result for
  `create-project`; the operator reads the same unique slug and retries only after verifying that
  it remains absent. This is a recovery state, not permission to issue blind duplicate creates.
- `ExternalDeleted`: a previously protected Sentry project disappeared. The operator does not issue
  a blind replacement POST; status preserves the diagnosis, and deleting the CR releases its
  finalizer after local protected state is cleaned.
- `SpecInvalid` or `SpecIncompatible`: the message includes the exact rejected field path and the
  selected compatibility profile.
- `UptimeAPIUnavailable`: the selected `26.10.1` profile reached a live server whose required
  Uptime API returned HTTP 404. The message names the connection and API operation; verify the URL
  and set `spec.compatibility.alerts` to the actual Sentry profile. Uptime remains unavailable on
  `24.7.1`.
- `SentryUnavailable`: status names the safe API operation, classified failure kind, and HTTP code
  when Sentry returned one; verify Sentry health and the selected compatibility profile before
  retrying. Response bodies and credentials are never copied into status.
- `AlertDestinationUnavailable`, `CodeMappingRepositoryUnavailable`, or a missing-team reason:
  status names the readable local reference; correct the connection catalog, team, or action.
- `AuthorizationChanged`, `OwnershipConflict`, or `ExternalObjectReplaced`: protected ownership no
  longer matches; the operator fails closed instead of adopting or deleting a different object.
- `*RecoveryPending` or `AlertVerificationFailed`: an interrupted mutation is ambiguous and the
  exact remote object must become observable; the operator does not blindly repeat a create.
- `DeletionVerificationPending`: Sentry accepted deletion but the protected object has not yet
  passed the stable absence window. The finalizer remains intentionally.
- `RolloutIncomplete`: at least one consuming project has not applied the policy generation; inspect
  `status.rollout` and the named projects.
- `RolloutBlocked`: the policy itself is not Ready, for example because its specification is
  invalid or `spec.sentry` names a missing connection. Resolve the policy's `Ready=False` reason
  before interpreting consumer rollout counts.

Plain HTTP and skipped TLS verification are development exceptions, not production defaults.
