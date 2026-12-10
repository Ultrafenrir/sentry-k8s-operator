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

package alerts

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/binding"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/sentryapi"
)

func detectorPayload(name, workflowID string, desired Desired) modernDetectorPayload {
	payload, err := (&ModernHTTPAdapter{}).detectorPayloadContext(context.Background(), "", name, workflowID, desired)
	if err != nil {
		panic(err)
	}
	return payload
}

func TestModernHTTPAdapterFullMetricIssueLifecycle(t *testing.T) {
	t.Parallel()

	remote := &modernTestRemote{staleWorkflowDetectorIDs: true}
	server := httptest.NewTLSServer(http.HandlerFunc(remote.serveHTTP))
	defer server.Close()
	adapter := &ModernHTTPAdapter{
		Client: modernTestClient(t, server),
		Destinations: map[string]binding.DestinationBinding{
			"chat": {Kind: "slack", State: "Active", IntegrationIdentity: "12", ResourceIdentity: "C123", ResourceName: "incidents"},
			"page": {Kind: "pagerduty", State: "Active", IntegrationIdentity: "34", ResourceIdentity: "567", ResourceName: "checkout"},
		},
	}
	marker := binding.Marker{Origin: "managed", Owner: "payments", ManagedBy: "sko"}
	desired := Desired{Trigger: TriggerEventCount, WindowMinutes: 5, Threshold: 200, Enabled: true, Notify: []string{"chat", "page"}}

	created, err := adapter.Ensure(context.Background(), ModernMetricIssueAdapter, "company", "checkout", "errors", desired, marker)
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if created.Adapter != ModernMetricIssueAdapter || created.Marker != marker || created.DesiredHash != desiredHash(normalize(desired)) || !created.Enabled {
		t.Fatalf("created = %#v", created)
	}
	identity, err := parseModernIdentity(created.Identity)
	if err != nil || identity != (modernIdentity{Detector: "202", Workflow: "101"}) {
		t.Fatalf("identity=%#v err=%v", identity, err)
	}
	if remote.workflowPosts != 1 || remote.detectorPosts != 1 {
		t.Fatalf("create calls workflow=%d detector=%d", remote.workflowPosts, remote.detectorPosts)
	}
	if got := remote.lastWorkflow.ActionFilters[0].Actions; len(got) != 2 || got[0].Type != "slack" || got[0].IntegrationID != 12 || got[0].Config["targetIdentifier"] != "C123" || got[1].Type != "pagerduty" {
		t.Fatalf("actions = %#v", got)
	}
	if got := remote.lastDetector; got.DataSources[0].Aggregate != "count()" || got.DataSources[0].TimeWindow != 300 || numericValue(got.ConditionGroup.Conditions[0].Comparison) != 200 || !reflect.DeepEqual(got.WorkflowIDs, []string{"101"}) {
		t.Fatalf("detector payload = %#v", got)
	}

	// Ensure is marker-idempotent and recovers the existing pair without another POST.
	recovered, err := adapter.Ensure(context.Background(), ModernMetricIssueAdapter, "company", "checkout", "errors", desired, marker)
	if err != nil || recovered.Identity != created.Identity || remote.workflowPosts != 1 || remote.detectorPosts != 1 {
		t.Fatalf("recovered=%#v err=%v posts=%d/%d", recovered, err, remote.workflowPosts, remote.detectorPosts)
	}

	updatedDesired := desired
	updatedDesired.Threshold = 250
	updated, err := adapter.Update(context.Background(), ModernMetricIssueAdapter, "company", "checkout", created.Identity, updatedDesired)
	if err != nil || updated.Identity != created.Identity || updated.DesiredHash != desiredHash(normalize(updatedDesired)) {
		t.Fatalf("updated=%#v err=%v", updated, err)
	}
	if remote.workflowPuts != 1 || remote.detectorPuts != 1 || numericValue(remote.lastDetector.ConditionGroup.Conditions[0].Comparison) != 250 {
		t.Fatalf("update calls=%d/%d payload=%#v", remote.workflowPuts, remote.detectorPuts, remote.lastDetector)
	}

	disabled, err := adapter.SetEnabled(context.Background(), ModernMetricIssueAdapter, "company", "checkout", created.Identity, false)
	if err != nil || disabled.Enabled || remote.workflowToggles != 1 || remote.detectorToggles != 1 {
		t.Fatalf("disabled=%#v err=%v toggles=%d/%d", disabled, err, remote.workflowToggles, remote.detectorToggles)
	}
	foreignMarker := binding.Marker{Origin: "managed", Owner: "other", ManagedBy: "sko"}
	if err := adapter.Delete(context.Background(), ModernMetricIssueAdapter, "company", "checkout", created.Identity, foreignMarker); !errors.Is(err, ErrModernInvalidState) {
		t.Fatalf("foreign marker delete error = %v", err)
	}
	if remote.detectorDeletes != 0 || remote.workflowDeletes != 0 {
		t.Fatal("foreign marker caused a delete")
	}
	if err := adapter.Delete(context.Background(), ModernMetricIssueAdapter, "company", "checkout", created.Identity, marker); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	_, found, err := adapter.Observe(context.Background(), ModernMetricIssueAdapter, "company", "checkout", created.Identity)
	if err != nil || found || remote.detectorDeletes != 1 || remote.workflowDeletes != 1 {
		t.Fatalf("post-delete found=%v err=%v deletes=%d/%d", found, err, remote.detectorDeletes, remote.workflowDeletes)
	}
}

