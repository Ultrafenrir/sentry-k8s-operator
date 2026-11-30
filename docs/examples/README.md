# Versioned examples

These examples cover all five public CRDs without placing credentials or protected state in Git.
Choose one Sentry profile; do not apply both sets to the same application namespace.

## Coverage index

| Public kind | 24.7.1 | 26.10.1 | Configuration reference |
| --- | --- | --- | --- |
| `SentryConnection` | [`values-24.7.1.yaml`](values-24.7.1.yaml) | [`values-26.10.1.yaml`](values-26.10.1.yaml) | [Credentials, TLS, catalogs, adoption, and fencing](../configuration.md#sentryconnection) |
| `SentryAlertPolicy` | [Issue and static metric rules](manifests/sentry-24.7.1.yaml) | [Issue workflows and Application Metrics](manifests/sentry-26.10.1.yaml) | [Policies, rule types, and actions](../configuration.md#sentryalertpolicy) |
| `SentryProject` | [Common project surface](manifests/sentry-24.7.1.yaml) | [Common and modern-only surface](manifests/sentry-26.10.1.yaml) | [Lifecycle, settings, keys, symbols, ownership, mappings, and alerts](../configuration.md#sentryproject) |
| `SentryCronMonitor` | [Interval schedule](manifests/sentry-24.7.1.yaml) | [Crontab schedule](manifests/sentry-26.10.1.yaml) | [Cron Monitor](../configuration.md#sentrycronmonitor) |
| `SentryUptimeMonitor` | Not supported; `SpecIncompatible` before mutation | [Request, Secret inputs, and every assertion type](manifests/sentry-26.10.1.yaml) | [Uptime Monitor](../configuration.md#sentryuptimemonitor) |

The manifests are intentionally broad examples, not minimal quickstarts. Together they show every
public kind and every major configuration block, with representative values for bounded enums.
The generated CRDs and repository tests validate their schema, controller cross-field rules, and
profile compatibility. The [complete reference](../configuration.md) lists every field, accepted
enum value, and alternative that would make one copyable manifest unnecessarily large.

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

Then apply exactly one manifest:

```sh
kubectl apply -f docs/examples/manifests/sentry-26.10.1.yaml
```

The 24.7.1 manifest contains `SentryAlertPolicy`, `SentryProject`, and `SentryCronMonitor`. The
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
