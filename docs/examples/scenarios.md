# Lifecycle and failure scenarios

These focused recipes show the expected Kubernetes-visible result for common lifecycle and input
failures. They are intentionally patches or diagnostic commands rather than another set of
long-lived example objects.

| Resource | Valid example | Failure and recovery coverage |
| --- | --- | --- |
| `SentryConnection` | [24.7.1](sentry-24.7.1/connection.yaml) / [26.10.1](sentry-26.10.1/connection.yaml) | Missing Secret/key, rejected token, wrong organization, network, CA, and TLS failures. |
| `SentryAlertPolicy` | [24.7.1](sentry-24.7.1/alert-policy.yaml) / [26.10.1](sentry-26.10.1/alert-policy.yaml) | Missing connection, invalid alert, missing destination, conflict, and recovery. |
| `SentryProject` | [24.7.1](sentry-24.7.1/project.yaml) / [26.10.1](sentry-26.10.1/project.yaml) | Retain/recreate, Adopt, missing connection/team/policy/destination, invalid update, and child removal. |
| `SentryCronMonitor` | [24.7.1](sentry-24.7.1/cron-monitor.yaml) / [26.10.1](sentry-26.10.1/cron-monitor.yaml) | Missing/not-ready project, missing owner team, invalid schedule, Retain, and Delete. |
| `SentryUptimeMonitor` | [26.10.1](sentry-26.10.1/uptime-monitor.yaml) | Profile mismatch, missing Secret input, unsafe URL, missing owner team, Retain, and Delete. |

## Connection failures and recovery

`SentryConnection` probes the configured organization before any dependent resource may mutate
Sentry. Inspect both `CredentialsReady` and `Ready`:

```sh
kubectl get sentryconnection company-sentry-26 \
  -o jsonpath='{range .status.conditions[*]}{.type}{"="}{.status}{"/"}{.reason}{": "}{.message}{"\n"}{end}'
```

The actionable reasons distinguish the common cases:

| Failure | Expected reason | Corrective action |
| --- | --- | --- |
| Secret or key does not exist | `SecretInputInvalid` | Create the named key in the operator namespace or correct the reference; the message names both. |
| Sentry rejects the token with HTTP 401 | `CredentialsRejected` | Rotate the Internal Integration token and update the same Secret key. |
| Token cannot access the organization | `OrganizationAccessDenied` | Grant the documented organization scope or correct `spec.organization`. |
| Organization is wrong or hidden | `OrganizationNotFoundOrInaccessible` | Correct the exact organization slug or token access. |
| DNS, timeout, or transport failure | `SentryDNSFailure`, `SentryTimeout`, or `SentryUnreachable` | Correct DNS, routing, proxy, or `spec.url`; status includes the failing class. |
| Certificate or TLS handshake failure | `TLSCertificateRejected` or `TLSHandshakeFailed` | Supply the private CA, correct hostname/scheme/port, or fix the server certificate. |

Repair the existing Connection; dependent resources retry without being recreated. A successful
probe reports `CredentialsReady=True/CredentialsAccepted` and `Ready=True/ConnectionVerified`.

## Project lifecycle and input failures

### Active to Standby and back

For regional fencing, change the connection to a valid Standby pair:

```yaml
spec:
  ownership:
    region: primary
    role: Standby
    revision: 1
  projectManagement:
    unmanagedProjects: Standby
```

Already protected projects remain observable with `status.accessMode: ReadOnly`,
`ProjectReady=True/ProjectReadOnly`, and `Ready=False/ConnectionStandby`. Managed component
conditions are `Unknown/ReadOnly`; they are not `Invalid`, because no child mutation is attempted.
Edits made to the project CR during this state are deferred. Restore `role: Active` and the
appropriate `Reject` or `Adopt` policy to apply them to the same protected project. Increasing a
regional fencing revision is a separate takeover operation; never decrease a revision.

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

For a policy itself, a missing `spec.sentry` reports `SentryConnectionNotFound`. A schema-valid
but cross-field-invalid alert reports `Ready=False/SpecInvalid` and
`RolloutComplete=False/RolloutBlocked`. Fixing that same policy generation causes its consuming
projects to reconcile the corrected revision.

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

## Remote project disappearance

If an operator-owned Sentry project is deleted outside the operator, the next reconciliation
reports `Ready=False/ExternalDeleted` and explains that it will not silently create a replacement
for a protected identity. The same-slug lookup remains absent and no second create request is
issued. Restore the exact protected project only when the original identity and ownership evidence
can be recovered; otherwise delete the Kubernetes CR normally and create a deliberate new resource
after resolving the naming and ownership decision. A CR in `ExternalDeleted` is not trapped by its
finalizer: deletion cleans the local binding and claim without requiring the missing remote object
to reappear.

## Ambiguous create response and definitive 4xx

These failures have different safe recovery rules:

| Failure | Expected reason | Operator behavior | User action |
| --- | --- | --- | --- |
| The create response is lost after Sentry may have accepted the request. | `ProjectCreationVerificationPending` | Read the exact project slug and protected journal before considering another create. Never blindly issue a second POST. | Keep the CR in place and restore connectivity. Inspect the named operation if verification cannot complete. |
| Sentry definitively rejects the create with a readable 4xx, such as a missing team. | `ProjectTeamNotFoundOrInaccessible` or another operation-specific reason | Close the failed journal and preserve the CR as editable and deletable. | Correct the named field or permission on the same CR. |