func TestDetectorMatchIgnoresSentryEventTypeOrder(t *testing.T) {
	t.Parallel()

	expected := modernDetectorPayload{
		Name: "errors", Type: "metric_issue", Enabled: true,
		DataSources: []modernDataSource{{
			Dataset: "events", Query: "is:unresolved", Aggregate: "count()", TimeWindow: 300,
			EventTypes: []string{"error", "default"},
		}},
		ConditionGroup: modernConditionGroup{LogicType: "any"},
		Config:         map[string]any{"detectionType": "static"},
		WorkflowIDs:    []string{"2"},
	}
	actual := modernDetectorResponse{
		Name: "errors", Type: "metric_issue", Enabled: true,
		ConditionGroup: &modernConditionGroup{LogicType: "any"},
		Config:         map[string]any{"detectionType": "static"},
		WorkflowIDs:    []string{"2"},
		DataSources:    []modernDataSourceResponse{{}},
	}
	actual.DataSources[0].QueryObj.SnubaQuery.Dataset = "events"
	actual.DataSources[0].QueryObj.SnubaQuery.Query = "is:unresolved"
	actual.DataSources[0].QueryObj.SnubaQuery.Aggregate = "count()"
	actual.DataSources[0].QueryObj.SnubaQuery.TimeWindow = 300
	actual.DataSources[0].QueryObj.SnubaQuery.EventTypes = []string{"default", "error"}

	if !detectorMatches(expected, actual) {
		t.Fatal("eventTypes order must not create false detector drift")
	}
	actual.DataSources[0].QueryObj.SnubaQuery.EventTypes = []string{"default", "transaction"}
	if detectorMatches(expected, actual) {
		t.Fatal("different eventTypes must still be detected")
	}
}

func TestSharedIssueWorkflowDeletionRequiresExclusiveDetectorLink(t *testing.T) {
	t.Parallel()
	if !workflowExclusiveToDetector(modernWorkflowResponse{DetectorIDs: []string{"issue-stream"}}, "issue-stream") {
		t.Fatal("exclusive workflow was rejected")
	}
	if workflowExclusiveToDetector(modernWorkflowResponse{DetectorIDs: []string{"issue-stream", "other-project"}}, "issue-stream") {
		t.Fatal("shared workflow was accepted for deletion")
	}
}

func TestWorkflowCleanupPreservesCrossProjectDetectorLink(t *testing.T) {
	t.Parallel()
	deleted := false
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		switch {
		case request.Method == http.MethodGet && request.URL.Path == "/api/0/organizations/company/workflows/101/":
			writeJSON(w, modernWorkflowResponse{ID: "101", DetectorIDs: []string{"999"}})
		case request.Method == http.MethodGet && request.URL.Path == "/api/0/organizations/company/detectors/":
			writeJSON(w, []modernDetectorResponse{{ID: "999", ProjectID: "other-project", WorkflowIDs: []string{"101"}}})
		case request.Method == http.MethodDelete && request.URL.Path == "/api/0/organizations/company/workflows/101/":
			deleted = true
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, request)
		}
	}))
	defer server.Close()
	adapter := &ModernHTTPAdapter{Client: modernTestClient(t, server)}
	if err := adapter.deleteWorkflowIfUnlinked(context.Background(), "company", "101"); err != nil {
		t.Fatal(err)
	}
	if deleted {
		t.Fatal("cross-project linked workflow was deleted")
	}
}

