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

package controller

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	sentryconfigurationv1alpha1 "github.com/Ultrafenrir/sentry-kubernetes-operator/api/v1alpha1"
	alertsruntime "github.com/Ultrafenrir/sentry-kubernetes-operator/internal/alerts"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/binding"
	clientkeyruntime "github.com/Ultrafenrir/sentry-kubernetes-operator/internal/clientkey"
	codemappingruntime "github.com/Ultrafenrir/sentry-kubernetes-operator/internal/codemapping"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/destination"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/dsn"
	projectruntime "github.com/Ultrafenrir/sentry-kubernetes-operator/internal/project"
	projectaccessruntime "github.com/Ultrafenrir/sentry-kubernetes-operator/internal/projectaccess"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/sentryapi"
	settingsruntime "github.com/Ultrafenrir/sentry-kubernetes-operator/internal/settings"
	symbolsourceruntime "github.com/Ultrafenrir/sentry-kubernetes-operator/internal/symbolsource"
)

func TestAlertPolicyFailureMessageNamesSelectionAndRecovery(t *testing.T) {
	project := &sentryconfigurationv1alpha1.SentryProject{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout", Namespace: "payments"},
		Spec:       sentryconfigurationv1alpha1.SentryProjectSpec{Sentry: "company", AlertPolicy: "missing-policy"},
	}
	message := alertPolicyFailureMessage(project, "AlertPolicyNotFound")
	if !strings.Contains(message, `"missing-policy"`) || !strings.Contains(message, "spec.alertPolicy") || !strings.Contains(message, "Create it or remove it") || !strings.Contains(message, "finalizer") {
		t.Fatalf("not-found message = %q", message)
	}
	project.Spec.AlertPolicy = ""
	project.Spec.AlertPolicies = []string{"second", "first"}
	message = alertPolicyFailureMessage(project, "AlertPolicySentryMismatch")
	if !strings.Contains(message, `"first, second"`) || !strings.Contains(message, "spec.alertPolicies") || !strings.Contains(message, `"company"`) {
		t.Fatalf("mismatch message = %q", message)
	}
}

func TestMissingConnectionNamesReferenceAndRecovery(t *testing.T) {
	reason, message := connectionResolutionFailure("company-sentry", apierrors.NewNotFound(schema.GroupResource{Group: "sentryconfiguration.io", Resource: "sentryconnections"}, "company-sentry"))
	if reason != "SentryConnectionNotFound" {
		t.Fatalf("reason = %q", reason)
	}
	for _, expected := range []string{`SentryConnection "company-sentry"`, "spec.sentry", "Create or restore", "protected remote identity"} {
		if !strings.Contains(message, expected) {
			t.Fatalf("message %q does not contain %q", message, expected)
		}
	}
}

func TestModernCapabilitiesIncludeSessionPercentageIssueTrigger(t *testing.T) {
	spec := sentryconfigurationv1alpha1.SentryConnectionSpec{Compatibility: &sentryconfigurationv1alpha1.ConnectionCompatibility{Alerts: sentryconfigurationv1alpha1.AlertCompatibilitySentry26}}
	capabilities := alertCapabilities(spec)
	if len(capabilities) != 1 || !capabilities[0].Triggers[alertsruntime.TriggerSessions] {
		t.Fatalf("modern capabilities = %#v, session-percentage trigger is missing", capabilities)
	}
}

