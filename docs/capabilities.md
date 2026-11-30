# Capability catalog

This document is the complete human-readable inventory of the operator's public surface. It
answers three separate questions: what the operator manages, which pinned Sentry profile supports
it, and where to copy a validated example. The generated CRDs remain the admission schema and the
[configuration reference](configuration.md) remains the field-by-field source of truth.

## Public resources

| Kind | Scope | Purpose | Successful status |
| --- | --- | --- | --- |
| `SentryConnection` | Cluster | Credentials, organization, compatibility, integration catalogs, adoption policy, and regional ownership. | `Ready=True/ConnectionVerified` |
| `SentryAlertPolicy` | Cluster | Reusable typed destinations and alerts consumed by one or more projects. | `Ready=True/PolicyValid` and `RolloutComplete=True` |
| `SentryProject` | Namespace | Project lifecycle, settings, access, keys, sources, mappings, destinations, and alerts. | `Ready=True/ProjectVerified` |
| `SentryCronMonitor` | Namespace | Sentry Cron Monitor configuration for a project in the same namespace. | `Ready=True/MonitorReady` |
| `SentryUptimeMonitor` | Namespace | Sentry Uptime Monitor request and assertion configuration for a project in the same namespace. | `Ready=True/MonitorReady` |

The Helm chart installs all five CRDs before the controller starts. `SentryConnection` and
`SentryAlertPolicy` are cluster-scoped; the other resources are namespaced.

## Connection capabilities

| Area | Supported configuration |
| --- | --- |
| Installation | Base URL and exact organization slug. |
| Credentials | API token from a named Secret/key; optional private CA bundle from a named Secret/key. |
| Transport | Verified HTTPS by default; explicit `allowInsecureHTTP` or `insecureSkipTLSVerify` development exceptions. |
| Compatibility | Exact alert/API profile: `24.7.1` or `26.10.1`. |
| Slack catalog | Readable workspace alias mapped to the installed Sentry workspace name. |
| PagerDuty catalog | Readable account alias mapped to the installed Sentry account name. |
| Source-code catalog | GitHub or GitHub Enterprise installation alias plus readable repository aliases. |
| Existing projects | `Reject`, read-only `Standby`, or guarded `Adopt`. |
| Regional ownership | Region, `Active` or `Standby` role, and monotonically increasing fencing revision. |

The connection probe distinguishes a missing Secret/key, rejected token, inaccessible or incorrect
organization, invalid URL, rejected certificate, TLS handshake failure, and an unavailable
version-specific API. See the [standalone 24.7.1](examples/sentry-24.7.1/connection.yaml) and
[standalone 26.10.1](examples/sentry-26.10.1/connection.yaml) examples.

## Project capabilities

### Identity and lifecycle

| Capability | Behavior |
| --- | --- |
| Stable identity | Kubernetes name is the Sentry project slug; `displayName` is the mutable UI name. |
| Creation inputs | Primary team is required; SDK platform is an optional create-time hint. |
| Pause | `paused: true` stops remote reconciliation and reports `Ready=False/Paused`. |
| Existing project | Connection policy chooses Reject, Standby, or guarded Adopt. |
| Active/Standby transition | A verified project becomes `ReadOnly` without child mutation; desired edits are deferred with explicit `Unknown/ReadOnly` component conditions and applied after a valid return to Active. |
| Retain | Deleting the CR keeps the project and a minimal reclaim reservation; recreating the same namespace/name resumes management. |
| DeleteProject | Deletes only after protected ownership is verified; an invalid, never-created CR remains deletable. |
| Drift and disappearance | Supported drift is repaired; a missing owned remote object is recreated only when protected evidence makes that safe. |

### Behavior, filters, and privacy

| Block | Managed fields | 24.7.1 | 26.10.1 |
| --- | --- | --- | --- |
| Behavior | Auto-resolve hours, default environment, crash-report limit, JavaScript source fetching, allowed domains. | Yes | Yes |
| Behavior | Release auto-creation. | No | Yes |
| Common inbound filters | Browser extensions, localhost, web crawlers, legacy browsers, IP addresses, releases, and error-message patterns. | Yes | Yes |
| Additional inbound filters | Filtered transactions, hydration errors, chunk-load errors. | Yes | Yes |
| Modern inbound filters | Log-message and Application Metrics patterns. | No | Yes |
| Common PII | Data/default/IP scrubbing, sensitive fields, safe fields, bounded event-dataset advanced rules. | Yes | Yes |
| Modern PII | Logs and Application Metrics datasets and selectors. | No | Yes |