func TestSupersededIssueCleanupPreservesMultiDetectorWorkflow(t *testing.T) {
	t.Parallel()
	marker := binding.Marker{Origin: "managed", Owner: "payments", ManagedBy: "sko"}
	oldName, err := formatModernName("checkout", "errors", strings.Repeat("a", 64), marker)
	if err != nil {
		t.Fatal(err)
	}
	deleted := false
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		switch {
		case request.Method == http.MethodGet && request.URL.Path == "/api/0/organizations/company/detectors/":
			writeJSON(w, []modernDetectorResponse{})
		case request.Method == http.MethodGet && request.URL.Path == "/api/0/organizations/company/workflows/":
			writeJSON(w, []modernWorkflowResponse{{ID: "101", Name: oldName, DetectorIDs: []string{"202", "999"}}})
		case request.Method == http.MethodDelete:
			deleted = true
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, request)
		}
	}))
	defer server.Close()
	adapter := &ModernHTTPAdapter{Client: modernTestClient(t, server)}
	if err := adapter.cleanupSuperseded(context.Background(), "company", "checkout", "errors", marker, "current-detector", "current-workflow", true); err != nil {
		t.Fatal(err)
	}
	if deleted {
		t.Fatal("multi-detector superseded issue workflow was deleted")
	}
}

func TestModernHTTPAdapterRendersUserCountAggregate(t *testing.T) {
	t.Parallel()
	adapter := &ModernHTTPAdapter{Client: &sentryapi.Client{}, Destinations: map[string]binding.DestinationBinding{
		"page": {Kind: "pagerduty", State: "Active", IntegrationIdentity: "34", ResourceIdentity: "567", ResourceName: "checkout"},
	}}
	desired := Desired{Trigger: TriggerUserCount, WindowMinutes: 10, Threshold: 50, Enabled: true, Notify: []string{"page"}}
	if err := adapter.validate(ModernMetricIssueAdapter, "checkout", "affected-users", desired); err != nil {
		t.Fatalf("user-count desired state rejected: %v", err)
	}
	payload := detectorPayload("affected-users", "101", desired)
	if payload.DataSources[0].Aggregate != "count_unique(tags[sentry:user])" {
		t.Fatalf("detector payload=%#v", payload)
	}
}

func TestModernCountedIssueKeysValidateAndFormatOwnedNames(t *testing.T) {
	t.Parallel()

	adapter := &ModernHTTPAdapter{Client: &sentryapi.Client{}}
	marker := binding.Marker{Origin: "managed", Owner: "sko-live", ManagedBy: "acceptance"}
	for _, test := range []struct {
		key     string
		trigger Trigger
		window  int32
		count   float64
	}{
		{key: "trigger-event-count", trigger: TriggerEventCount, window: 5, count: 10},
		{key: "trigger-user-count", trigger: TriggerUserCount, window: 15, count: 4},
	} {
		desired := Desired{Trigger: test.trigger, Issue: &IssueDesired{Triggers: []IssueTriggerDesired{{Type: test.trigger, WindowMinutes: test.window, Threshold: test.count}}}, Enabled: true, Actions: []ActionDesired{{EmailTarget: "team", EmailTeam: "sko-live"}}}
		if err := adapter.validate(ModernMetricIssueAdapter, "destination-transition", test.key, desired); err != nil {
			t.Fatalf("validate %s: %v", test.key, err)
		}
		if _, err := formatModernName("destination-transition", test.key, strings.Repeat("a", 64), marker); err != nil {
			t.Fatalf("format %s: %v", test.key, err)
		}
	}
}

