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

	projectruntime "github.com/Ultrafenrir/sentry-kubernetes-operator/internal/project"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/sentryapi"
)

func TestClassifyProjectCreateFailures(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		err        error
		wantReason string
		wantText   string
	}{
		{
			name:       "permission denied",
			err:        &sentryapi.APIError{Kind: sentryapi.ErrorPermissionDenied, StatusCode: 403, Operation: "create-project"},
			wantReason: "ProjectPermissionDenied",
			wantText:   "Project Read & Write",
		},
		{
			name:       "team unavailable",
			err:        &sentryapi.APIError{Kind: sentryapi.ErrorNotFound, StatusCode: 404, Operation: "create-project"},
			wantReason: "ProjectTeamNotFoundOrInaccessible",
			wantText:   `team "payments"`,
		},
		{
			name:       "ambiguous timeout",
			err:        &projectruntime.Error{Reason: projectruntime.ReasonCreationOutcomeUnknown},
			wantReason: "ProjectCreationVerificationPending",
			wantText:   "retry only after",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			failure := classifyProjectReconcileFailure(test.err, "payments")
			if failure.reason != test.wantReason || !strings.Contains(failure.message, test.wantText) {
				t.Fatalf("failure = %#v, want reason %q and message containing %q", failure, test.wantReason, test.wantText)
			}
		})
	}
}