An omitted setting is unmanaged. An explicitly supplied value is continuously verified and
repaired. Lists and maps follow the omitted-versus-empty rules documented in the
[configuration reference](configuration.md#sentryproject).

### Grouping, notification, and security settings

| Area | Managed fields |
| --- | --- |
| Grouping enhancements | Path, module, function, and package matchers; `MarkInApp`, `MarkOutOfApp`, `Include`, and `Exclude` actions; optional negation. |
| Fingerprints | Error type/value, message, logger, level, and stack module/path/package/function matchers; replacement values, optional default fingerprint, and negation. |
| Built-in symbol sources | Microsoft and Mozilla sources. |
| Email alerts | Subject prefix, subject template, minimum digest interval, and maximum digest interval. |
| Project security | Secret-backed security token, token header, and webhook TLS/SSL verification. |

### Project-owned children

| Child | Managed surface |
| --- | --- |
| Team access | Additional team slugs; the primary team cannot be repeated. |
| Issue ownership | Path, URL, module, and tag matchers; team owners; fallthrough; auto-assignment; CODEOWNERS auto-sync. |
| Client Keys | Active state, rate limit, explicit rotation revision, and loader tracing/replay/debug/logs-and-metrics/user-feedback options. |
| Existing Client Key | Select one externally managed active key by name for public DSN publication without taking ownership. |
| DSN output | Exactly one selected key publishes a public DSN into the namespace-local `sentry-dsn` Secret under the project slug. |
| Custom symbol sources | HTTP with optional Secret password, S3 with Secret access/secret keys, or GCS with a Secret private key; layout and casing. |
| Code mappings | Catalog-bound source-code integration/repository, stack root, source root, default branch, and optional CODEOWNERS import. |
| Notification targets | Catalog-bound Slack workspace/channel or PagerDuty account/service. |
| Alerts | The same typed alert model used by `SentryAlertPolicy`, scoped to one project. |

Every owned map supports three distinct states: omitted leaves that component unmanaged, a
non-empty map reconciles the named children, and `{}` removes only children protected as owned by
this resource.

## Alert capabilities

Alerts may be declared directly in a `SentryProject` or in one or more reusable
`SentryAlertPolicy` resources. Policies are applied in declared order; duplicate target or alert
keys fail with `PolicyLocalConflict` before remote mutation.

### Destinations and actions

| Action | Configuration | 24.7.1 | 26.10.1 |
| --- | --- | --- | --- |
| Email | Team or suggested assignees; a team target names a readable team slug. | Team | Team and suggested assignees |
| Slack | Catalog workspace plus channel, referenced as `slack/<channel>`. | Yes | Yes |
| PagerDuty | Catalog account plus service, referenced as `pagerDuty/<service>`; severity can be selected. | Yes | Yes |
| GitHub issue | Catalog installation/repository, labels, and optional assignee. | No | Yes |

The operator configures Sentry delivery rules; it does not install third-party integrations or
prove that Slack, PagerDuty, or GitHub delivered an external notification.

### Issue alerts

| Surface | Supported values |
| --- | --- |
| Trigger matching | `all` or `any`. |
| Common triggers | First seen, regression, event count, user count, and session percentage. |
| Modern triggers | Resolved and escalation. |
| Filters | Age, assignment, category, frequency, event attribute, tag, latest release, and level; the modern profile also supports priority, issue type, and release age. |
| Environment | Optional exact Sentry environment. |
| Throttling and ownership | Description, owner team, enabled state, and throttle minutes. |

### Metric alerts

| Surface | 24.7.1 | 26.10.1 |
| --- | --- | --- |
| Presets | Error count, affected users, throughput, duration, failure rate, and largest contentful paint. | Same plus crash-free sessions/users, logs, and Application Metrics. |
| Detection | Static and percentage change. | Static and change; dynamic only on Sentry SaaS or another target that actually exposes Seer. Official self-hosted Sentry does not include Seer. |
| Application Metrics | Not supported. | Counter, gauge, and distribution terms; optional binary expression; bounded aggregation and unit. |
| Thresholds | Direction, high, optional medium, and optional resolve threshold. | Same. |
| Actions | Status-bound email, Slack, or PagerDuty. | Same. |

See the [24.7.1 policy](examples/sentry-24.7.1/alert-policy.yaml),
[26.10.1 policy](examples/sentry-26.10.1/alert-policy.yaml), and the complete alert field guide in
[configuration.md](configuration.md#sentryalertpolicy).

## Monitor capabilities

### Cron Monitor

Both profiles support:

- an interval schedule or a five-field crontab expression with optional timezone;
- check-in margin and maximum runtime;
- failure and recovery thresholds;
- owner team and enabled state;
- ownership-verified `Delete` or remote-preserving `Retain`.

Applications still send check-ins; the operator manages only monitor configuration. See the
[24.7.1 interval](examples/sentry-24.7.1/cron-monitor.yaml) and
[26.10.1 crontab](examples/sentry-26.10.1/cron-monitor.yaml) examples.

### Uptime Monitor

The `26.10.1` profile supports:

- GET, HEAD, POST, PUT, PATCH, DELETE, or OPTIONS requests to a validated HTTP/HTTPS destination;
- allowed intervals from 60 seconds to one hour and timeouts from one to 60 seconds;
- Secret-backed request headers and optional body;
- trace sampling, response capture, environment, owner team, and failure/recovery thresholds;
- status-code, response-header, and JSONPath assertions combined with logical AND;
- enabled state plus `Delete` or `Retain` lifecycle.

The `24.7.1` profile rejects Uptime configuration with `SpecIncompatible` before mutation. See the
[26.10.1 Uptime example](examples/sentry-26.10.1/uptime-monitor.yaml).

## Version summary

| Feature family | 24.7.1 | 26.10.1 |
| --- | --- | --- |
| Connection, transport, catalogs, adoption, fencing | Yes | Yes |
| Project lifecycle and common project settings | Yes | Yes |
| Access, ownership, keys/DSN, symbol sources, code mappings | Yes | Yes |
| Common issue alerts and static/change metric alerts | Yes | Yes |
| Modern issue resolution/escalation/priority/type | No | Yes |
| Logs and bounded Application Metrics | No | Yes |
| Dynamic detection | No | Conditional: Sentry SaaS or another Seer-enabled target; unavailable on the official self-hosted distribution |
| Modern filters, PII datasets, loader options, release auto-creation | No | Yes |
| Cron Monitor | Yes | Yes |
| Uptime Monitor | No | Yes |

These are pinned compatibility profiles, not inferred support for every release between them.

## Examples and failure recipes

The [versioned example index](examples/README.md) provides one independently copyable file per
public kind, complete all-in-one manifests, required Secret names, application order, and failure
recipes for missing references, Retain/recreate, Adopt, update, and deletion. Every manifest is
decoded into the public Go types and passed through profile-specific validation by `make test`.