func TestModernPayloadRendersTypedIssueAndDynamicMetric(t *testing.T) {
	t.Parallel()
	adapter := &ModernHTTPAdapter{Client: &sentryapi.Client{}, Destinations: map[string]binding.DestinationBinding{
		"page": {Kind: "pagerduty", State: "Active", IntegrationIdentity: "34", ResourceIdentity: "567", ResourceName: "checkout"},
	}}
	issue := Desired{
		Issue:   &IssueDesired{TriggerMatch: "any", FilterMatch: "all", Triggers: []IssueTriggerDesired{{Type: TriggerFirstSeen}, {Type: TriggerResolved}}, Filters: []IssueFilterDesired{{Type: "priority", Operator: "gte", Value: "high"}}},
		Actions: []ActionDesired{{Destination: "page", PagerDutySeverity: "critical"}, {Status: "resolved", EmailTarget: "suggested-assignees"}}, Enabled: true, ThrottleMinutes: 10,
	}
	workflow, err := adapter.workflowPayload(context.Background(), "company", "issue", issue, []string{"4"})
	if err != nil {
		t.Fatal(err)
	}
	if len(workflow.Triggers.Conditions) != 2 || workflow.Config["frequency"] != int32(10) || len(workflow.ActionFilters) != 2 || workflow.ActionFilters[0].Actions[0].Data["priority"] != "critical" || workflow.ActionFilters[1].LogicType != "any-short" || workflow.ActionFilters[1].Conditions[1].Type != "issue_resolution_change" || workflow.ActionFilters[1].Conditions[1].Comparison != 1 || !reflect.DeepEqual(workflow.DetectorIDs, []string{"4"}) {
		t.Fatalf("workflow=%#v", workflow)
	}
	metric := Desired{Metric: &MetricDesired{Preset: "logs", IntervalMinutes: 5, Detection: DetectionDesired{Kind: "dynamic", Responsiveness: "high", AnomalyDirection: "both"}}, Enabled: true}
	detector := detectorPayload("logs", "101", metric)
	if detector.DataSources[0].QueryType != 1 || detector.DataSources[0].Dataset != "events_analytics_platform" || detector.DataSources[0].Aggregate != "count(message)" || len(detector.ConditionGroup.Conditions) != 1 || detector.ConditionGroup.Conditions[0].Type != "anomaly_detection" || detector.Config["detectionType"] != "dynamic" {
		t.Fatalf("detector=%#v", detector)
	}
}

func TestModernPayloadRendersCrashFreeQueryType(t *testing.T) {
	t.Parallel()

	desired := Desired{Metric: &MetricDesired{
		Preset:          "crash-free-sessions",
		IntervalMinutes: 30,
		Detection:       DetectionDesired{Kind: "static", Direction: "below", High: 99.5},
	}, Enabled: true}
	detector := detectorPayload("crash-free-sessions", "101", desired)
	if detector.DataSources[0].QueryType != 2 || detector.DataSources[0].Dataset != "metrics" || detector.DataSources[0].Aggregate != "percentage(sessions_crashed, sessions) AS _crash_rate_alert_aggregate" {
		t.Fatalf("detector=%#v", detector)
	}
}

func TestModernPayloadRendersSuggestedAssigneeEmailFallback(t *testing.T) {
	t.Parallel()

	adapter := &ModernHTTPAdapter{Client: &sentryapi.Client{}}
	action, err := adapter.emailAction(context.Background(), "company", ActionDesired{EmailTarget: "suggested-assignees"})
	if err != nil {
		t.Fatal(err)
	}
	if action.Type != "email" || action.Config["targetType"] != "issue_owners" || action.Config["targetIdentifier"] != "" || action.Data["fallthroughType"] != "ActiveMembers" {
		t.Fatalf("action=%#v", action)
	}
}

