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
	"reflect"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/event"

	sentryv1alpha1 "github.com/Ultrafenrir/sentry-kubernetes-operator/api/v1alpha1"
)

func TestConditionLogSummaryIsDeterministicAndBounded(t *testing.T) {
	conditions := []metav1.Condition{
		{Type: "Ready", Status: metav1.ConditionTrue, Reason: "ProjectVerified", Message: "must not be logged"},
		{Type: "AlertsReady", Status: metav1.ConditionFalse, Reason: "AlertFailed", Message: "must not be logged"},
		{Type: "OwnershipReady", Status: metav1.ConditionUnknown, Reason: "NotConfigured", Message: "must not be logged"},
	}
	want := []string{"AlertsReady=False/AlertFailed", "Ready=True/ProjectVerified"}
	if got := conditionLogSummary(conditions); !reflect.DeepEqual(got, want) {
		t.Fatalf("conditionLogSummary() = %#v, want %#v", got, want)
	}
}

func TestProjectStateCountsExposeOnlyAggregateStates(t *testing.T) {
	statuses := map[string]sentryv1alpha1.AlertStatus{
		"first":  {State: "Ready", Reason: "AlertReady"},
		"second": {State: "Ready", Reason: "AlertReady"},
		"third":  {State: "Error", Reason: "AlertFailed"},
	}
	want := map[string]int{"Ready": 2, "Error": 1}
	if got := projectAlertStateCounts(statuses); !reflect.DeepEqual(got, want) {
		t.Fatalf("projectAlertStateCounts() = %#v, want %#v", got, want)
	}
}

func TestReconciliationStateAndFalseConditionCount(t *testing.T) {
	ready := &metav1.Condition{Type: "Ready", Status: metav1.ConditionFalse, Reason: "DestinationNotFound"}
	if got := reconciliationState(true, false, ready, nil); got != "Blocked" {
		t.Fatalf("reconciliationState() = %q", got)
	}
	conditions := []metav1.Condition{
		*ready,
		{Type: "ProjectReady", Status: metav1.ConditionTrue},
		{Type: "NotificationTargetsReady", Status: metav1.ConditionFalse},
		{Type: "AlertsReady", Status: metav1.ConditionFalse},
	}
	if got := falseConditionCount(conditions, "Ready", "ProjectReady"); got != 2 {
		t.Fatalf("falseConditionCount() = %d, want 2", got)
	}
}

func TestReconciliationTransitionLogIsDeduplicatedAcrossWatchRace(t *testing.T) {
	now := time.Now()
	object := &sentryv1alpha1.SentryProject{ObjectMeta: metav1.ObjectMeta{UID: "project-log-dedupe", Generation: 7}}
	ready := &metav1.Condition{Type: "Ready", Status: metav1.ConditionFalse, Reason: "TeamNotFound", Message: "team payments is unavailable"}
	if !claimReconcileTransitionLog(object, ready, now) {
		t.Fatal("first transition log was suppressed")
	}
	if claimReconcileTransitionLog(object, ready, now.Add(time.Second)) {
		t.Fatal("duplicate transition log was not suppressed")
	}
	object.Generation++
	if !claimReconcileTransitionLog(object, ready, now.Add(2*time.Second)) {
		t.Fatal("new-generation transition log was suppressed")
	}
	object.Generation--
	if !claimReconcileTransitionLog(object, ready, now.Add(reconcileTransitionLogDedupeWindow+time.Second)) {
		t.Fatal("transition log was not admitted after the dedupe window")
	}
}

func TestMonitorLogOutcomeDoesNotReuseStaleReadyConditionDuringDeletion(t *testing.T) {
	t.Parallel()
	ready := &metav1.Condition{Type: "Ready", Status: metav1.ConditionTrue, Reason: "MonitorReady", Message: "stale ready message"}
	reason, message := monitorLogOutcome(ready, true, false, ctrl.Result{RequeueAfter: time.Second}, nil)
	if reason != "DeletionVerificationPending" || !strings.Contains(message, "30-second") {
		t.Fatalf("pending deletion outcome = %q, %q", reason, message)
	}
	reason, _ = monitorLogOutcome(ready, true, false, ctrl.Result{}, nil)
	if reason != "DeletionVerified" {
		t.Fatalf("verified deletion reason = %q", reason)
	}
	reason, _ = monitorLogOutcome(ready, true, true, ctrl.Result{}, nil)
	if reason != "RetentionReleased" {
		t.Fatalf("retained deletion reason = %q", reason)
	}
}

func TestPrimaryResourcePredicateSuppressesStatusOnlyUpdates(t *testing.T) {
	predicate := primaryResourcePredicate()
	oldProject := &sentryv1alpha1.SentryProject{ObjectMeta: metav1.ObjectMeta{Name: "checkout", Generation: 3}}
	newProject := oldProject.DeepCopy()
	newProject.Status.ObservedGeneration = 3
	if predicate.Update(event.UpdateEvent{ObjectOld: oldProject, ObjectNew: newProject}) {
		t.Fatal("status-only update passed the primary resource predicate")
	}
	newProject.Generation = 4
	if !predicate.Update(event.UpdateEvent{ObjectOld: oldProject, ObjectNew: newProject}) {
		t.Fatal("spec generation update was suppressed")
	}
}