The status message names `create-project`, the readable slug or team, and the required correction.
Neither case requires deleting the CR or manually removing its finalizer. A successful correction
must advance `status.observedGeneration` and verify exactly one remote project.

## Monitor failures and recovery

Start from the versioned Cron or Uptime file and change one input at a time:

| Change | Expected reason | Recovery |
| --- | --- | --- |
| Set `projectRef` to a missing project | `ProjectNotFound` | Restore the referenced project or correct the name. |
| Reference a project that is not ready or is deleting | `ProjectNotReady` or `ProjectDeleting` | Correct the project failure or wait for its lifecycle operation. |
| Set `ownerTeam` to an unreadable slug | `OwnerTeamNotFound` | Use a readable team slug. |
| Use Uptime with a `24.7.1` connection | `SpecIncompatible` | Remove the Uptime CR or move it to a project on a `26.10.1` connection. |
| Reference a missing Uptime header/body Secret key | `InputUnavailable` | Create the exact key in `sentry-uptime-inputs` or correct the reference. |
| Use both Cron schedule forms, neither form, or an unsafe Uptime URL | `SpecInvalid` | Correct the field named in the condition message. |

Invalid and unresolved monitors remain ordinary deletable Kubernetes resources. `onDelete: Retain`
removes the finalizer after releasing protected ownership while keeping a verified remote monitor;
`onDelete: Delete` removes only the exact ownership-verified remote monitor. Deleting a monitor
that never reached a verified remote mutation does not wait for an unrelated project or team input
to become valid.

## CODEOWNERS import, update, disable, and cleanup

CODEOWNERS import requires an installed GitHub or GitHub Enterprise integration that Sentry can
use to read the selected repository. Declare readable aliases on the connection; do not put a
provider token in the CR:

```yaml
spec:
  integrations:
    sourceCode:
      installations:
        - name: company-github
          provider: github
          sentryName: Company GitHub
          repositories:
            - name: checkout
              sentryName: company/checkout
```

Reference those aliases from the project:

```yaml
spec:
  codeMappings:
    checkout-source:
      integration: company-github
      repository: checkout
      stackRoot: /app
      sourceRoot: src
      defaultBranch: main
      importCodeowners: true
```

The operator first verifies one code mapping, asks Sentry to fetch the repository file through the
installed provider, and then verifies one matching Project Code Owners object. A successful result
is `CodeMappingsReady=True/CodeMappingsReady`, the named mapping has `state: Ready`, and the project
remains `Ready=True/ProjectVerified`. Provider APIs commonly trim leading or trailing whitespace;
the operator normalizes that boundary before hashing and read-after-write verification.

Use the following lifecycle checks when enabling the feature:

1. Change the provider repository's `CODEOWNERS` file. The next reconciliation must update the
   existing Sentry object rather than create a duplicate.
2. Set `importCodeowners: false`. The owned Project Code Owners object is deleted while the code
   mapping remains Ready.
3. Set `importCodeowners: true` again. Exactly one Project Code Owners object is recreated.
4. Remove the named mapping or delete the project CR. The operator removes the owned Project Code
   Owners object before the mapping. With `DeleteProject`, project-scoped recovery journals are
   removed only after the remote project is verified absent; the finalizer retries local cleanup
   instead of issuing a second remote delete.

A missing catalog alias, repository, provider file, provider permission, or failed Sentry fetch is
reported on `CodeMappingsReady` and the top-level `Ready` condition without trapping the CR. Fix
the connection catalog, provider access, or repository file on the same resources. Setting
`importCodeowners: false` is the explicit way to keep the mapping while disabling import.

## Dynamic detection on a Seer-enabled target

Dynamic detection uses the modern `26.10.1` API profile but additionally requires a real Seer
backend. Sentry SaaS supplies Seer; Sentry's official self-hosted distribution does not. Start with
a project that is already `Ready=True/ProjectVerified` on the Seer-enabled connection and add a
project-local alert:

```yaml
spec:
  alerts:
    dynamic-error-volume:
      enabled: true
      description: Dynamic error volume
      ownerTeam: payments
      metric:
        preset: error-count
        intervalMinutes: 5
        detection:
          dynamic:
            responsiveness: medium
            direction: both
      actions:
        - status: high
          email:
            target: team
            team: payments
```

A positive result requires more than a successful capability probe:

1. `AlertsReady=True/AlertsReady` and `Ready=True/ProjectVerified` observe the current generation.
2. The named alert reports `state: Ready` and `reason: AlertReady`.
3. Sentry's detector read API and UI show `detectionType: dynamic` plus a non-null anomaly
   condition group with the requested responsiveness and direction.
4. Change responsiveness to `high`, verify the same detector is updated, disable and re-enable the
   alert, then remove it and verify that neither its detector nor its workflow remains.
5. Restart the operator between update and removal and require the same protected remote identity
   with no duplicate detector or workflow.

On official self-hosted Sentry, the expected result is
`Ready=False/DynamicDetectionUnavailable` before a normal mutation. Do not replace Seer with a
stub that only returns models: Sentry can pass that probe and still fail after creating a partial
detector without an anomaly condition group. The operator rejects and cleans that invalid state,
but it is not positive dynamic acceptance.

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