func TestModernPayloadRendersCatalogBoundGitHubIssue(t *testing.T) {
	t.Parallel()

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.Path != "/api/0/organizations/company/integrations/" || request.URL.Query().Get("providerKey") != "github" {
			http.NotFound(w, request)
			return
		}
		writeJSON(w, []map[string]any{{"id": "42", "name": "SKO local source fixture"}})
	}))
	defer server.Close()
	adapter := &ModernHTTPAdapter{Client: modernTestClient(t, server)}
	desired := Desired{
		Issue: &IssueDesired{Triggers: []IssueTriggerDesired{{Type: TriggerFirstSeen}}},
		Actions: []ActionDesired{{GitHubIssue: &GitHubIssueActionDesired{
			PayloadVersion: 2, Provider: "github", IntegrationName: "SKO local source fixture", RepositoryName: "sko/local-repository",
			Labels: []string{"operator", "accepted"}, Assignee: "sko-bot",
		}}},
	}
	filters, err := adapter.actionFilters(context.Background(), "company", desired)
	if err != nil {
		t.Fatal(err)
	}
	action := filters[0].Actions[0]
	additional := action.Data["additional_fields"].(map[string]any)
	formFields := action.Data["dynamic_form_fields"].([]any)
	if action.Type != "github" || action.IntegrationID != 42 || additional["repo"] != "sko/local-repository" || additional["assignee"] != "sko-bot" || action.Config["targetType"] != "specific" || len(formFields) != 3 {
		t.Fatalf("action=%#v", action)
	}
	assigneeField := formFields[1].(map[string]any)
	if assigneeField["url"] != "/extensions/github/search/company/42/" || assigneeField["prefetch"] != true {
		t.Fatalf("assignee field=%#v", assigneeField)
	}
	responseData := map[string]any{"additionalFields": additional, "dynamicFormFields": formFields}
	if !modernActionDataMatches("github", action.Data, responseData) {
		t.Fatalf("response data did not match: %#v", responseData)
	}
}

func TestModernPayloadEncodesPercentChangeAsSentryRatios(t *testing.T) {
	t.Parallel()
	medium := float64(25)
	resolve := float64(5)

	above := detectorPayload("growth", "101", Desired{Metric: &MetricDesired{
		Preset: "logs", IntervalMinutes: 5,
		Detection: DetectionDesired{Kind: "change", Direction: "above", High: 50, Medium: &medium, Resolve: &resolve, CompareMinutes: 60},
	}, Enabled: true})
	conditions := above.ConditionGroup.Conditions
	if len(conditions) != 3 || conditions[0].Type != "gt" || conditions[0].Comparison != float64(150) || conditions[1].Comparison != float64(125) || conditions[2].Type != "lte" || conditions[2].Comparison != float64(105) {
		t.Fatalf("above conditions=%#v", conditions)
	}

	below := detectorPayload("drop", "102", Desired{Metric: &MetricDesired{
		Preset: "logs", IntervalMinutes: 5,
		Detection: DetectionDesired{Kind: "change", Direction: "below", High: 50, Medium: &medium, Resolve: &resolve, CompareMinutes: 60},
	}, Enabled: true})
	conditions = below.ConditionGroup.Conditions
	if len(conditions) != 3 || conditions[0].Type != "lt" || conditions[0].Comparison != float64(50) || conditions[1].Comparison != float64(75) || conditions[2].Type != "gte" || conditions[2].Comparison != float64(95) {
		t.Fatalf("below conditions=%#v", conditions)
	}
}

func TestModernHTTPAdapterConvergesIgnoredDisabledDetectorCreate(t *testing.T) {
	t.Parallel()

	remote := &modernTestRemote{forceDetectorOnCreate: true}
	server := httptest.NewTLSServer(http.HandlerFunc(remote.serveHTTP))
	defer server.Close()
	adapter := &ModernHTTPAdapter{Client: modernTestClient(t, server), Destinations: map[string]binding.DestinationBinding{
		"page": {Kind: "pagerduty", State: "Active", IntegrationIdentity: "34", ResourceIdentity: "567", ResourceName: "checkout"},
	}}
	desired := Desired{Trigger: TriggerEventCount, WindowMinutes: 5, Threshold: 20, Enabled: false, Notify: []string{"page"}}
	observed, err := adapter.Ensure(context.Background(), ModernMetricIssueAdapter, "company", "checkout", "disabled", desired, binding.Marker{Origin: "managed", Owner: "payments", ManagedBy: "sko"})
	if err != nil || observed.Enabled || remote.workflowToggles != 1 || remote.detectorToggles != 1 {
		t.Fatalf("disabled create=%#v err=%v toggles=%d/%d", observed, err, remote.workflowToggles, remote.detectorToggles)
	}
}

