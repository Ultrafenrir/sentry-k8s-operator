# Versioned examples

These examples cover all five public CRDs without placing credentials or protected state in Git.
Choose one Sentry profile; do not combine fields from both profiles unless the
[capability catalog](../capabilities.md) marks them as common.

## Coverage index

| Public kind | 24.7.1 | 26.10.1 | Configuration reference |
| --- | --- | --- | --- |
| `SentryConnection` | [CR](sentry-24.7.1/connection.yaml) / [Helm values](values-24.7.1.yaml) | [CR](sentry-26.10.1/connection.yaml) / [Helm values](values-26.10.1.yaml) | [Credentials, TLS, catalogs, adoption, and fencing](../configuration.md#sentryconnection) |
| `SentryAlertPolicy` | [Issue and static metric rules](sentry-24.7.1/alert-policy.yaml) | [Issue workflows and Application Metrics](sentry-26.10.1/alert-policy.yaml) | [Policies, rule types, and actions](../configuration.md#sentryalertpolicy) |
| `SentryProject` | [Common project surface](sentry-24.7.1/project.yaml) | [Common and modern-only surface](sentry-26.10.1/project.yaml) | [Lifecycle, settings, keys, symbols, ownership, mappings, and alerts](../configuration.md#sentryproject) |
| `SentryCronMonitor` | [Interval schedule](sentry-24.7.1/cron-monitor.yaml) | [Crontab schedule](sentry-26.10.1/cron-monitor.yaml) | [Cron Monitor](../configuration.md#sentrycronmonitor) |
| `SentryUptimeMonitor` | Not supported; `SpecIncompatible` before mutation | [Request, Secret inputs, and every assertion type](sentry-26.10.1/uptime-monitor.yaml) | [Uptime Monitor](../configuration.md#sentryuptimemonitor) |

Each object link is independently copyable. The combined manifests remain available for applying a
complete set in one command:

- [complete 24.7.1 resource set](manifests/sentry-24.7.1.yaml);
- [complete 26.10.1 resource set](manifests/sentry-26.10.1.yaml).

Together the examples show every public kind and every major configuration block, with
representative values for bounded enums. Repository tests decode every standalone and combined
manifest into the public types and run controller cross-field and profile compatibility
validation. The [complete reference](../configuration.md) lists every field and accepted enum.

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

Then either apply the complete resource set:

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

Copyable patches and expected conditions for Retain/recreate, Adopt, missing references, invalid
updates, and safe deletion are collected in [lifecycle and failure scenarios](scenarios.md).
