# Lifecycle and failure scenarios

These focused recipes show the expected Kubernetes-visible result for common lifecycle and input
failures. They are intentionally patches or diagnostic commands rather than another set of
long-lived example objects.

## Retain and recreate the same project

Start with `spec.lifecycle.onDelete: Retain`, record the safe project URL, and delete the CR:

```sh
kubectl -n payments-26 get sentryproject checkout-modern \
  -o jsonpath='{.status.projectURL}{"\n"}'
kubectl -n payments-26 delete sentryproject checkout-modern
kubectl apply -f docs/examples/sentry-26.10.1/project.yaml
kubectl -n payments-26 wait --for=condition=Ready --timeout=120s \
  sentryproject/checkout-modern
```

The remote project is retained. Only the same namespace/name may reclaim the protected
reservation, and recreation resumes management of the same project even when the connection uses
`unmanagedProjects: Reject`.

## Adopt an existing project and apply alerts

Adoption is an explicit connection policy and requires active regional ownership:

```yaml
spec:
  ownership:
    region: primary
    role: Active
    revision: 1
  projectManagement:
    unmanagedProjects: Adopt
```

Create the `SentryProject` with the exact existing slug and desired `alertPolicies`. The first safe
bind reports `status.origin: External` and `status.accessMode: Manage`; policy and project-local
alerts are then reconciled normally. `Retain` removes operator-owned children and releases active
management while preserving the project. Changing the policy to `Reject` does not steal or replace
an already protected binding.

## Missing connection

Set `spec.sentry` to a name that does not exist. The project remains present and reports:

```text
Ready=False
Reason=SentryConnectionNotFound
```

The message names the missing connection and the `spec.sentry` field. Restoring that connection
resumes reconciliation without replacing the protected remote project. Deleting a project that
never reached a verified remote mutation is not blocked by a finalizer.

## Missing team

Set `spec.team`, `spec.grantAccess.teams`, an alert `ownerTeam`, or an email team action to a team
slug that is not visible to the token. The relevant component and top-level `Ready` condition name
the readable team slug and field. No numeric Sentry identity or credential appears in status.

The primary team must not also appear in `spec.grantAccess.teams`; that local error reports
`SpecInvalid` before any Sentry call.

## Missing policy or policy conflict

Referencing a nonexistent policy reports `AlertPolicyNotFound`. A policy bound to another
connection reports `AlertPolicySentryMismatch`. If two policies or a policy and project-local map
define the same destination or alert key, the project reports `PolicyLocalConflict` and does not
perform an unverified mutation. Remove or rename the conflicting key to recover.

## Missing or changed destination

If an alert references `pagerDuty/missing-service` or `slack/missing-channel`, the target reports
`ReferenceNotFound` and dependent alerts report `AlertDestinationUnavailable`. Independent alerts
remain reconciled. Restoring the catalog entry or changing the action to an existing readable
target recovers without recreating the project.

## Invalid update and recovery

Apply a schema-valid but cross-field-invalid update, for example setting both `issue` and `metric`
on one alert. The resource reports `Ready=False/SpecInvalid`; a policy additionally reports
`RolloutComplete=False/RolloutBlocked`. Correcting the same object resumes reconciliation. The
operator does not require deleting and recreating the CR.

## Explicitly remove owned children

An omitted child map is unmanaged. An explicit empty map removes only children protected as owned
by that resource:

```yaml
spec:
  notificationTargets: {}
  alerts: {}
  clientKeys: {}
  symbolSources: {}
  codeMappings: {}
```

Do not add an empty map merely to make a manifest look complete; it is a deletion instruction.

## Diagnose any failed object

Inspect the top-level reason, message, observed generation, component conditions, and recent
events before reading controller logs:

```sh
kubectl get sentryconnection company-sentry-26 -o yaml
kubectl get sentryalertpolicy backend-alerts-26 -o yaml
kubectl -n payments-26 get sentryproject checkout-modern -o yaml
kubectl -n payments-26 get sentrycronmonitor,sentryuptimemonitor -o yaml
kubectl -n payments-26 get events --sort-by=.lastTimestamp
```

The status message must state the concrete invalid field, missing readable reference, HTTP class,
or ownership evidence. Generic messages such as “safely blocked” or “unknown outcome” are not the
documented terminal-error contract.