func TestModernHTTPAdapterRecoversLostDetectorCreateResponse(t *testing.T) {
	t.Parallel()

	remote := &modernTestRemote{loseDetectorResponseOnce: true}
	server := httptest.NewTLSServer(http.HandlerFunc(remote.serveHTTP))
	defer server.Close()
	adapter := &ModernHTTPAdapter{Client: modernTestClient(t, server), Destinations: map[string]binding.DestinationBinding{
		"chat": {Kind: "slack", State: "Active", IntegrationIdentity: "12", ResourceIdentity: "C123", ResourceName: "incidents"},
	}}
	marker := binding.Marker{Origin: "managed", Owner: "payments", ManagedBy: "sko"}
	desired := Desired{Trigger: TriggerEventCount, WindowMinutes: 5, Threshold: 200, Enabled: true, Notify: []string{"chat"}}

	recovered, err := adapter.Ensure(context.Background(), ModernMetricIssueAdapter, "company", "checkout", "errors", desired, marker)
	if err != nil || recovered.Identity == "" || remote.workflowPosts != 1 || remote.detectorPosts != 1 {
		t.Fatalf("recovered=%#v err=%v posts=%d/%d", recovered, err, remote.workflowPosts, remote.detectorPosts)
	}
}

func TestModernHTTPAdapterRejectsPartialDetectorAfterAmbiguousCreate(t *testing.T) {
	t.Parallel()

	remote := &modernTestRemote{loseDetectorResponseOnce: true, dropConditionGroup: true}
	server := httptest.NewTLSServer(http.HandlerFunc(remote.serveHTTP))
	defer server.Close()
	adapter := &ModernHTTPAdapter{Client: modernTestClient(t, server)}
	desired := Desired{Metric: &MetricDesired{Preset: "error-count", IntervalMinutes: 5, Detection: DetectionDesired{Kind: "dynamic", Responsiveness: "medium", AnomalyDirection: "both"}}, Enabled: true}

	_, err := adapter.Ensure(context.Background(), ModernMetricIssueAdapter, "company", "checkout", "dynamic", desired, binding.Marker{Origin: "managed", Owner: "payments", ManagedBy: "sko"})
	if err == nil || remote.detectorPosts != 1 {
		t.Fatalf("partial ambiguous create err=%v detectorPosts=%d", err, remote.detectorPosts)
	}
}

func TestModernHTTPAdapterProbesDynamicBackendBeforeMutation(t *testing.T) {
	t.Parallel()

	remote := &modernTestRemote{seerUnavailable: true}
	server := httptest.NewTLSServer(http.HandlerFunc(remote.serveHTTP))
	defer server.Close()
	adapter := &ModernHTTPAdapter{Client: modernTestClient(t, server)}
	desired := Desired{Metric: &MetricDesired{Preset: "error-count", IntervalMinutes: 5, Detection: DetectionDesired{Kind: "dynamic", Responsiveness: "medium", AnomalyDirection: "both"}}, Enabled: true}

	_, err := adapter.Ensure(context.Background(), ModernMetricIssueAdapter, "company", "checkout", "dynamic", desired, binding.Marker{Origin: "managed", Owner: "payments", ManagedBy: "sko"})
	if !errors.Is(err, ErrModernDynamicUnavailable) || remote.seerProbes != 1 || remote.workflowPosts != 0 || remote.detectorPosts != 0 {
		t.Fatalf("err=%v probes=%d posts=%d/%d", err, remote.seerProbes, remote.workflowPosts, remote.detectorPosts)
	}
}

func TestModernHTTPAdapterProbesDynamicBackendBeforeUpdate(t *testing.T) {
	t.Parallel()

	remote := &modernTestRemote{seerUnavailable: true}
	server := httptest.NewTLSServer(http.HandlerFunc(remote.serveHTTP))
	defer server.Close()
	adapter := &ModernHTTPAdapter{Client: modernTestClient(t, server)}
	desired := Desired{Metric: &MetricDesired{Preset: "error-count", IntervalMinutes: 5, Detection: DetectionDesired{Kind: "dynamic", Responsiveness: "medium", AnomalyDirection: "both"}}, Enabled: true}

	_, err := adapter.Update(context.Background(), ModernMetricIssueAdapter, "company", "checkout", `{"detector":"202","workflow":"101"}`, desired)
	if !errors.Is(err, ErrModernDynamicUnavailable) || remote.seerProbes != 1 || remote.workflowPuts != 0 || remote.detectorPuts != 0 {
		t.Fatalf("err=%v probes=%d puts=%d/%d", err, remote.seerProbes, remote.workflowPuts, remote.detectorPuts)
	}
}