func TestExpectedProjectFailuresUseConciseLogs(t *testing.T) {
	actionableReasons := []projectruntime.ErrorReason{
		projectruntime.ReasonProjectAlreadyExists,
		projectruntime.ReasonOwnershipConflict,
		projectruntime.ReasonOwnershipLost,
		projectruntime.ReasonConnectionStandby,
		projectruntime.ReasonProjectStandby,
		projectruntime.ReasonRevisionFenced,
		projectruntime.ReasonRevisionConflict,
		projectruntime.ReasonExternalDeleted,
		projectruntime.ReasonPrimaryTeamImmutable,
		projectruntime.ReasonCreationOutcomeUnknown,
	}
	for _, reason := range actionableReasons {
		if !projectFailureIsActionable(&projectruntime.Error{Reason: reason}) {
			t.Fatalf("%s should use a concise actionable log", reason)
		}
	}
	if projectFailureIsActionable(&projectruntime.Error{Reason: projectruntime.ReasonInvalidState}) {
		t.Fatal("invalid protected state must remain an error log")
	}
	for _, kind := range []sentryapi.ErrorKind{
		sentryapi.ErrorUnauthorized,
		sentryapi.ErrorPermissionDenied,
		sentryapi.ErrorNotFound,
		sentryapi.ErrorInvalid,
		sentryapi.ErrorConflict,
		sentryapi.ErrorRateLimited,
	} {
		if !projectFailureIsActionable(&sentryapi.APIError{Kind: kind, Operation: "test"}) {
			t.Fatalf("%s should use a concise actionable log", kind)
		}
	}
	for _, kind := range []sentryapi.ErrorKind{sentryapi.ErrorServer, sentryapi.ErrorTimeout, sentryapi.ErrorTransport, sentryapi.ErrorDecode} {
		if projectFailureIsActionable(&sentryapi.APIError{Kind: kind, Operation: "test"}) {
			t.Fatalf("%s should remain an error log", kind)
		}
	}
}

func TestReadOnlyProjectStatusDefersComponentsWithoutFalseInvalidReasons(t *testing.T) {
	project := &sentryconfigurationv1alpha1.SentryProject{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout", Namespace: "payments", Generation: 7},
		Spec: sentryconfigurationv1alpha1.SentryProjectSpec{
			Sentry: "company", Team: "payments",
			Settings:       &sentryconfigurationv1alpha1.ProjectSettings{Behavior: &sentryconfigurationv1alpha1.BehaviorSettings{}},
			GrantAccess:    &sentryconfigurationv1alpha1.ProjectGrantAccess{Teams: []string{"backend"}},
			IssueOwnership: &sentryconfigurationv1alpha1.IssueOwnershipSpec{},
		},
		Status: sentryconfigurationv1alpha1.SentryProjectStatus{
			DSNSecret: "sentry-dsn", DSNClientKey: "Default",
			ClientKeys: map[string]sentryconfigurationv1alpha1.ClientKeyStatus{"browser": {State: "Ready", Reason: "ClientKeyReady"}},
		},
	}
	effective := project.DeepCopy()
	effective.Spec.AlertPolicies = []string{"backend-alerts"}
	effective.Spec.Alerts = &map[string]sentryconfigurationv1alpha1.AlertSpec{"new-errors": {}}
	connection := &sentryconfigurationv1alpha1.SentryConnection{Spec: sentryconfigurationv1alpha1.SentryConnectionSpec{
		Ownership: &sentryconfigurationv1alpha1.ConnectionOwnership{Role: sentryconfigurationv1alpha1.ConnectionRoleStandby},
	}}

	setReadOnlyProjectStatus(project, effective, connection, projectruntime.Result{
		Origin: binding.OriginManaged, AccessMode: binding.AccessReadOnly, ProjectURL: "https://sentry.example/projects/checkout",
	})

	for _, conditionType := range []string{"AlertPolicyReady", "DSNReady", "SettingsReady", "IssueOwnershipReady", "GrantAccessReady", "AlertsReady"} {
		condition := meta.FindStatusCondition(project.Status.Conditions, conditionType)
		if condition == nil || condition.Status != metav1.ConditionUnknown || condition.Reason != "ReadOnly" {
			t.Fatalf("%s condition = %#v, want Unknown/ReadOnly", conditionType, condition)
		}
	}
	for _, conditionType := range []string{"ClientKeysReady", "SymbolSourcesReady", "CodeMappingsReady", "NotificationTargetsReady"} {
		condition := meta.FindStatusCondition(project.Status.Conditions, conditionType)
		if condition == nil || condition.Status != metav1.ConditionUnknown || condition.Reason != "NotApplicable" {
			t.Fatalf("%s condition = %#v, want Unknown/NotApplicable", conditionType, condition)
		}
	}
	projectReady := meta.FindStatusCondition(project.Status.Conditions, "ProjectReady")
	ready := meta.FindStatusCondition(project.Status.Conditions, "Ready")
	if projectReady == nil || projectReady.Status != metav1.ConditionTrue || projectReady.Reason != "ProjectReadOnly" {
		t.Fatalf("ProjectReady = %#v", projectReady)
	}
	if ready == nil || ready.Status != metav1.ConditionFalse || ready.Reason != "ConnectionStandby" {
		t.Fatalf("Ready = %#v", ready)
	}
	if project.Status.DSNSecret != "sentry-dsn" || project.Status.DSNClientKey != "Default" || project.Status.ClientKeys["browser"].State != "Ready" {
		t.Fatalf("safe previously observed status was cleared: %#v", project.Status)
	}
}

