# Documentation map

Use this page to choose the shortest path to the information you need. The repository separates
installation, runnable examples, the complete field reference, operational recipes, and acceptance
evidence so that an example is not mistaken for the entire supported API.

## Choose by task

| Task | Start here | Continue with |
| --- | --- | --- |
| Install the operator for the first time | [README installation guide](../README.md#install-with-helm) | [Quickstart](quickstart.md) |
| Select a supported Sentry profile | [Compatibility summary](configuration.md#compatibility-summary) | [Versioned examples](examples/README.md#choose-a-sentry-profile) |
| Create a connection | [Connection example](examples/README.md#sentryconnection) | [Connection reference](configuration.md#sentryconnection) |
| Create or adopt a project | [Project example](examples/README.md#sentryproject) | [Lifecycle recipes](examples/scenarios.md#project-lifecycle-and-input-failures) |
| Add reusable or project-local alerts | [Alert examples](examples/README.md#alert-resources) | [Alert reference](configuration.md#sentryalertpolicy) |
| Add Cron or Uptime monitoring | [Monitor examples](examples/README.md#monitor-resources) | [Monitor failure recipes](examples/scenarios.md#monitor-failures-and-recovery) |
| Diagnose a resource that is not ready | [Status and troubleshooting](configuration.md#status-and-troubleshooting) | [Diagnostic commands](examples/scenarios.md#diagnose-any-failed-object) |
| Plan an upgrade | [Upgrade and rollback policy](upgrades.md) | [Current project status](project-status.md) |
| Review recorded release evidence | [Acceptance evidence report](acceptance-report.md) | [Current project status](project-status.md) |
| Reproduce release evidence | [Physical acceptance runbook](acceptance-runbook.md) | [Development runbook](development-runbook.md) |

## Public objects and examples

| Object | Purpose | 24.7.1 | 26.10.1 | Successful status |
| --- | --- | --- | --- | --- |
| `SentryConnection` | Credentials, organization, transport, compatibility, integration catalogs, adoption, and fencing. | [Example](examples/sentry-24.7.1/connection.yaml) | [Example](examples/sentry-26.10.1/connection.yaml) | `Ready=True/ConnectionVerified` |
| `SentryAlertPolicy` | Reusable typed destinations, issue rules, and metric rules. | [Example](examples/sentry-24.7.1/alert-policy.yaml) | [Example](examples/sentry-26.10.1/alert-policy.yaml) | `Ready=True/PolicyValid`; rollout becomes complete after every consumer reports the current revision. |
| `SentryProject` | Project lifecycle and settings plus access, Client Keys, DSN, symbols, ownership, mappings, destinations, and alerts. | [Example](examples/sentry-24.7.1/project.yaml) | [Example](examples/sentry-26.10.1/project.yaml) | `Ready=True/ProjectVerified` |
| `SentryCronMonitor` | Interval or crontab Monitor configuration; applications still emit check-ins. | [Example](examples/sentry-24.7.1/cron-monitor.yaml) | [Example](examples/sentry-26.10.1/cron-monitor.yaml) | `Ready=True/MonitorReady` |
| `SentryUptimeMonitor` | HTTP request, Secret-backed inputs, thresholds, and response assertions. | Unsupported; rejected before mutation. | [Example](examples/sentry-26.10.1/uptime-monitor.yaml) | `Ready=True/MonitorReady` |

The [example index](examples/README.md) explains what every file demonstrates, its dependencies,
and the correct apply order. The [capability catalog](capabilities.md) is the human-readable feature
inventory. The [configuration reference](configuration.md) is the field-by-field source of truth,
and the generated CRDs are the Kubernetes admission schema.

## Feature guides

| Feature family | Guide | Runnable example |
| --- | --- | --- |
| API token, private CA, TLS, HTTP development mode, and organization verification | [Connection fields](configuration.md#connection-fields) | [Connection examples](examples/README.md#sentryconnection) |
| Slack, PagerDuty, and source-code integration catalogs | [Connection reference](configuration.md#sentryconnection) | [Connection examples](examples/README.md#sentryconnection) |
| Project create, guarded adoption, Standby, Retain/recreate, and guarded deletion | [Project identity and lifecycle](configuration.md#project-identity-and-lifecycle) | [Lifecycle scenarios](examples/scenarios.md#project-lifecycle-and-input-failures) |
| Behavior, filtering, PII, grouping, symbolication, email formatting, security token/header, and TLS verification | [Project settings](configuration.md#project-behavior-and-notification-defaults) | [Project examples](examples/README.md#sentryproject) |
| Team access, issue ownership, code mappings, and CODEOWNERS synchronization | [Team ownership and source mappings](configuration.md#team-ownership-and-source-mappings) | [Project examples](examples/README.md#sentryproject) |
| Existing or managed Client Keys, rotation, loader options, and public DSN output | [Client Keys and DSN](configuration.md#client-keys-and-dsn-output) | [Project examples](examples/README.md#sentryproject) |
| Project-local and reusable issue or metric alerts | [Alert reference](configuration.md#sentryalertpolicy) | [Policy and project examples](examples/README.md#alert-resources) |
| Cron schedules and lifecycle | [Cron Monitor reference](configuration.md#sentrycronmonitor) | [Monitor examples](examples/README.md#monitor-resources) |
| Uptime methods, Secret inputs, assertions, and lifecycle | [Uptime Monitor reference](configuration.md#sentryuptimemonitor) | [Monitor examples](examples/README.md#monitor-resources) |
| Conditions, Events, concise logs, finalizers, and protected recovery state | [Status and troubleshooting](configuration.md#status-and-troubleshooting) | [Failure scenarios](examples/scenarios.md) |

## Version support model

`24.7.1` and `26.10.1` are exact compatibility profiles, not prefixes and not inferred version
ranges. Common project, Client Key, access, ownership, code-mapping, symbol-source, issue-alert,
metric-alert, and Cron functionality is available on both profiles. Modern issue workflows, logs,
Application Metrics, modern-only project settings, and Uptime require the `26.10.1` profile.
Dynamic detection additionally requires a target that actually exposes Seer. Sentry's official
self-hosted distribution does not include Seer, so a self-hosted 26.10.1 target reports
`DynamicDetectionUnavailable`; this conditional path is intended for Sentry SaaS or another
deployment with working Seer.

Use the [field-level compatibility table](configuration.md#compatibility-summary) before copying a
field between profiles. A profile mismatch is reported as `SpecIncompatible` before an external
mutation whenever it can be determined locally.

## Maintainer documents

- [Physical acceptance runbook](acceptance-runbook.md) defines the evidence required for a release.
- [Development runbook](development-runbook.md) lists generation, test, lint, Helm, and local Sentry workflows.
- [Project status](project-status.md) records current scope and explicit non-goals.
- [Upgrade guide](upgrades.md) documents alpha schema migration and rollback boundaries.

