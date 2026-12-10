# Helm chart

The chart installs the operator CRDs, one controller, an HTTP metrics Service, RBAC, and one
cluster-scoped `SentryConnection`. It does not create any `SentryProject` or
`SentryAlertPolicy`, `SentryCronMonitor`, or `SentryUptimeMonitor` instances. Every namespaced object uses the Helm release namespace, and every
workload name is derived from the Helm release name. The chart does not create namespaces.
When `sentryConnection.name` is empty, the connection name is also the Helm release name.

Required values are under `image`, `sentryConnection`, and `authorization`. The connection token Secret must exist
in the Helm release namespace; do not put the token in values. See the repository
[README](../../README.md) for a complete installation command and values example.

`authorization.allowedTeams` is the default team allowlist for namespaces without an explicit
entry. `authorization.namespaceGrants.<namespace>` replaces the default grant for that namespace.
Both levels can contain exact credential grants with `secretName`, `key`, `purposes`, and
`destinations`; project adoption is independently disabled unless `allowProjectAdoption` is true.
The chart derives the only allowed connection name, origin, and token Secret/key from
`sentryConnection`, so those security-critical values are not duplicated.

The controller creates `sentry-dsn` in an application namespace when DSN publication first needs
it, then patches only the key named after each `SentryProject`. It deletes the Secret only when it
is empty and carries the operator-created `sentryconfiguration.io/dsn-output=true` label; unlabelled
or shared Secrets are preserved. Kubernetes cannot restrict Secret creation by `resourceNames`, so
chart RBAC grants create-only access for Secrets while restricting get, update, and delete to the
exact `sentry-dsn` name. The service account cannot delete a differently named Secret.

`controllerMonitoring.enabled=true` additionally renders a Prometheus Operator `ServiceMonitor`.
The scrape endpoint is plain HTTP.