func TestMergeAlertBindingAfterConflictPreservesUnrelatedState(t *testing.T) {
	previous := binding.ProjectBinding{
		Project: binding.ProjectReference{UID: "project-uid"}, Connection: "sentry", Installation: "operator", Organization: "org", Slug: "checkout", ExternalIdentity: "42",
		PinnedAdapters: map[string]string{"alerts": "legacy", "clientKeys": "keys-v1"},
		Alerts:         map[string]binding.AlertBinding{"errors": {ExternalIdentity: "10"}},
		AppliedHashes:  map[string]string{"settings": "old"},
	}
	latest := previous
	latest.PinnedAdapters = map[string]string{"alerts": "legacy", "clientKeys": "keys-v2"}
	latest.AppliedHashes = map[string]string{"settings": "new"}
	next := previous
	next.Alerts = map[string]binding.AlertBinding{"errors": {ExternalIdentity: "10", DesiredHash: "updated"}}

	merged, ok := mergeAlertBindingAfterConflict(previous, latest, next)
	if !ok {
		t.Fatal("expected unrelated concurrent update to be mergeable")
	}
	if merged.AppliedHashes["settings"] != "new" || merged.PinnedAdapters["clientKeys"] != "keys-v2" {
		t.Fatalf("unrelated state was overwritten: %#v", merged)
	}
	if merged.Alerts["errors"].DesiredHash != "updated" || merged.PinnedAdapters["alerts"] != "legacy" {
		t.Fatalf("alert state was not applied: %#v", merged)
	}
}

func TestMergeAlertBindingAfterConflictRejectsConcurrentAlertWriter(t *testing.T) {
	previous := binding.ProjectBinding{
		Project: binding.ProjectReference{UID: "project-uid"}, Connection: "sentry", Installation: "operator", Organization: "org", Slug: "checkout", ExternalIdentity: "42",
		Alerts: map[string]binding.AlertBinding{"errors": {ExternalIdentity: "10", DesiredHash: "old"}},
	}
	latest := previous
	latest.Alerts = map[string]binding.AlertBinding{"errors": {ExternalIdentity: "10", DesiredHash: "concurrent"}}
	next := previous
	next.Alerts = map[string]binding.AlertBinding{"errors": {ExternalIdentity: "10", DesiredHash: "desired"}}

	if _, ok := mergeAlertBindingAfterConflict(previous, latest, next); ok {
		t.Fatal("expected concurrent alert state to remain protected")
	}
}

