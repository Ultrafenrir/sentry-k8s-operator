/*
Copyright 2026 Sentry Kubernetes Operator Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// Package alerts implements the adapter-neutral protected-state lifecycle for Sentry alert
// children. It intentionally does not publish a CRD surface until target adapters have live
// lifecycle acceptance.
package alerts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/audit"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/binding"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/sentryapi"
)

type Trigger string

const (
	TriggerFirstSeen         Trigger = "first-seen"
	TriggerRegression        Trigger = "regression"
	TriggerResolved          Trigger = "resolved"
	TriggerEscalation        Trigger = "escalation"
	TriggerEventCount        Trigger = "event-count"
	TriggerUserCount         Trigger = "user-count"
	TriggerSessions          Trigger = "session-percentage"
	TriggerCrashFreeSessions Trigger = "crash-free-sessions"
	TriggerCrashFreeUsers    Trigger = "crash-free-users"
	TriggerThroughput        Trigger = "throughput"
	TriggerDuration          Trigger = "duration"
	TriggerFailureRate       Trigger = "failure-rate"
	TriggerLCP               Trigger = "largest-contentful-paint"
	TriggerLogs              Trigger = "logs"
	TriggerApplicationMetric Trigger = "application-metric"

	StateReady   = "Ready"
	StateDeleted = "Deleted"
	StateError   = "Error"
)

var (
	ErrInvalidInput       = errors.New("alert desired state is invalid")
	ErrAdapterUnavailable = errors.New("pinned alert adapter is unavailable or incompatible")
	ErrUnsupportedUpdate  = errors.New("alert adapter cannot safely update this rule")
	ErrExternalMissing    = errors.New("bound external alert is missing")
	ErrOwnershipLost      = errors.New("bound external alert ownership evidence is missing")
)

// DestinationUnavailableError names the readable notification target that prevents an alert
// from being rendered. It never contains an integration ID or protected routing state.
type DestinationUnavailableError struct {
	Name string
}

func (e *DestinationUnavailableError) Error() string {
	return "alert notification target is not active: " + e.Name
}

func (e *DestinationUnavailableError) Unwrap() error {
	return ErrInvalidInput
}

var localKeyPattern = regexp.MustCompile(`^[a-z](?:[a-z0-9-]*[a-z0-9])?$`)

// Desired is deliberately adapter-neutral. It is internal until the same lifecycle is
// accepted against every advertised Sentry target.
type Desired struct {
	Owner           binding.ChildOwner
	Trigger         Trigger
	WindowMinutes   int
	Threshold       int64
	Enabled         bool
	Notify          []string
	Issue           *IssueDesired
	Metric          *MetricDesired
	Actions         []ActionDesired
	OwnerTeam       string
	Description     string
	ThrottleMinutes int32
}

type IssueDesired struct {
	Triggers     []IssueTriggerDesired
	TriggerMatch string
	Filters      []IssueFilterDesired
	FilterMatch  string
	Environment  string
}

type IssueTriggerDesired struct {
	Type          Trigger
	WindowMinutes int32
	Threshold     float64
}

type IssueFilterDesired struct {
	Type     string
	Operator string
	Key      string
	Value    string
}

type MetricDesired struct {
	Preset            string
	Environment       string
	IntervalMinutes   int32
	Detection         DetectionDesired
	ApplicationMetric *ApplicationMetricExpressionDesired `json:"ApplicationMetric,omitempty"`
}

type ApplicationMetricTermDesired struct {
	Name        string
	Type        string
	Unit        string
	Aggregation string
}

type ApplicationMetricExpressionDesired struct {
	Left     ApplicationMetricTermDesired
	Operator string
	Right    *ApplicationMetricTermDesired
}

type DetectionDesired struct {
	Kind             string
	Direction        string
	High             float64
	Medium           *float64
	Resolve          *float64
	CompareMinutes   int32
	Responsiveness   string
	AnomalyDirection string
}

type ActionDesired struct {
	Destination       string
	EmailTarget       string
	EmailTeam         string
	GitHubIssue       *GitHubIssueActionDesired `json:"GitHubIssue,omitempty"`
	Status            string
	PagerDutySeverity string
}

type GitHubIssueActionDesired struct {
	PayloadVersion  int
	Provider        string
	IntegrationName string
	RepositoryName  string
	Labels          []string
	Assignee        string
}

type Capability struct {
	Name           string
	Triggers       map[Trigger]bool
	SupportsUpdate bool
	SupportsToggle bool
}

type Observed struct {
	Identity    string
	Adapter     string
	Marker      binding.Marker
	DesiredHash string
	Enabled     bool
}

// Adapter methods operate on exact protected identities. Ensure must be idempotent for the
// tuple (project, localKey, marker), so a lost create response cannot cause a second child.
type Adapter interface {
	Ensure(context.Context, string, string, string, string, Desired, binding.Marker) (Observed, error)
	Observe(context.Context, string, string, string, string) (Observed, bool, error)
	Update(context.Context, string, string, string, string, Desired) (Observed, error)
	SetEnabled(context.Context, string, string, string, string, bool) (Observed, error)
	Delete(context.Context, string, string, string, string, binding.Marker) error
}

type Authorization func(context.Context) error

type Input struct {
	Organization string
	ProjectSlug  string
	Manage       bool
	Desired      map[string]Desired
	Current      map[string]binding.AlertBinding
	Tombstones   map[string]bool
	Destinations map[string]binding.DestinationBinding
	// DestinationCleanup lists local destination keys whose external cleanup is waiting
	// for alert dependency release in the same generation.
	DestinationCleanup []string
	PinnedAdapter      string
	Capabilities       []Capability
	Marker             binding.Marker
	Authorize          Authorization
	AllowedOwnerUIDs   map[string]bool
}

type Status struct {
	State  string
	Reason string
	Err    error
}

type Result struct {
	Bindings      map[string]binding.AlertBinding
	Tombstones    map[string]bool
	PinnedAdapter string
	Statuses      map[string]Status
	// ReleasableDestinations contains only requested cleanup keys with no desired or
	// still-bound managed alert references after this reconciliation.
	ReleasableDestinations []string
}

func (r Result) Err() error {
	errs := make([]error, 0, len(r.Statuses))
	for _, status := range r.Statuses {
		if status.Err != nil {
			errs = append(errs, status.Err)
		}
	}
	return errors.Join(errs...)
}

type Engine struct {
	Adapter Adapter
	Journal sentryapi.OperationJournal
	Audit   audit.Sink
}

// ProjectScope identifies a readable Sentry project coordinate without a remote identity.
type ProjectScope struct {
	Organization string
	ProjectSlug  string
}

// PruneSettledJournals removes completed alert mutation intents after exact current remote state
// has been verified and the corresponding protected project binding has been persisted. A failed
// journal is settled at that point because a later successful read-back proves that its old intent
// is no longer uncertain. Planned and submitted intents are always retained.
func PruneSettledJournals(ctx context.Context, journal sentryapi.OperationJournal, organization, projectSlug string) error {
	if organization == "" || projectSlug == "" || strings.ContainsAny(organization+projectSlug, ":\r\n\x00") {
		return ErrInvalidInput
	}
	for _, kind := range []string{"ensure", "update", "toggle", "delete"} {
		prefix := operationPrefix(kind, organization, projectSlug)
		if pruner, ok := journal.(sentryapi.OperationJournalSettledPruner); ok {
			if err := pruner.PruneSettledOperations(ctx, prefix, nil); err != nil {
				return err
			}
			continue
		}
		pruner, ok := journal.(sentryapi.OperationJournalPruner)
		if !ok {
			continue
		}
		if err := pruner.PruneVerifiedOperations(ctx, prefix, nil); err != nil {
			return err
		}
	}
	return nil
}

// PruneOrphanedVerifiedJournals removes completed alert intents for projects that no longer have
// a Kubernetes resource. It is an upgrade cleanup for records left by older controllers. Any live
// project whose connection is temporarily missing protects every matching slug conservatively.
// Non-verified phases are never passed to the cleaner.
func PruneOrphanedVerifiedJournals(ctx context.Context, journal sentryapi.OperationJournal, active []ProjectScope, unresolvedSlugs map[string]bool) (int, error) {
	lister, listOK := journal.(sentryapi.OperationJournalLister)
	cleaner, cleanOK := journal.(sentryapi.OperationJournalCleaner)
	if !listOK || !cleanOK {
		return 0, nil
	}
	activeScopes := make(map[string]bool, len(active))
	for _, scope := range active {
		if scope.Organization == "" || scope.ProjectSlug == "" {
			return 0, ErrInvalidInput
		}
		activeScopes[scope.Organization+"\x00"+scope.ProjectSlug] = true
	}
	operations, err := lister.ListOperations(ctx)
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, operation := range operations {
		organization, projectSlug, alertOperation := alertOperationScope(operation)
		if !alertOperation || operation.Phase != sentryapi.OperationVerified || activeScopes[organization+"\x00"+projectSlug] || unresolvedSlugs[projectSlug] {
			continue
		}
		if err := cleaner.DeleteOperation(ctx, operation.Key); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, nil
}

func alertOperationScope(operation sentryapi.Operation) (string, string, bool) {
	parts := strings.SplitN(operation.Key, ":", 5)
	if len(parts) != 5 || parts[0] != "alerts" || parts[2] == "" || parts[3] == "" || parts[4] == "" {
		return "", "", false
	}
	switch parts[1] {
	case "ensure", "update", "toggle", "delete":
		return parts[2], parts[3], true
	default:
		return "", "", false
	}
}

func (e *Engine) Reconcile(ctx context.Context, input Input) (result Result) {
	result = Result{
		Bindings:      cloneBindings(input.Current),
		Tombstones:    cloneTombstones(input.Tombstones),
		PinnedAdapter: input.PinnedAdapter,
		Statuses:      make(map[string]Status),
	}
	defer func() {
		if input.Manage {
			result.ReleasableDestinations = releasableDestinations(input, result.Bindings)
		}
	}()
	if !input.Manage {
		return result
	}
	if e.Adapter == nil || e.Journal == nil || e.Audit == nil || input.Authorize == nil || input.Organization == "" || input.ProjectSlug == "" || !input.Marker.Matches(input.Marker) {
		result.Statuses[""] = Status{State: StateError, Reason: "InvalidAlertInput", Err: ErrInvalidInput}
		return result
	}

	// Deletions are planned first so same-generation destination cleanup can only run after
	// every referencing managed alert has been removed.
	for _, key := range removedKeys(input.Current, input.Desired) {
		current := input.Current[key]
		if input.AllowedOwnerUIDs != nil && !input.AllowedOwnerUIDs[current.Owner.UID] {
			result.Statuses[key] = Status{State: StateError, Reason: "AlertOwnershipConflict", Err: ErrOwnershipLost}
			continue
		}
		if err := e.deleteOne(ctx, input, key, current); err != nil {
			result.Statuses[key] = Status{State: StateError, Reason: reasonFor(err), Err: err}
			continue
		}
		delete(result.Bindings, key)
		result.Tombstones[key] = true
		result.Statuses[key] = Status{State: StateDeleted, Reason: "AlertDeleted"}
	}

	desiredKeys := sortedDesiredKeys(input.Desired)
	if len(desiredKeys) == 0 {
		return result
	}
	validKeys := make([]string, 0, len(desiredKeys))
	for _, key := range desiredKeys {
		desired := normalize(input.Desired[key])
		if err := validateDesired(key, desired, input.Destinations, input.AllowedOwnerUIDs != nil); err != nil {
			result.Statuses[key] = Status{State: StateError, Reason: reasonFor(err), Err: err}
			continue
		}
		validKeys = append(validKeys, key)
	}
	if len(validKeys) == 0 {
		return result
	}
	capability, err := selectCapability(input, validKeys)
	if err != nil {
		for _, key := range validKeys {
			result.Statuses[key] = Status{State: StateError, Reason: "AlertAdapterUnavailable", Err: err}
		}
		return result
	}
	result.PinnedAdapter = capability.Name

	for _, key := range validKeys {
		desired := normalize(input.Desired[key])
		hash := desiredHash(desired)
		current, found := input.Current[key]
		var next binding.AlertBinding
		if !found {
			next, err = e.ensureOne(ctx, input, capability, key, desired, hash)
		} else {
			next, err = e.updateOne(ctx, input, capability, key, current, desired, hash)
		}
		if err != nil {
			result.Statuses[key] = Status{State: StateError, Reason: reasonFor(err), Err: err}
			continue
		}
		result.Bindings[key] = next
		delete(result.Tombstones, key)
		result.Statuses[key] = Status{State: StateReady, Reason: "AlertReady"}
	}
	return result
}

func (e *Engine) ensureOne(ctx context.Context, input Input, capability Capability, key string, desired Desired, hash string) (binding.AlertBinding, error) {
	var observed Observed
	err := runMutation(ctx, e.Journal, mutation{
		Key: operationKey("ensure", input, key), Kind: "EnsureAlert",
		LocalResource: input.ProjectSlug + "/" + key, Hash: hash,
		Audit: e.Audit, Action: audit.ActionEnsure, Authorize: input.Authorize,
		AllowSupersede: capability.Name == ModernMetricIssueAdapter,
		Apply: func(ctx context.Context) error {
			var applyErr error
			observed, applyErr = e.Adapter.Ensure(ctx, capability.Name, input.Organization, input.ProjectSlug, key, desired, input.Marker)
			if applyErr != nil && capability.Name == ModernMetricIssueAdapter {
				return fmt.Errorf("apply modern ensure for alert %q: %w", key, applyErr)
			}
			return applyErr
		},
		Verify: func(context.Context) (bool, error) {
			if observed.Identity == "" {
				return false, nil
			}
			return verifyObserved(observed, capability.Name, input.Marker, hash, desired.Enabled) == nil, nil
		},
	})
	if err != nil {
		return binding.AlertBinding{}, err
	}
	if err := verifyObserved(observed, capability.Name, input.Marker, hash, desired.Enabled); err != nil {
		return binding.AlertBinding{}, err
	}
	return newBinding(observed, desired), nil
}

func (e *Engine) updateOne(ctx context.Context, input Input, capability Capability, key string, current binding.AlertBinding, desired Desired, hash string) (binding.AlertBinding, error) {
	if current.Owner != desired.Owner || current.Adapter != capability.Name || current.ExternalIdentity == "" || !current.Marker.Matches(input.Marker) {
		return binding.AlertBinding{}, ErrOwnershipLost
	}
	observed, found, err := e.Adapter.Observe(ctx, current.Adapter, input.Organization, input.ProjectSlug, current.ExternalIdentity)
	if current.Adapter == ModernMetricIssueAdapter && (!found || errors.Is(err, ErrModernInvalidState)) {
		// A protected binding is sufficient proof that this operator owns the
		// local alert key, but an interrupted workflow/detector transition can
		// leave its remote pair absent or internally inconsistent. Modern Ensure
		// performs an exact project/key/marker cleanup before recreating the pair.
		return e.ensureOne(ctx, input, capability, key, desired, hash)
	}
	if err != nil {
		return binding.AlertBinding{}, err
	}
	if !found {
		return binding.AlertBinding{}, ErrExternalMissing
	}
	if identityErr := verifyIdentity(observed, current, input.Marker); identityErr != nil {
		if current.Adapter == ModernMetricIssueAdapter && (errors.Is(identityErr, ErrModernInvalidState) || (errors.Is(identityErr, ErrOwnershipLost) && observed.Adapter == current.Adapter && observed.Marker.Matches(input.Marker))) {
			return e.ensureOne(ctx, input, capability, key, desired, hash)
		}
		return binding.AlertBinding{}, identityErr
	}
	// An interrupted Ensure can leave a Submitted journal even after a later reconciliation
	// observes the exact desired alert through its durable binding. Close that intent by fresh
	// read-back before considering updates. Do not re-apply Ensure: the protected identity,
	// ownership marker, desired hash, and enabled state already prove its outcome.
	ensureKey := operationKey("ensure", input, key)
	ensureOperation, ensureFound, err := e.Journal.Load(ctx, ensureKey)
	if err != nil {
		return binding.AlertBinding{}, err
	}
	if ensureFound && ensureOperation.Phase == sentryapi.OperationSubmitted && verifyObserved(observed, capability.Name, input.Marker, hash, desired.Enabled) == nil {
		err = runMutation(ctx, e.Journal, mutation{
			Key: ensureKey, Kind: "EnsureAlert", LocalResource: input.ProjectSlug + "/" + key,
			Hash: hash, Audit: e.Audit, Action: audit.ActionEnsure, Authorize: input.Authorize,
			AllowSupersede: capability.Name == ModernMetricIssueAdapter,
			Apply:          func(context.Context) error { return nil },
			Verify: func(ctx context.Context) (bool, error) {
				fresh, found, verifyErr := e.Adapter.Observe(ctx, current.Adapter, input.Organization, input.ProjectSlug, current.ExternalIdentity)
				if verifyErr != nil || !found {
					return false, verifyErr
				}
				if verifyErr = verifyIdentity(fresh, current, input.Marker); verifyErr != nil {
					return false, verifyErr
				}
				observed = fresh
				return verifyObserved(fresh, capability.Name, input.Marker, hash, desired.Enabled) == nil, nil
			},
		})
		if err != nil {
			return binding.AlertBinding{}, err
		}
	}
	updateKey := operationKey("update", input, key)
	updatePending, err := pendingMutation(ctx, e.Journal, updateKey, hash)
	if err != nil {
		return binding.AlertBinding{}, err
	}
	if observed.DesiredHash != hash || updatePending {
		if !capability.SupportsUpdate {
			return binding.AlertBinding{}, ErrUnsupportedUpdate
		}
		err = runMutation(ctx, e.Journal, mutation{
			Key: updateKey, Kind: "UpdateAlert", LocalResource: input.ProjectSlug + "/" + key,
			Hash: hash, Audit: e.Audit, Action: audit.ActionUpdate, Authorize: input.Authorize,
			Apply: func(ctx context.Context) error {
				var applyErr error
				observed, applyErr = e.Adapter.Update(ctx, current.Adapter, input.Organization, input.ProjectSlug, current.ExternalIdentity, desired)
				return applyErr
			},
			Verify: func(ctx context.Context) (bool, error) {
				fresh, found, verifyErr := e.Adapter.Observe(ctx, current.Adapter, input.Organization, input.ProjectSlug, current.ExternalIdentity)
				if verifyErr != nil || !found {
					return false, verifyErr
				}
				if verifyErr = verifyIdentity(fresh, current, input.Marker); verifyErr != nil {
					return false, verifyErr
				}
				observed = fresh
				return fresh.DesiredHash == hash, nil
			},
		})
		if err != nil {
			return binding.AlertBinding{}, err
		}
	}
	toggleHash := mutationHash(hash, boolString(desired.Enabled))
	toggleKey := operationKey("toggle", input, key)
	togglePending, err := pendingMutation(ctx, e.Journal, toggleKey, toggleHash)
	if err != nil {
		return binding.AlertBinding{}, err
	}
	if observed.Enabled != desired.Enabled || togglePending {
		if !capability.SupportsToggle {
			return binding.AlertBinding{}, ErrAdapterUnavailable
		}
		err = runMutation(ctx, e.Journal, mutation{
			Key: toggleKey, Kind: "ToggleAlert", LocalResource: input.ProjectSlug + "/" + key,
			Hash: toggleHash, Audit: e.Audit, Action: audit.ActionToggle, Authorize: input.Authorize,
			Apply: func(ctx context.Context) error {
				var applyErr error
				observed, applyErr = e.Adapter.SetEnabled(ctx, current.Adapter, input.Organization, input.ProjectSlug, current.ExternalIdentity, desired.Enabled)
				if applyErr == nil && desired.Enabled && current.Adapter == ModernMetricIssueAdapter {
					// A shared modern workflow is split before one detector is disabled. On
					// re-enable, canonicalize the pair again so an identical enabled workflow
					// is reused instead of leaving a permanent one-detector duplicate.
					observed, applyErr = e.Adapter.Update(ctx, current.Adapter, input.Organization, input.ProjectSlug, observed.Identity, desired)
				}
				return applyErr
			},
			Verify: func(ctx context.Context) (bool, error) {
				fresh, found, verifyErr := e.Adapter.Observe(ctx, current.Adapter, input.Organization, input.ProjectSlug, current.ExternalIdentity)
				if verifyErr != nil || !found {
					return false, verifyErr
				}
				if verifyErr = verifyIdentity(fresh, current, input.Marker); verifyErr != nil {
					return false, verifyErr
				}
				observed = fresh
				return fresh.Enabled == desired.Enabled, nil
			},
		})
		if err != nil {
			return binding.AlertBinding{}, err
		}
	}
	if err := verifyObserved(observed, capability.Name, input.Marker, hash, desired.Enabled); err != nil {
		return binding.AlertBinding{}, err
	}
	return newBinding(observed, desired), nil
}

func (e *Engine) deleteOne(ctx context.Context, input Input, key string, current binding.AlertBinding) error {
	if current.ExternalIdentity == "" || current.Adapter == "" || !current.Marker.Matches(input.Marker) {
		return ErrOwnershipLost
	}
	return runMutation(ctx, e.Journal, mutation{
		Key: operationKey("delete", input, key), Kind: "DeleteAlert", LocalResource: input.ProjectSlug + "/" + key,
		Hash:  mutationHash(current.Adapter, current.ExternalIdentity, current.DesiredHash),
		Audit: e.Audit, Action: audit.ActionDelete, Authorize: input.Authorize,
		Apply: func(ctx context.Context) error {
			return e.Adapter.Delete(ctx, current.Adapter, input.Organization, input.ProjectSlug, current.ExternalIdentity, current.Marker)
		},
		Verify: func(ctx context.Context) (bool, error) {
			observed, found, verifyErr := e.Adapter.Observe(ctx, current.Adapter, input.Organization, input.ProjectSlug, current.ExternalIdentity)
			if verifyErr != nil || !found {
				return !found, verifyErr
			}
			if verifyErr = verifyIdentity(observed, current, input.Marker); verifyErr != nil {
				return false, verifyErr
			}
			return false, nil
		},
	})
}

func selectCapability(input Input, keys []string) (Capability, error) {
	candidates := append([]Capability(nil), input.Capabilities...)
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].Name < candidates[j].Name })
	pinned := input.PinnedAdapter
	if pinned == "" {
		for _, key := range keys {
			if current, ok := input.Current[key]; ok {
				if pinned != "" && pinned != current.Adapter {
					return Capability{}, ErrAdapterUnavailable
				}
				pinned = current.Adapter
			}
		}
	}
	for _, candidate := range candidates {
		if pinned != "" && candidate.Name != pinned {
			continue
		}
		compatible := true
		for _, key := range keys {
			// Adapter selection is shared by every alert in the component. Toggle
			// support is intentionally checked per child in updateOne so one
			// unsupported disabled rule cannot make unrelated compatible rules
			// report AlertAdapterUnavailable.
			if !candidate.Triggers[input.Desired[key].Trigger] || (candidate.Name != ModernMetricIssueAdapter && hasGitHubIssueAction(input.Desired[key])) {
				compatible = false
				break
			}
		}
		if compatible {
			return candidate, nil
		}
	}
	return Capability{}, ErrAdapterUnavailable
}

func hasGitHubIssueAction(desired Desired) bool {
	for _, action := range desired.Actions {
		if action.GitHubIssue != nil {
			return true
		}
	}
	return false
}

func validateDesired(key string, desired Desired, destinations map[string]binding.DestinationBinding, requireOwner bool) error {
	if len(key) > 63 || !localKeyPattern.MatchString(key) || (requireOwner && !desired.Owner.Valid()) || len(desired.Notify) > 20 || len(desired.Actions) > 20 {
		return ErrInvalidInput
	}
	if len(desired.Notify) == 0 && len(desired.Actions) == 0 {
		return ErrInvalidInput
	}
	if desired.Issue != nil && desired.Metric != nil {
		return ErrInvalidInput
	}
	if desired.Issue != nil {
		if len(desired.Issue.Triggers) == 0 || desired.WindowMinutes != 0 || desired.Threshold != 0 {
			return ErrInvalidInput
		}
		for _, trigger := range desired.Issue.Triggers {
			counted := trigger.Type == TriggerEventCount || trigger.Type == TriggerUserCount || trigger.Type == TriggerSessions
			if trigger.Type == "" || counted != (trigger.WindowMinutes > 0 && trigger.Threshold > 0) {
				return ErrInvalidInput
			}
		}
	} else if desired.Metric != nil {
		if desired.Metric.IntervalMinutes < 1 || desired.Metric.IntervalMinutes > 1440 || desired.Metric.Detection.Kind == "" {
			return ErrInvalidInput
		}
		if (desired.Metric.Preset == "crash-free-sessions" || desired.Metric.Preset == "crash-free-users") && !crashFreeIntervalSupported(desired.Metric.IntervalMinutes) {
			return ErrInvalidInput
		}
		if (desired.Metric.Preset == "application-metric") != (desired.Metric.ApplicationMetric != nil) {
			return ErrInvalidInput
		}
		if desired.Metric.ApplicationMetric != nil && !validApplicationMetricExpression(*desired.Metric.ApplicationMetric) {
			return ErrInvalidInput
		}
	} else {
		switch desired.Trigger {
		case TriggerFirstSeen, TriggerRegression:
			if desired.WindowMinutes != 0 || desired.Threshold != 0 {
				return ErrInvalidInput
			}
		case TriggerEventCount, TriggerUserCount:
			if desired.WindowMinutes < 1 || desired.WindowMinutes > 1440 || desired.Threshold <= 0 {
				return ErrInvalidInput
			}
		default:
			return ErrInvalidInput
		}
	}
	seen := make(map[string]struct{}, len(desired.Notify))
	for _, name := range desired.Notify {
		if _, duplicate := seen[name]; duplicate {
			return ErrInvalidInput
		}
		seen[name] = struct{}{}
		destination, ok := destinations[name]
		if !ok || destination.State != "Active" {
			return &DestinationUnavailableError{Name: name}
		}
	}
	for _, action := range desired.Actions {
		selected := 0
		if action.Destination != "" {
			selected++
			destination, ok := destinations[action.Destination]
			if !ok || destination.State != "Active" {
				return &DestinationUnavailableError{Name: action.Destination}
			}
		}
		if action.EmailTarget != "" {
			selected++
		}
		if action.GitHubIssue != nil {
			selected++
			github := action.GitHubIssue
			if desired.Issue == nil || github.PayloadVersion != 2 || (github.Provider != "github" && github.Provider != "github_enterprise") || github.IntegrationName == "" || github.RepositoryName == "" || len(github.Labels) > 20 {
				return ErrInvalidInput
			}
		}
		if selected != 1 {
			return ErrInvalidInput
		}
	}
	return nil
}

func crashFreeIntervalSupported(minutes int32) bool {
	switch minutes {
	case 30, 60, 120, 240, 720, 1440:
		return true
	default:
		return false
	}
}

var applicationMetricValuePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.:/-]{0,127}$`)
var applicationMetricUnitPattern = regexp.MustCompile(`^[A-Za-z0-9_.:/-]{0,32}$`)

func validApplicationMetricExpression(expression ApplicationMetricExpressionDesired) bool {
	if !validApplicationMetricTerm(expression.Left) || ((expression.Operator == "") != (expression.Right == nil)) {
		return false
	}
	if expression.Right == nil {
		return true
	}
	if !map[string]bool{"add": true, "subtract": true, "multiply": true, "divide": true}[expression.Operator] {
		return false
	}
	return validApplicationMetricTerm(*expression.Right)
}

func validApplicationMetricTerm(term ApplicationMetricTermDesired) bool {
	if !applicationMetricValuePattern.MatchString(term.Name) || !applicationMetricUnitPattern.MatchString(term.Unit) {
		return false
	}
	allowed := map[string]map[string]bool{
		"counter":      {"sum": true, "per-second": true, "per-minute": true},
		"gauge":        {"count": true, "sum": true, "avg": true, "min": true, "max": true, "per-second": true, "per-minute": true},
		"distribution": {"count": true, "sum": true, "avg": true, "min": true, "max": true, "p50": true, "p75": true, "p90": true, "p95": true, "p99": true, "per-second": true, "per-minute": true},
	}
	return allowed[term.Type][term.Aggregation]
}

func metricAggregate(trigger Trigger) (string, bool) {
	switch trigger {
	case TriggerEventCount:
		return "count()", true
	case TriggerUserCount:
		return "count_unique(user)", true
	default:
		return "", false
	}
}

func normalize(desired Desired) Desired {
	desired.Notify = append([]string(nil), desired.Notify...)
	sort.Strings(desired.Notify)
	if desired.Issue != nil {
		copyIssue := *desired.Issue
		copyIssue.Triggers = append([]IssueTriggerDesired(nil), desired.Issue.Triggers...)
		sort.Slice(copyIssue.Triggers, func(i, j int) bool {
			if copyIssue.Triggers[i].Type != copyIssue.Triggers[j].Type {
				return copyIssue.Triggers[i].Type < copyIssue.Triggers[j].Type
			}
			if copyIssue.Triggers[i].WindowMinutes != copyIssue.Triggers[j].WindowMinutes {
				return copyIssue.Triggers[i].WindowMinutes < copyIssue.Triggers[j].WindowMinutes
			}
			return copyIssue.Triggers[i].Threshold < copyIssue.Triggers[j].Threshold
		})
		copyIssue.Filters = append([]IssueFilterDesired(nil), desired.Issue.Filters...)
		desired.Issue = &copyIssue
	}
	desired.Actions = append([]ActionDesired(nil), desired.Actions...)
	return desired
}

func desiredHash(desired Desired) string {
	canonical := normalize(desired)
	canonical.Owner = binding.ChildOwner{}
	canonical.Enabled = false
	payload, _ := json.Marshal(canonical)
	digest := sha256.Sum256(payload)
	return hex.EncodeToString(digest[:])
}

func verifyIdentity(observed Observed, current binding.AlertBinding, marker binding.Marker) error {
	identityMatches := observed.Identity == current.ExternalIdentity
	if !identityMatches && observed.Adapter == ModernMetricIssueAdapter && current.Adapter == ModernMetricIssueAdapter {
		previous, previousErr := parseModernIdentity(current.ExternalIdentity)
		next, nextErr := parseModernIdentity(observed.Identity)
		identityMatches = previousErr == nil && nextErr == nil && previous.Detector == next.Detector && previous.SharedDetector == next.SharedDetector
	}
	if !identityMatches || observed.Adapter != current.Adapter || !observed.Marker.Matches(marker) {
		return ErrOwnershipLost
	}
	return nil
}

func verifyObserved(observed Observed, adapter string, marker binding.Marker, hash string, enabled bool) error {
	if observed.Identity == "" || observed.Adapter != adapter || !observed.Marker.Matches(marker) {
		return ErrOwnershipLost
	}
	if observed.DesiredHash != hash || observed.Enabled != enabled {
		return ErrInvalidInput
	}
	return nil
}

func newBinding(observed Observed, desired Desired) binding.AlertBinding {
	result := binding.AlertBinding{
		Owner:   desired.Owner,
		Adapter: observed.Adapter, ExternalIdentity: observed.Identity, Trigger: string(desired.Trigger),
		DesiredHash: observed.DesiredHash, Enabled: observed.Enabled,
		Destinations: destinationReferences(desired), Marker: observed.Marker,
	}
	if observed.Adapter == ModernMetricIssueAdapter {
		if identity, err := parseModernIdentity(observed.Identity); err == nil {
			result.DetectorIdentity = identity.Detector
			result.WorkflowIdentity = identity.Workflow
			result.DetectorHash = observed.DesiredHash
			result.WorkflowHash = modernWorkflowHash(desired)
		}
	}
	return result
}

func reasonFor(err error) string {
	// The dynamic-capability probe deliberately wraps the safe API error so logs
	// retain the failed operation and HTTP status. Classify the capability first:
	// otherwise a self-hosted Seer proxy failure is reported as an unactionable
	// generic server error even though no detector mutation was attempted.
	if errors.Is(err, ErrModernDynamicUnavailable) {
		return "DynamicDetectionUnavailable"
	}
	var apiErr *sentryapi.APIError
	if sentryapi.AsAPIError(err, &apiErr) {
		return map[sentryapi.ErrorKind]string{
			sentryapi.ErrorInvalid:          "AlertSpecRejected",
			sentryapi.ErrorUnauthorized:     "AlertCredentialsRejected",
			sentryapi.ErrorPermissionDenied: "AlertPermissionDenied",
			sentryapi.ErrorNotFound:         "AlertDependencyNotFound",
			sentryapi.ErrorConflict:         "AlertConflict",
			sentryapi.ErrorRateLimited:      "AlertRateLimited",
			sentryapi.ErrorServer:           "AlertServerError",
			sentryapi.ErrorTimeout:          "AlertAPITimeout",
			sentryapi.ErrorTransport:        "AlertTransportError",
			sentryapi.ErrorDecode:           "AlertResponseInvalid",
		}[apiErr.Kind]
	}
	var destinationErr *DestinationUnavailableError
	if errors.As(err, &destinationErr) {
		return "AlertDestinationUnavailable"
	}
	switch {
	case errors.Is(err, ErrOwnershipLost):
		return "AlertOwnershipLost"
	case errors.Is(err, ErrExternalMissing):
		return "AlertMissing"
	case errors.Is(err, ErrUnsupportedUpdate):
		return "AlertUpdateUnsupported"
	case errors.Is(err, ErrAdapterUnavailable):
		return "AlertAdapterUnavailable"
	case errors.Is(err, ErrJournalConflict):
		return "AlertIntentConflict"
	case errors.Is(err, ErrMutationUnverified):
		return "AlertVerificationFailed"
	case errors.Is(err, ErrAuditUnavailable):
		return "AlertAuditUnavailable"
	case errors.Is(err, ErrModernInvalidState):
		return "AlertRemoteStateInvalid"
	case errors.Is(err, binding.ErrInvalidRecord):
		return "AlertProtectedStateInvalid"
	case errors.Is(err, ErrInvalidInput):
		return "InvalidAlert"
	default:
		return "AlertOperationFailed"
	}
}

func sortedDesiredKeys(desired map[string]Desired) []string {
	keys := make([]string, 0, len(desired))
	for key := range desired {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func removedKeys(current map[string]binding.AlertBinding, desired map[string]Desired) []string {
	keys := make([]string, 0, len(current))
	for key := range current {
		if _, ok := desired[key]; !ok {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

func cloneBindings(source map[string]binding.AlertBinding) map[string]binding.AlertBinding {
	result := make(map[string]binding.AlertBinding, len(source))
	for key, value := range source {
		value.Destinations = append([]string(nil), value.Destinations...)
		result[key] = value
	}
	return result
}

func cloneTombstones(source map[string]bool) map[string]bool {
	result := make(map[string]bool, len(source))
	for key, value := range source {
		result[key] = value
	}
	return result
}

func releasableDestinations(input Input, remaining map[string]binding.AlertBinding) []string {
	referenced := make(map[string]bool)
	for _, desired := range input.Desired {
		for _, name := range destinationReferences(desired) {
			referenced[name] = true
		}
	}
	for _, current := range remaining {
		for _, name := range current.Destinations {
			referenced[name] = true
		}
	}
	requested := make(map[string]bool, len(input.DestinationCleanup))
	for _, name := range input.DestinationCleanup {
		if name != "" && !referenced[name] {
			requested[name] = true
		}
	}
	result := make([]string, 0, len(requested))
	for name := range requested {
		result = append(result, name)
	}
	sort.Strings(result)
	return result
}

func destinationReferences(desired Desired) []string {
	seen := make(map[string]bool, len(desired.Notify)+len(desired.Actions))
	for _, name := range desired.Notify {
		if name != "" {
			seen[name] = true
		}
	}
	for _, action := range desired.Actions {
		if action.Destination != "" {
			seen[action.Destination] = true
		}
	}
	result := make([]string, 0, len(seen))
	for name := range seen {
		result = append(result, name)
	}
	sort.Strings(result)
	return result
}

func operationKey(kind string, input Input, key string) string {
	return operationPrefix(kind, input.Organization, input.ProjectSlug) + key

}

func operationPrefix(kind, organization, projectSlug string) string {
	return "alerts:" + kind + ":" + organization + ":" + projectSlug + ":"
}

func mutationHash(values ...string) string {
	payload, _ := json.Marshal(values)
	digest := sha256.Sum256(payload)
	return hex.EncodeToString(digest[:])
}

func boolString(value bool) string {
	if value {
		return "true"
	}
	return "false"
}
