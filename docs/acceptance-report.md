# Acceptance evidence report

This report records the acceptance evidence through commit `8056d19` and the public `v1alpha1`
API on 2026-12-01. It complements the reproducible
[acceptance runbook](acceptance-runbook.md); it is not a promise that an unlisted Sentry or
Kubernetes version behaves identically.

## Evidence standard

A Kubernetes `Ready=True` condition was never accepted on its own. A successful external
operation required all applicable evidence below:

1. the CRD was established and the object observed its current generation;
2. status and Events named the exact operation and readable reference;
3. controller logs contained a bounded transition without credentials, DSNs, protected remote
   identities, or raw Secret data;
4. the Sentry public API and browser UI showed the expected remote value and object count; and
5. update, invalid input, correction, drift, deletion, and retention behavior were exercised where
   the resource supports those operations.

Expected validation failures and classified Sentry HTTP responses must be concise status
transitions, not stack traces. Status includes the safe operation, failure kind, and HTTP code when
available; raw response bodies remain excluded. Transport, decode, and protected-state failures
remain errors.

## Tested targets

| Target | Evidence |
| --- | --- |
| Sentry SaaS | Live isolated organization on 2026-11-19: project lifecycle, issue workflow, Client Key and DSN, Cron, Uptime, adoption, policy cleanup, and guarded deletion. SaaS is API-compatible where those public endpoints match a pinned profile; it is not a third compatibility profile. |
| Sentry 26.10.1 | Fresh official feature-complete self-hosted stand and fresh kind cluster: all five CRDs, every managed project component, all supported modern alert variants, Application Metrics, Cron, Uptime, integration catalogs, restarts, retention, and cleanup. |
| Sentry 24.7.1 | Fresh official self-hosted stand and fresh kind cluster: project lifecycle and settings, legacy-compatible issue and metric alerts, Client Keys and DSN, access, ownership, symbol sources, code mappings, Cron, adoption, retention, restart recovery, and cleanup. Uptime was rejected before mutation. |
| Kubernetes | Fresh kind chart lifecycle plus controller envtest against Kubernetes 1.35 and 1.36. Older install-time rendering remains best-effort as described in [project status](project-status.md). |

The compatibility values are exactly `24.7.1` and `26.10.1`. They are not prefixes or inferred
version ranges.

## Installation and CRD evidence

`make verify-helm-lifecycle` installed the chart into a new kind cluster, established all five
CRDs before controller startup, reached `ConnectionVerified`, found no missing-kind controller
error, uninstalled release-owned resources while retaining Helm `crds/` resources, and repeated a
successful installation. The accepted cluster subsequently reported:

| CRD | Established | Stored version |
| --- | --- | --- |
| `sentryconnections.sentryconfiguration.io` | `True` | `v1alpha1` |
| `sentryprojects.sentryconfiguration.io` | `True` | `v1alpha1` |
| `sentryalertpolicies.sentryconfiguration.io` | `True` | `v1alpha1` |
| `sentrycronmonitors.sentryconfiguration.io` | `True` | `v1alpha1` |
| `sentryuptimemonitors.sentryconfiguration.io` | `True` | `v1alpha1` |

The chart upgrade lane also preserved exactly one real project and protected binding while
migrating the previous alpha schema, upgrading the CRDs and controller, restarting, and finally
performing guarded remote deletion. Binary rollback across that documented alpha schema break is
not supported.

`make verify-resource-matrix` then ran independently against both exact compatibility targets. Each
run created a new kind cluster, installed the chart from zero, exercised failure and same-object
recovery for every public CRD, verified remote project counts through Sentry's public API, restarted
the controller, completed `Retain`/recreate and guarded deletion, removed the remote project, and
emitted a redacted JSON result containing no Secret value or protected remote identity.

## Resource acceptance matrix