func TestComponentFailureMessagesNameTheBrokenLocalObject(t *testing.T) {
	destinationResult := destination.Result{Statuses: map[string]destination.Status{
		"pagerDuty/Missing Service": {State: destination.StateUnresolved, Reason: "ReferenceNotFound", Err: errors.New("not found")},
	}}
	_, _, destinationMessage := destinationCondition(true, destinationResult, errors.New("not found"))
	if !strings.Contains(destinationMessage, "pagerDuty/Missing Service (ReferenceNotFound)") {
		t.Fatalf("destination message = %q", destinationMessage)
	}

	alertResult := alertsruntime.Result{Statuses: map[string]alertsruntime.Status{
		"error-volume": {State: alertsruntime.StateError, Reason: "InvalidAlert", Err: errors.New("invalid")},
	}}
	_, _, alertMessage := alertCondition(true, alertResult, errors.New("invalid"))
	if !strings.Contains(alertMessage, "error-volume (InvalidAlert)") {
		t.Fatalf("alert message = %q", alertMessage)
	}

	apiResult := alertsruntime.Result{Statuses: map[string]alertsruntime.Status{
		"new-errors": {State: alertsruntime.StateError, Reason: "AlertSpecRejected", Err: &sentryapi.APIError{Kind: sentryapi.ErrorInvalid, StatusCode: http.StatusBadRequest, Operation: "create-legacy-alert"}},
	}}
	_, _, apiMessage := alertCondition(true, apiResult, apiResult.Err())
	if !strings.Contains(apiMessage, "new-errors (AlertSpecRejected; create-legacy-alert; HTTP 400)") {
		t.Fatalf("alert API message = %q", apiMessage)
	}

	destinationStatus := alertsruntime.Status{State: alertsruntime.StateError, Reason: "AlertDestinationUnavailable", Err: &alertsruntime.DestinationUnavailableError{Name: "pagerDuty/Missing Service"}}
	if message := safeAlertStatusMessage(destinationStatus); !strings.Contains(message, `"pagerDuty/Missing Service"`) || !strings.Contains(message, "spec.notificationTargets") {
		t.Fatalf("alert destination message = %q", message)
	}

	dynamicStatus := alertsruntime.Status{State: alertsruntime.StateError, Reason: "DynamicDetectionUnavailable", Err: errors.Join(
		alertsruntime.ErrModernDynamicUnavailable,
		&sentryapi.APIError{Kind: sentryapi.ErrorServer, StatusCode: http.StatusBadGateway, Operation: "probe-dynamic-detection"},
	)}
	if message := safeAlertStatusMessage(dynamicStatus); !strings.Contains(message, "working Seer backend") || !strings.Contains(message, "static or change detection") || !strings.Contains(message, "no detector mutation") {
		t.Fatalf("dynamic detection message = %q", message)
	}
}

func TestProjectAccessFailureNamesTheTeam(t *testing.T) {
	err := &projectaccessruntime.TeamMutationError{Team: "missing-team", Action: "grant", Err: &sentryapi.APIError{Kind: sentryapi.ErrorNotFound, StatusCode: http.StatusNotFound}}
	_, reason, message := projectAccessCondition(true, err)
	if reason != string(sentryapi.ErrorNotFound) || !strings.Contains(message, `"missing-team"`) || !strings.Contains(message, "Team Read") {
		t.Fatalf("reason=%q message=%q", reason, message)
	}
}

func TestIssueOwnershipFailureNamesUnavailableTeam(t *testing.T) {
	status, reason, message := issueOwnershipCondition(true, &issueOwnershipTeamUnavailableError{Team: "missing-team", Err: errors.New("project access failed")})
	if status != "False" || reason != "IssueOwnershipTeamUnavailable" || !strings.Contains(message, `team "missing-team"`) || !strings.Contains(message, "spec.grantAccess.teams") {
		t.Fatalf("condition=%s/%s message=%q", status, reason, message)
	}
}

func TestSettingsSecretFailureNamesTheExactInput(t *testing.T) {
	inputErr := &projectSecretInputError{Namespace: "payments", Name: "sentry-project-inputs", Key: "security-token"}
	result := settingsruntime.Result{Security: settingsruntime.Component{Managed: true, Err: inputErr}}
	_, reason, message := settingsCondition(true, result, result.Err())
	if reason != "ProjectInputUnavailable" || !strings.Contains(message, "payments/sentry-project-inputs") || !strings.Contains(message, `"security-token"`) {
		t.Fatalf("reason=%q message=%q", reason, message)
	}
}