type modernTestRemote struct {
	workflowExists                                                     bool
	detectorExists                                                     bool
	workflowName                                                       string
	detectorName                                                       string
	workflowOn                                                         bool
	detectorOn                                                         bool
	lastWorkflow                                                       modernWorkflowPayload
	lastDetector                                                       modernDetectorPayload
	workflowPosts, detectorPosts, workflowPuts, detectorPuts           int
	workflowToggles, detectorToggles, workflowDeletes, detectorDeletes int
	loseDetectorResponseOnce                                           bool
	forceDetectorOnCreate                                              bool
	dropConditionGroup                                                 bool
	staleWorkflowDetectorIDs                                           bool
	seerUnavailable                                                    bool
	seerProbes                                                         int
}

func (r *modernTestRemote) serveHTTP(w http.ResponseWriter, request *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	path := request.URL.Path
	switch {
	case request.Method == http.MethodGet && path == "/api/0/seer/models/":
		r.seerProbes++
		if r.seerUnavailable {
			http.Error(w, `{"detail":"Failed to fetch models from Seer"}`, http.StatusBadGateway)
			return
		}
		writeJSON(w, map[string]any{"models": []string{"acceptance-model"}})
	case request.Method == http.MethodGet && path == "/api/0/organizations/company/workflows/":
		if !r.workflowExists {
			writeJSON(w, []any{})
			return
		}
		writeJSON(w, []any{r.workflowResponse()})
	case request.Method == http.MethodGet && path == "/api/0/organizations/company/detectors/":
		if !r.detectorExists {
			writeJSON(w, []any{})
			return
		}
		writeJSON(w, []any{r.detectorResponse()})
	case request.Method == http.MethodGet && path == "/api/0/organizations/company/workflows/101/":
		if !r.workflowExists {
			http.NotFound(w, request)
			return
		}
		writeJSON(w, r.workflowResponse())
	case request.Method == http.MethodGet && path == "/api/0/organizations/company/detectors/202/":
		if !r.detectorExists {
			http.NotFound(w, request)
			return
		}
		writeJSON(w, r.detectorResponse())
	case request.Method == http.MethodPost && path == "/api/0/organizations/company/workflows/":
		r.workflowPosts++
		if json.NewDecoder(request.Body).Decode(&r.lastWorkflow) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		r.workflowExists, r.workflowName, r.workflowOn = true, r.lastWorkflow.Name, r.lastWorkflow.Enabled
		w.WriteHeader(http.StatusCreated)
		writeJSON(w, r.workflowResponse())
	case request.Method == http.MethodPost && path == "/api/0/organizations/company/projects/checkout/detectors/":
		r.detectorPosts++
		if json.NewDecoder(request.Body).Decode(&r.lastDetector) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		r.detectorExists, r.detectorName, r.detectorOn = true, r.lastDetector.Name, r.lastDetector.Enabled
		if r.forceDetectorOnCreate {
			r.detectorOn = true
		}
		if r.loseDetectorResponseOnce {
			r.loseDetectorResponseOnce = false
			connection, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = connection.Close()
				return
			}
		}
		w.WriteHeader(http.StatusCreated)
		writeJSON(w, r.detectorResponse())
	case request.Method == http.MethodPut && path == "/api/0/organizations/company/workflows/101/":
		r.workflowPuts++
		_ = json.NewDecoder(request.Body).Decode(&r.lastWorkflow)
		r.workflowName, r.workflowOn = r.lastWorkflow.Name, r.lastWorkflow.Enabled
		writeJSON(w, r.workflowResponse())
	case request.Method == http.MethodPut && path == "/api/0/organizations/company/detectors/202/":
		r.detectorPuts++
		_ = json.NewDecoder(request.Body).Decode(&r.lastDetector)
		r.detectorName, r.detectorOn = r.lastDetector.Name, r.lastDetector.Enabled
		writeJSON(w, r.detectorResponse())
	case request.Method == http.MethodPut && path == "/api/0/organizations/company/workflows/" && request.URL.Query().Get("id") == "101":
		r.workflowToggles++
		var body struct {
			Enabled bool `json:"enabled"`
		}
		_ = json.NewDecoder(request.Body).Decode(&body)
		r.workflowOn = body.Enabled
		writeJSON(w, r.workflowResponse())
	case request.Method == http.MethodPut && path == "/api/0/organizations/company/detectors/" && request.URL.Query().Get("id") == "202":
		r.detectorToggles++
		var body struct {
			Enabled bool `json:"enabled"`
		}
		_ = json.NewDecoder(request.Body).Decode(&body)
		r.detectorOn = body.Enabled
		writeJSON(w, r.detectorResponse())
	case request.Method == http.MethodDelete && path == "/api/0/organizations/company/detectors/202/":
		r.detectorDeletes++
		r.detectorExists = false
		w.WriteHeader(http.StatusNoContent)
	case request.Method == http.MethodDelete && path == "/api/0/organizations/company/workflows/101/":
		r.workflowDeletes++
		r.workflowExists = false
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, fmt.Sprintf("unexpected %s %s?%s", request.Method, path, request.URL.RawQuery), http.StatusNotFound)
	}
}

