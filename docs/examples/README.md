# Versioned examples

These examples cover all five public CRDs without placing credentials or protected state in Git.
Choose one Sentry profile; do not combine fields from both profiles unless the
[capability catalog](../capabilities.md) marks them as common.

## Choose a Sentry profile

Use the exact value accepted by the CRD:

| Profile | Use it for | Do not expect |
| --- | --- | --- |
| `24.7.1` | Common project settings and children, legacy issue and metric alerts, Client Keys/DSN, Cron Monitors, adoption, Retain, and deletion. | Modern issue workflow features, logs, Application Metrics, dynamic detection, modern-only project settings, or Uptime. |
| `26.10.1` | The common surface plus modern issue workflows, logs, Application Metrics, modern project settings, Uptime, and conditional dynamic detection on a target with Seer. | Seer on official self-hosted Sentry, or automatic installation of third-party notification/source-code integrations. |

These are pinned compatibility profiles. The current API accepts only the version values shown in
the table. Do not infer support for an untested release between the two profiles.

Sentry's official self-hosted distribution does not include Seer. Consequently, copying a dynamic
detection block to self-hosted 26.10.1 produces `DynamicDetectionUnavailable` rather than a Ready
alert. The versioned 26.10.1 examples use physically accepted static/change detection; dynamic
detection remains conditional on a Sentry SaaS or otherwise Seer-enabled target.

## Coverage index

