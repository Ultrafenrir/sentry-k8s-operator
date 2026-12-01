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
	"strings"
	"testing"

	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/binding"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/sentryapi"
)

func TestMonitorProjectFailuresAreActionable(t *testing.T) {
	tests := []struct {
		err     error
		reason  string
		message string
	}{
		{errMonitorProjectDeleting, "ProjectDeleting", "deleting"},
		{errMonitorProjectNotReady, "ProjectNotReady", "Ready condition"},
		{binding.ErrNotFound, "ProjectNotReady", "Ready condition"},
		{errMonitorProjectNotManaged, "ProjectNotManaged", "accessMode Manage"},
		{errMonitorConnectionNotReady, "ConnectionNotReady", "credential, organization, or network"},
		{errMonitorProtectedStateMismatch, "ProtectedStateMismatch", "no Sentry mutation"},
	}
	for _, test := range tests {
		if got := monitorReason(test.err); got != test.reason {
			t.Errorf("monitorReason(%v) = %q, want %q", test.err, got, test.reason)
		}
		if got := monitorProjectFailureMessage(test.err); !strings.Contains(got, test.message) {
			t.Errorf("monitorProjectFailureMessage(%v) = %q, want substring %q", test.err, got, test.message)
		}
	}
}

func TestMonitorInputFailuresNameTheBrokenReference(t *testing.T) {
	ownerErr := &monitorOwnerTeamNotFoundError{Team: "missing-team"}
	if got := monitorReason(ownerErr); got != "OwnerTeamNotFound" || !strings.Contains(monitorOperationFailureMessage(ownerErr, "Cron Monitor"), "missing-team") {
		t.Fatalf("owner failure reason=%q message=%q", got, monitorOperationFailureMessage(ownerErr, "Cron Monitor"))
	}
	inputErr := &monitorSecretInputError{Input: "header X-Test", Key: "missing-key"}
	message := monitorOperationFailureMessage(inputErr, "Uptime Monitor")
	if got := monitorReason(inputErr); got != "InputUnavailable" || !strings.Contains(message, "missing-key") || !strings.Contains(message, "sentry-uptime-inputs") {
		t.Fatalf("input failure reason=%q message=%q", got, message)
	}
}

func TestMonitorServerFailureMessageIsActionableAndBodyFree(t *testing.T) {
	err := &sentryapi.APIError{
		Kind:       sentryapi.ErrorServer,
		StatusCode: 500,
		Operation:  "update-uptime-monitor",
	}
	message := monitorOperationFailureMessage(err, "Uptime Monitor")
	for _, fragment := range []string{"update-uptime-monitor", "ServerError", "HTTP 500", "compatibility profile"} {
		if !strings.Contains(message, fragment) {
			t.Fatalf("message %q does not contain %q", message, fragment)
		}
	}
	if !monitorFailureIsActionable(err) {
		t.Fatal("an HTTP server response must produce a concise actionable transition log")
	}
}

func TestUptimeEnvironmentDefaultsToProduction(t *testing.T) {
	if got := normalizedUptimeEnvironment(""); got != "production" {
		t.Fatalf("default environment = %q", got)
	}
	if got := normalizedUptimeEnvironment("staging"); got != "staging" {
		t.Fatalf("configured environment = %q", got)
	}
}

func TestUptimeCompatibilityFailureNamesFieldConnectionAndProfiles(t *testing.T) {
	message := uptimeCompatibilityFailureMessage("legacy", "24.7.1")
	for _, fragment := range []string{"SentryConnection.spec.compatibility.alerts", "legacy", "24.7.1", "26.10.1", "no Sentry mutation"} {
		if !strings.Contains(message, fragment) {
			t.Fatalf("message %q does not contain %q", message, fragment)
		}
	}
}

func TestUptimeCompatibilityMismatchNamesProfileAndOperation(t *testing.T) {
	apiErr := &sentryapi.APIError{Kind: sentryapi.ErrorNotFound, StatusCode: 404, Operation: "list-uptime-monitors"}
	err := classifyUptimeCompatibilityFailure(apiErr, "sentry-24", "26.10.1")
	if reason := monitorReason(err); reason != "UptimeAPIUnavailable" {
		t.Fatalf("reason = %q", reason)
	}
	message := monitorOperationFailureMessage(err, "Uptime Monitor")
	for _, expected := range []string{"sentry-24", "26.10.1", "list-uptime-monitors", "24.7.1"} {
		if !strings.Contains(message, expected) {
			t.Fatalf("message %q does not contain %q", message, expected)
		}
	}
	if !monitorFailureIsActionable(err) {
		t.Fatal("compatibility mismatch should use a concise actionable log")
	}

	objectErr := &sentryapi.APIError{Kind: sentryapi.ErrorNotFound, StatusCode: 404, Operation: "get-uptime-monitor"}
	if got := classifyUptimeCompatibilityFailure(objectErr, "sentry-24", "26.10.1"); got != objectErr {
		t.Fatal("an object-level 404 was incorrectly classified as an unavailable API")
	}
}

func TestExpectedMonitorAPIFailuresUseConciseLogs(t *testing.T) {
	for _, kind := range []sentryapi.ErrorKind{
		sentryapi.ErrorUnauthorized,
		sentryapi.ErrorPermissionDenied,
		sentryapi.ErrorNotFound,
		sentryapi.ErrorInvalid,
		sentryapi.ErrorConflict,
		sentryapi.ErrorRateLimited,
		sentryapi.ErrorServer,
	} {
		if !monitorFailureIsActionable(&sentryapi.APIError{Kind: kind, Operation: "test"}) {
			t.Fatalf("%s should use a concise actionable log", kind)
		}
	}
	for _, kind := range []sentryapi.ErrorKind{sentryapi.ErrorTimeout, sentryapi.ErrorTransport, sentryapi.ErrorDecode} {
		if monitorFailureIsActionable(&sentryapi.APIError{Kind: kind, Operation: "test"}) {
			t.Fatalf("%s should remain an error log", kind)
		}
	}
}