| Resource or component | Positive and update evidence | Invalid and recovery evidence | Lifecycle evidence |
| --- | --- | --- | --- |
| `SentryConnection` | Token and private CA inputs, organization probe, both pinned profiles, integration catalogs, Active/Standby fencing. | Missing Secret/key, rejected token, insufficient scope, wrong organization, malformed URL, DNS/timeout, HTTP/TLS mismatch, untrusted certificate, invalid CA, profile/API mismatch; every case recovered on the same CR. | Deletion while a protected project remained produced `SentryConnectionNotFound`; recreating the connection restored the same project identity. |
| `SentryProject` identity | Managed create, guarded Adopt, Reject, Standby, pause, drift repair, immutable team protection. | Missing connection/team, ownership conflict, protected remote disappearance, ambiguous create response, definitive 4xx, and valid-to-invalid-to-valid references. | `Retain` plus same-resource reclaim and `DeleteProject` passed on both pinned versions; invalid and externally missing projects deleted without manual finalizer removal. |
| Project settings | Behavior, filters, PII, grouping, symbolication, email subject prefix/template, digest, security token/header, TLS verification, source fetching, ownership rules, access grants, and all documented custom symbol sources. | Schema and cross-field invalid values, missing Secret inputs, missing teams, incompatible modern fields, deliberate remote drift, and remote child loss. | Omitted blocks remained unmanaged; explicit empty maps removed only operator-owned children. |
| Client Keys and DSN | Default/existing and managed keys, rotation revision, active state, rate limits, loader settings, single publisher, DSN fallback. | Missing existing key, duplicate publisher, missing inputs, and remote drift. | Explicit removal preserved Sentry's unmanaged default key; Retain removed namespace-local output; chart RBAC can delete only the fixed `sentry-dsn` Secret name. |
| Code mappings and CODEOWNERS | Mapping create, update, delete/re-add, repository alias resolution, remote loss, and drift on both versions; provider-backed CODEOWNERS create/update/disable/re-enable on 26.10.1. | Missing installation/repository/file, provider request failure, and externally deleted mapping produced exact field and operation diagnostics. | Normal project deletion removed CODEOWNERS, mapping, remote project, and only that project's operation journals after verified remote absence. |
| `SentryAlertPolicy` and project-local alerts | Complete self-hosted issue/metric action, filter, trigger, frequency, threshold, severity, destination, and owner matrices on both profiles; modern run reached 34 of 34 alerts ready. Dynamic detection is listed separately as a conditional SaaS/Seer boundary. | Missing connection/team/destination, incompatible field, local/policy conflict, invalid selector, external deletion, stale pair, unavailable Seer, and invalid-to-valid update. | Disable, detach/reattach, explicit removal, policy deletion/recreation, shared-workflow cleanup, adoption, finalizer behavior, and no-duplicate recovery. |
| `SentryCronMonitor` | Interval and crontab/timezone, owner, thresholds, enable/disable, remote drift repair. | Missing/not-ready project, missing owner team, invalid schedule/timezone, and correction. | `Retain` and asynchronous `Delete` passed on both profiles; deletion retained protection through a continuous verified-absence window. |
| `SentryUptimeMonitor` | Every supported method and assertion type, Secret-backed headers/body, environment, interval/timeout, response capture, thresholds, owner, enable/disable, drift repair. | Missing project/team/Secret/key, unsafe URL, invalid method/body/timeout/assertion, remote deletion, and correction. | `Retain` and `Delete` passed on 26.10.1. A 24.7.1 object reported `SpecIncompatible` and deleted normally without mutation. |

The detailed supported variants and field names are in the
[capability catalog](capabilities.md), [configuration reference](configuration.md), and validated
[versioned examples](examples/README.md).

## Modern alert and runtime snapshot

After the final controller build, the retained 26.10.1 acceptance objects reported:

| Observation | Result |
| --- | --- |
| Project generation | `64/64` observed, `Ready=True/ProjectVerified` |
| Project alert status | `34` entries |
| Policy generation | `3/3` observed, `Ready=True/PolicyValid` |
| Policy rollout | `RolloutComplete=True`, `1/1` projects ready |
| Valid Cron Monitor | `Ready=True/MonitorReady` |
| Valid Uptime Monitor | `Ready=True/MonitorReady` |
| Deliberate missing Cron project | `Ready=False/ProjectNotFound` |
| Deliberate missing Uptime Secret | `Ready=False/InputUnavailable` |
| Active operation journals | `6`, stable across the final controller restart |
| Last 30 minutes of controller logs | `0` “safely blocked”, `0` `CreationOutcomeUnknown`, `0` stack traces, `0` error-level entries |

Three successive controller restarts preserved the accepted remote counts: 23 managed workflows,
15 metric detectors, 34 ready alert statuses, and no duplicate or orphaned managed object.

The final fresh 26.10.1 matrix exposed a server-side update defect when an Uptime Monitor was
created without an environment: Sentry accepted create and then returned HTTP 500 on disable while
looking up a nonexistent environment. The CRD now defaults `spec.environment` to `production`, and
the controller also normalizes older objects before every create/update. A rebuilt image then passed
create, disable, re-enable, `Retain`/recreate, and `Delete` against the live API. The accompanying
status-contract test proves that a returned HTTP 500 produces `SentryUnavailable` with
`update-uptime-monitor`, `ServerError`, and `HTTP 500` in status without copying a response body or
emitting a stack trace.

## Ambiguous create and definitive failure

A loopback-only one-shot proxy forwarded a real Sentry 26.10.1 project-create request, consumed
the successful upstream response, and closed the operator's response stream. Counters proved one
create POST and one dropped response. The project reported
`ProjectCreationVerificationPending`, verified the same slug, recorded recovery, and reached
`ProjectVerified` without a second POST.