| Public kind | 24.7.1 | 26.10.1 | Configuration reference |
| --- | --- | --- | --- |
| `SentryConnection` | [CR](sentry-24.7.1/connection.yaml) / [Helm values](values-24.7.1.yaml) | [CR](sentry-26.10.1/connection.yaml) / [Helm values](values-26.10.1.yaml) | [Credentials, TLS, catalogs, adoption, and fencing](../configuration.md#sentryconnection) |
| `SentryAlertPolicy` | [Issue and static metric rules](sentry-24.7.1/alert-policy.yaml) | [Issue workflows and Application Metrics](sentry-26.10.1/alert-policy.yaml) | [Policies, rule types, and actions](../configuration.md#sentryalertpolicy) |
| `SentryProject` | [Common project surface](sentry-24.7.1/project.yaml) | [Common and modern-only surface](sentry-26.10.1/project.yaml) | [Lifecycle, settings, keys, symbols, ownership, mappings, and alerts](../configuration.md#sentryproject) |
| `SentryCronMonitor` | [Interval schedule](sentry-24.7.1/cron-monitor.yaml) | [Crontab schedule](sentry-26.10.1/cron-monitor.yaml) | [Cron Monitor](../configuration.md#sentrycronmonitor) |
| `SentryUptimeMonitor` | Not supported; `SpecIncompatible` before mutation | [Request, Secret inputs, and every assertion type](sentry-26.10.1/uptime-monitor.yaml) | [Uptime Monitor](../configuration.md#sentryuptimemonitor) |

Each object link is independently copyable. The combined manifests are application resource
bundles for use after Helm has created the matching connection:

- [24.7.1 application bundle](manifests/sentry-24.7.1.yaml);
- [26.10.1 application bundle](manifests/sentry-26.10.1.yaml).

The bundles intentionally do not contain `SentryConnection`: the matching Helm values create it.
The standalone connection files demonstrate the CR when a platform team manages it independently.
Together the standalone files show every public kind and every major configuration block, with
representative values for bounded enums. Repository tests decode every standalone and combined
manifest into the public types and run controller cross-field and profile compatibility
validation. The [complete reference](../configuration.md) lists every field and accepted enum.

## What each example covers

### `SentryConnection`

The [24.7.1 connection](sentry-24.7.1/connection.yaml) and
[26.10.1 connection](sentry-26.10.1/connection.yaml) show Secret-backed credentials, the exact
organization and compatibility profile, unmanaged-project behavior, and readable Slack,
PagerDuty, and source-code catalogs. The matching
[24.7.1 Helm values](values-24.7.1.yaml) and [26.10.1 Helm values](values-26.10.1.yaml) show the
normal chart-managed path. Private CA, development HTTP, TLS verification exceptions, and regional
Active/Standby fencing are documented in the
[connection field reference](../configuration.md#connection-fields) because they are
environment-specific alternatives, not defaults to copy blindly.

### Alert resources

The [24.7.1 policy](sentry-24.7.1/alert-policy.yaml) demonstrates issue triggers and filters,
static metric detection, owner teams, throttling, email, Slack, and PagerDuty. The
[26.10.1 policy](sentry-26.10.1/alert-policy.yaml) adds resolved workflow actions, modern issue
filters, GitHub issue creation, and a bounded Application Metrics rule. Project-local alerts use
the same schema; the [26.10.1 project](sentry-26.10.1/project.yaml) includes one to demonstrate
policy and local composition.

The examples use representative rules rather than every allowed trigger, filter, dataset,
aggregation, and detection combination. The [alert capability tables](../capabilities.md#alert-capabilities)
and [field reference](../configuration.md#sentryalertpolicy) enumerate the complete supported
surface and version restrictions.

The focused [dynamic detection recipe](scenarios.md#dynamic-detection-on-a-seer-enabled-target)
is intentionally separate from the self-hosted 26.10.1 policy. It is for Sentry SaaS or another
target with a real Seer backend and includes the required positive lifecycle checks.

### `SentryProject`

Both project files cover identity, `Retain`, additional team access, behavior, inbound filters,
PII, grouping, built-in and custom symbol sources, Client Keys, public DSN output, issue ownership,
and code mappings. The [26.10.1 project](sentry-26.10.1/project.yaml) additionally shows release
auto-creation, log and Application Metrics filters, modern loader options, email subject prefix and
template, digest bounds, a Secret-backed security token, token header, webhook TLS/SSL
verification, and a project-local alert.

The examples intentionally use `Retain`. Adoption, Standby, `DeleteProject`, same-resource reclaim,
invalid updates, missing references, and explicit owned-child deletion are separate operational
recipes in [lifecycle and failure scenarios](scenarios.md).

Set `codeMappings.<name>.importCodeowners: true` only after the selected GitHub or GitHub
Enterprise installation can read the repository's `CODEOWNERS` file. The focused
[CODEOWNERS lifecycle recipe](scenarios.md#codeowners-import-update-disable-and-cleanup) covers
create, provider-file update, disable, re-enable, failure diagnosis, and finalizer cleanup. The
main project examples leave import disabled so they remain usable with repositories that do not
have a `CODEOWNERS` file.

### Monitor resources

The [24.7.1 Cron example](sentry-24.7.1/cron-monitor.yaml) uses an interval; the
[26.10.1 Cron example](sentry-26.10.1/cron-monitor.yaml) uses a five-field crontab with timezone.
Both demonstrate owner team, thresholds, enablement, and lifecycle. The
[26.10.1 Uptime example](sentry-26.10.1/uptime-monitor.yaml) demonstrates a non-GET request,
Secret-backed headers and body, trace sampling, response capture, environment, thresholds, owner
team, and every assertion family. Uptime is rejected as `SpecIncompatible` on `24.7.1`.

## Install the connection

Create `sentry-api-token` in the Helm release namespace, then install the chart with the matching
values file:

```sh
helm upgrade --install sentry-operator ./charts/sentry-kubernetes-operator \
  --namespace observability \
  --create-namespace \
  -f docs/examples/values-26.10.1.yaml
```

- `values-24.7.1.yaml` selects the legacy-compatible alert API.
- `values-26.10.1.yaml` selects modern detector/workflow APIs and Uptime.

Replace the example URL, organization, team, installed integration names, and repository names.
Catalog entries select objects that already exist in Sentry; the operator does not install an
integration or import a repository.

## Apply application resources

Create the namespace and any referenced input Secrets through the normal Secret-management
system. The example manifests intentionally contain only Secret names and keys:

- `sentry-project-inputs`: `security-token` and `symbols-password` where referenced;
- `sentry-uptime-inputs`: `probe-header` and `request-body` for the 26.10.1 Uptime example.

Then either apply the application resource bundle:

```sh
kubectl apply -f docs/examples/manifests/sentry-26.10.1.yaml
```

or apply standalone objects in dependency order:

```sh
kubectl apply -f docs/examples/sentry-26.10.1/connection.yaml
kubectl apply -f docs/examples/sentry-26.10.1/alert-policy.yaml
kubectl apply -f docs/examples/sentry-26.10.1/project.yaml
kubectl apply -f docs/examples/sentry-26.10.1/cron-monitor.yaml
kubectl apply -f docs/examples/sentry-26.10.1/uptime-monitor.yaml
```

Do not apply both the standalone files and the combined manifest: they declare the same example
objects. A connection rendered by Helm also has the same purpose as the standalone connection CR;
choose one installation path.

The 24.7.1 bundle contains `SentryAlertPolicy`, `SentryProject`, and `SentryCronMonitor`. The
26.10.1 manifest adds modern alert types and `SentryUptimeMonitor`. Every project uses `Retain` so
deleting an example CR cannot delete the Sentry project; remove remote examples according to the
organization's normal cleanup process.

These examples are schema-validated by the repository test suite. Successful admission does not
prove that the example integration, repository, team, URL, or metric exists in a particular Sentry
organization; reconciliation reports the exact missing reference in resource status.

## Lifecycle and failure recipes

The examples default to `Retain` so an accidental CR deletion cannot delete a Sentry project or
monitor. Use the following focused sections before changing lifecycle or connection behavior:

- [Retain, same-resource reclaim, DeleteProject, adoption, and regional fencing](../configuration.md#project-identity-and-lifecycle)
- [Client Key rotation and the namespace-local DSN Secret](../configuration.md#client-keys-and-dsn-output)
- [Private CA, HTTP, and TLS verification controls](../configuration.md#connection-fields)
- [Protected state, finalizer behavior, and mutation audit logs](../configuration.md#protected-state-finalizers-and-audit-logs)
- [Ready conditions and actionable failure reasons](../configuration.md#status-and-troubleshooting)
- [Physical create/update/delete/restart acceptance matrix](../acceptance-runbook.md#lifecycle-matrix)

Copyable patches and expected conditions for Retain/recreate, Adopt, missing references, invalid
updates, CODEOWNERS synchronization, and safe deletion are collected in
[lifecycle and failure scenarios](scenarios.md).