func TestSettingsVerificationFailureNamesTheExactFields(t *testing.T) {
	err := &settingsruntime.VerificationError{Fields: []string{"spec.settings.behavior.releaseAutoCreation"}}
	result := settingsruntime.Result{Behavior: settingsruntime.Component{Managed: true, Err: err}}
	_, reason, message := settingsCondition(true, result, result.Err())
	if reason != "SettingsVerificationFailed" || !strings.Contains(message, "spec.settings.behavior.releaseAutoCreation") || !strings.Contains(message, "accepted") {
		t.Fatalf("reason=%q message=%q", reason, message)
	}
}

func TestProtectedChildFailuresNameTheExactSpecKey(t *testing.T) {
	clientResult := clientkeyruntime.Result{Statuses: map[string]clientkeyruntime.Status{
		"browser": {Err: clientkeyruntime.ErrExternalMissing},
	}}
	_, _, clientMessage := clientKeysCondition(true, clientResult, clientResult.Err())
	if !strings.Contains(clientMessage, "spec.clientKeys[browser] (ClientKeyMissing)") {
		t.Fatalf("client key message=%q", clientMessage)
	}

	symbolResult := symbolsourceruntime.Result{Statuses: map[string]symbolsourceruntime.Status{
		"release-symbols": {Err: &symbolSourceInputError{Source: "release-symbols", Namespace: "payments", Name: "sentry-project-inputs", Key: "s3-secret-key", Err: errSymbolSourceSecret}},
	}}
	_, _, symbolMessage := symbolSourcesCondition(true, symbolResult, symbolResult.Err())
	if !strings.Contains(symbolMessage, "spec.symbolSources[release-symbols] (SymbolSourceSecretUnavailable)") || !strings.Contains(symbolMessage, "payments/sentry-project-inputs") || !strings.Contains(symbolMessage, `"s3-secret-key"`) {
		t.Fatalf("symbol source message=%q", symbolMessage)
	}

	mappingResult := codemappingruntime.Result{Statuses: map[string]codemappingruntime.Status{
		"checkout": {Reason: "CodeMappingCatalogMissing", Err: &codeMappingCatalogError{Mapping: "checkout", Integration: "missing-installation", Repository: "missing-repository"}},
	}}
	_, _, mappingMessage := codeMappingsCondition(true, mappingResult, mappingResult.Err())
	if !strings.Contains(mappingMessage, "spec.codeMappings[checkout] (CodeMappingCatalogMissing)") || !strings.Contains(mappingMessage, `integration "missing-installation" repository "missing-repository"`) {
		t.Fatalf("code mapping message=%q", mappingMessage)
	}

	_, _, mappingAPIMessage := codeMappingsCondition(true, codemappingruntime.Result{Statuses: map[string]codemappingruntime.Status{
		"checkout": {Reason: "CodeMappingOperationFailed", Err: &sentryapi.APIError{Kind: sentryapi.ErrorServer, StatusCode: 500, Operation: "fetch-codeowners"}},
	}}, &sentryapi.APIError{Kind: sentryapi.ErrorServer, StatusCode: 500, Operation: "fetch-codeowners"})
	if !strings.Contains(mappingAPIMessage, `spec.codeMappings[checkout] (CodeMappingOperationFailed); Sentry API operation "fetch-codeowners" returned ServerError (HTTP 500)`) {
		t.Fatalf("code mapping API message=%q", mappingAPIMessage)
	}
}

func TestDSNFailureExplainsAmbiguousKeyRemediation(t *testing.T) {
	_, reason, message := dsnCondition(true, false, dsn.ErrKeyAmbiguous)
	if reason != "DSNKeyAmbiguous" || !strings.Contains(message, "spec.existingClientKey.name") {
		t.Fatalf("reason=%q message=%q", reason, message)
	}
}