func (r *modernTestRemote) workflowResponse() modernWorkflowResponse {
	detectors := []string{}
	if r.detectorExists || r.staleWorkflowDetectorIDs {
		detectors = []string{"202"}
	}
	response := modernWorkflowResponse{}
	payload, _ := json.Marshal(r.lastWorkflow)
	_ = json.Unmarshal(payload, &response)
	response.ID, response.Name, response.Enabled, response.DetectorIDs = "101", r.workflowName, r.workflowOn, detectors
	return response
}

func (r *modernTestRemote) detectorResponse() modernDetectorResponse {
	workflows := []string{}
	if r.workflowExists {
		workflows = []string{"101"}
	}
	conditionGroup := r.lastDetector.ConditionGroup
	dataSources := make([]modernDataSourceResponse, len(r.lastDetector.DataSources))
	for index, source := range r.lastDetector.DataSources {
		dataSources[index].QueryObj.SnubaQuery.Dataset = source.Dataset
		dataSources[index].QueryObj.SnubaQuery.Query = source.Query
		dataSources[index].QueryObj.SnubaQuery.Aggregate = source.Aggregate
		dataSources[index].QueryObj.SnubaQuery.TimeWindow = source.TimeWindow
		dataSources[index].QueryObj.SnubaQuery.Environment = source.Environment
		dataSources[index].QueryObj.SnubaQuery.EventTypes = source.EventTypes
	}
	var owner *modernDetectorOwnerResponse
	if r.lastDetector.Owner != nil {
		parts := strings.SplitN(*r.lastDetector.Owner, ":", 2)
		owner = &modernDetectorOwnerResponse{Type: parts[0], ID: parts[1]}
	}
	response := modernDetectorResponse{
		ID: "202", ProjectID: "9", Name: r.detectorName, Type: "metric_issue", Enabled: r.detectorOn,
		Config: r.lastDetector.Config, ConditionGroup: &conditionGroup, DataSources: dataSources,
		WorkflowIDs: workflows, Description: r.lastDetector.Description, Owner: owner,
	}
	if r.dropConditionGroup {
		response.ConditionGroup = nil
	}
	return response
}

func modernTestClient(t *testing.T, server *httptest.Server) *sentryapi.Client {
	t.Helper()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	client, err := sentryapi.NewClient(sentryapi.Config{BaseURL: server.URL, Token: "token", CABundle: ca})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func writeJSON(w http.ResponseWriter, value any) { _ = json.NewEncoder(w).Encode(value) }

func numericValue(value any) float64 {
	switch typed := value.(type) {
	case float64:
		return typed
	case int:
		return float64(typed)
	case int64:
		return float64(typed)
	default:
		return 0
	}
}