A separate create used a nonexistent team. Sentry returned a definitive HTTP 404, status reported
`ProjectTeamNotFoundOrInaccessible` with the readable team and required scopes, and no remote
project existed. Correcting only `spec.team` made generation `2/2` ready. Both temporary projects
then completed ordinary `DeleteProject` cleanup with no manual finalizer edit.

## Retain, Standby, and external deletion

- `Retain` deletes the UID binding, owned children, and DSN output, while preserving one
  credential-free reclaim claim. Recreating the same namespace/name reclaimed the same remote
  project under the default `unmanagedProjects: Reject` policy on both pinned versions.
- Active to Standby changed an already protected project to read-only observation. A display-name
  edit remained unapplied, component conditions became `Unknown/ReadOnly`, and returning the
  connection to Active applied the edit to the same slug.
- Deleting a protected project directly in Sentry produced `Ready=False/ExternalDeleted`. The
  operator did not silently issue a replacement create. Deleting the CR then released its local
  protection normally even though the remote object was absent.

## Protected state and secrets

The operator no longer creates a Secret per audit event. Mutation attempts are structured logs;
Kubernetes Secrets are limited to durable records that must survive restart:

- one project binding and manager claim per live protected project;
- one monitor binding per live protected monitor; and
- a bounded set of active or uncertain operation journals.

Verified alert journals are pruned after durable binding persistence. Planned and submitted
journals survive restart until exact read-back proves their outcome. Definitively failed alert
journals remain inspectable while the resource is failed, then are pruned only after a later
successful reconciliation verifies all current remote alert state and durably persists its
binding.

A provider-backed CODEOWNERS lifecycle temporarily added two project journals and normal
`DeleteProject` cleanup returned the count from ten to eight under the previous alert cleanup
behavior. A later temporary connection-route outage exercised 29 submitted alert ensure intents
and two old failed intents. After connectivity returned, the controller verified every existing
remote identity and desired hash, recorded 29 `ResultRecovered` outcomes without repeating the
remote ensures, pruned all 31 settled records, and reached a final count of six. All nine retained
projects were Ready, and a controller restart kept the count at six. No Secret or finalizer was
removed manually. Secret values were not used as acceptance output and must never be copied into
an evidence report.

## Automated verification

The release gate is:

```sh
make test
make lint
make verify-helm-lifecycle
make verify-resource-matrix
make verify-english
git diff --check
```

Run the Helm lifecycle and resource matrix commands once for each exact compatibility target using
the environment overrides documented in the development runbook. `make test` includes unit and
envtest controller coverage. `make lint` includes Go lint, generated
artifact checks, Helm lint, and chart rendering. Documentation examples are additionally parsed
through the public Go types, cross-field/profile validation, generated-CRD server-side dry-run,
and local Markdown target/anchor checks.

The final context audit found no request-path replacement with a new background context. Alert
payload helpers that existed only for tests were moved out of production files. Static analysis
includes `containedctx`, `contextcheck`, and `noctx`; the only production root contexts are bounded
post-shutdown cleanup and controller startup field-index registration, where no request context is
available.

## Explicit external boundaries

The following are deliberately not represented as fully controlled end-to-end outcomes:

- Uptime is unsupported by the `24.7.1` profile and is rejected before mutation.
- Dynamic detection requires a working Seer deployment. Sentry's official self-hosted distribution
  does not include Seer, so this is not part of the positive self-hosted 26.10.1 claim. The local
  stand proved that its HTTP 502 Seer probe is classified as the exact
  `DynamicDetectionUnavailable` failure with remediation and zero detector/workflow mutation, not
  as a generic server error or a successful Seer alert. A
  second acceptance run returned a contract-compatible response from only the public Seer model
  capability endpoint while leaving the real Seer backend absent. Sentry then returned HTTP 500
  after creating a partial detector with `detectionType: dynamic` but no condition group. The
  operator rejected that invalid read-back, never reported Ready, and normal CR deletion removed
  the partial detector, workflow, project, and project journals without a manual finalizer or
  Secret edit. A capability stub is therefore not counted as successful Seer evidence.
- Slack and PagerDuty delivery, application event/check-in ingestion, user/team creation, and
  third-party integration installation are Sentry or provider responsibilities. The operator
  acceptance verifies the saved Sentry destination/action configuration.
- CODEOWNERS mapping create/update/delete, missing-reference diagnostics, request failure, and
  recovery were physically proven on both profiles. The successful provider path was additionally
  exercised through a real Sentry 26 GitHub Enterprise integration backed by a loopback-only HTTPS
  implementation of the GitHub Contents API. Sentry fetched the file, the operator created exactly
  one mapping and one Project Code Owners object, updated it after provider content changed,
  removed and recreated it when import was toggled, and removed the project, mapping, CODEOWNERS,
  and project-scoped journals through the normal finalizer. The provider recorded zero unauthorized
  and zero unexpected requests. This proves the operator-to-Sentry-to-provider contract without
  claiming that the operator installs or operates a customer's external GitHub integration.
