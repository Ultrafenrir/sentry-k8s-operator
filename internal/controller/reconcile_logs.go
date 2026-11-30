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
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/go-logr/logr"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"

	sentryv1alpha1 "github.com/Ultrafenrir/sentry-kubernetes-operator/api/v1alpha1"
	connectionruntime "github.com/Ultrafenrir/sentry-kubernetes-operator/internal/connection"
)

const monitorDeletionVerificationMessage = "The finalizer remains in place while the pinned Sentry monitor identity is verified deleted for a stable 30-second window."

const reconcileTransitionLogDedupeWindow = 10 * time.Second

var recentReconcileTransitionLogs = struct {
	sync.Mutex
	values map[string]time.Time
}{values: map[string]time.Time{}}

func logConnectionReconcile(log logr.Logger, req ctrl.Request, connection *sentryv1alpha1.SentryConnection, resourceFound bool, readyBefore *metav1.Condition, registry *connectionruntime.Registry, result ctrl.Result, reconcileErr error) {
	clientLoaded := false
	if registry != nil && connection.Name != "" {
		_, clientLoaded = registry.Get(connection.Name)
	}
	ready := meta.FindStatusCondition(connection.Status.Conditions, "Ready")
	state := reconciliationState(resourceFound, false, ready, reconcileErr)
	log = reconciliationResultLogger(log, connection, state, readyBefore, ready, time.Now())
	log.Info("SentryConnection reconciliation result",
		"connection", req.Name,
		"state", state,
		"generation", connection.Generation,
		"observedGeneration", connection.Status.ObservedGeneration,
		"organization", connection.Spec.Organization,
		"apiClientLoaded", clientLoaded,
		"reason", conditionReason(ready),
		"message", conditionMessage(ready),
		"requeueAfter", durationLogValue(result.RequeueAfter),
	)
}

func logProjectReconcile(log logr.Logger, req ctrl.Request, project *sentryv1alpha1.SentryProject, resourceFound bool, readyBefore *metav1.Condition, result ctrl.Result, reconcileErr error) {
	ready := meta.FindStatusCondition(project.Status.Conditions, "Ready")
	state := reconciliationState(resourceFound, !project.DeletionTimestamp.IsZero(), ready, reconcileErr)
	log = reconciliationResultLogger(log, project, state, readyBefore, ready, time.Now())
	log.Info("SentryProject reconciliation result",
		"project", req.NamespacedName.String(),
		"state", state,
		"generation", project.Generation,
		"observedGeneration", project.Status.ObservedGeneration,
		"sentryConnection", project.Spec.Sentry,
		"remoteVerified", meta.IsStatusConditionTrue(project.Status.Conditions, "ProjectReady"),
		"origin", project.Status.Origin,
		"accessMode", project.Status.AccessMode,
		"componentsNotReady", falseConditionCount(project.Status.Conditions, "Ready", "ProjectReady"),
		"reason", conditionReason(ready),
		"message", conditionMessage(ready),
		"requeueAfter", durationLogValue(result.RequeueAfter),
	)
}

func copyCondition(condition *metav1.Condition) *metav1.Condition {
	if condition == nil {
		return nil
	}
	result := *condition
	return &result
}

func sameConditionResult(left, right *metav1.Condition) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return left.Status == right.Status && left.ObservedGeneration == right.ObservedGeneration && left.Reason == right.Reason && left.Message == right.Message
}

func conditionAlreadyReported(conditions []metav1.Condition, generation int64, reason, message string) bool {
	ready := meta.FindStatusCondition(conditions, "Ready")
	return ready != nil && ready.Status == metav1.ConditionFalse && ready.ObservedGeneration == generation && ready.Reason == reason && ready.Message == message
}

func logAlertPolicyReconcile(log logr.Logger, req ctrl.Request, policy *sentryv1alpha1.SentryAlertPolicy, resourceFound bool, readyBefore *metav1.Condition, result ctrl.Result, reconcileErr error) {
	ready := meta.FindStatusCondition(policy.Status.Conditions, "Ready")
	rollout := meta.FindStatusCondition(policy.Status.Conditions, "RolloutComplete")
	state := reconciliationState(resourceFound, !policy.DeletionTimestamp.IsZero(), ready, reconcileErr)
	log = reconciliationResultLogger(log, policy, state, readyBefore, ready, time.Now())
	log.Info("SentryAlertPolicy reconciliation result",
		"policy", req.Name,
		"state", state,
		"generation", policy.Generation,
		"observedGeneration", policy.Status.ObservedGeneration,
		"sentryConnection", policy.Spec.Sentry,
		"desiredProjects", policy.Status.Rollout.DesiredProjects,
		"readyProjects", policy.Status.Rollout.ReadyProjects,
		"failedProjects", policy.Status.Rollout.FailedProjects,
		"reason", conditionReason(ready),
		"rolloutReason", conditionReason(rollout),
		"requeueAfter", durationLogValue(result.RequeueAfter),
	)
}

func logCronMonitorReconcile(log logr.Logger, req ctrl.Request, monitor *sentryv1alpha1.SentryCronMonitor, resourceFound bool, readyBefore *metav1.Condition, result ctrl.Result, reconcileErr error) {
	ready := meta.FindStatusCondition(monitor.Status.Conditions, "Ready")
	state := reconciliationState(resourceFound, !monitor.DeletionTimestamp.IsZero(), ready, reconcileErr)
	reason, message := monitorLogOutcome(ready, !monitor.DeletionTimestamp.IsZero(), monitor.Spec.OnDelete == sentryv1alpha1.MonitorRetain, result, reconcileErr)
	if state == "Deleting" && reason == "DeletionVerificationPending" {
		log = log.V(1)
	}
	log = reconciliationResultLogger(log, monitor, state, readyBefore, ready, time.Now())
	log.Info("SentryCronMonitor reconciliation result",
		"monitor", req.NamespacedName.String(),
		"state", state,
		"generation", monitor.Generation,
		"observedGeneration", monitor.Status.ObservedGeneration,
		"projectRef", monitor.Spec.ProjectRef,
		"reason", reason,
		"message", message,
		"requeueAfter", durationLogValue(result.RequeueAfter),
	)
}

func logUptimeMonitorReconcile(log logr.Logger, req ctrl.Request, monitor *sentryv1alpha1.SentryUptimeMonitor, resourceFound bool, readyBefore *metav1.Condition, result ctrl.Result, reconcileErr error) {
	ready := meta.FindStatusCondition(monitor.Status.Conditions, "Ready")
	state := reconciliationState(resourceFound, !monitor.DeletionTimestamp.IsZero(), ready, reconcileErr)
	reason, message := monitorLogOutcome(ready, !monitor.DeletionTimestamp.IsZero(), monitor.Spec.OnDelete == sentryv1alpha1.MonitorRetain, result, reconcileErr)
	if state == "Deleting" && reason == "DeletionVerificationPending" {
		log = log.V(1)
	}
	log = reconciliationResultLogger(log, monitor, state, readyBefore, ready, time.Now())
	log.Info("SentryUptimeMonitor reconciliation result",
		"monitor", req.NamespacedName.String(),
		"state", state,
		"generation", monitor.Generation,
		"observedGeneration", monitor.Status.ObservedGeneration,
		"projectRef", monitor.Spec.ProjectRef,
		"reason", reason,
		"message", message,
		"requeueAfter", durationLogValue(result.RequeueAfter),
	)
}

func monitorLogOutcome(ready *metav1.Condition, deleting, retain bool, result ctrl.Result, reconcileErr error) (string, string) {
	if !deleting {
		return conditionReason(ready), conditionMessage(ready)
	}
	if reconcileErr != nil {
		return "DeletionFailed", "The monitor deletion could not be verified; the finalizer remains in place and reconciliation will retry."
	}
	if retain {
		return "RetentionReleased", "The protected binding was removed and the Sentry monitor was retained."
	}
	if result.Requeue || result.RequeueAfter > 0 {
		return "DeletionVerificationPending", monitorDeletionVerificationMessage
	}
	return "DeletionVerified", "The pinned Sentry monitor identity was verified deleted and the finalizer was removed."
}

func reconciliationState(found, deleting bool, ready *metav1.Condition, reconcileErr error) string {
	if reconcileErr != nil {
		return "Error"
	}
	if !found {
		return "NotFound"
	}
	if deleting {
		return "Deleting"
	}
	if ready == nil || ready.Status == metav1.ConditionUnknown {
		return "Pending"
	}
	if ready.Status == metav1.ConditionTrue {
		return "Ready"
	}
	return "Blocked"
}

// reconciliationResultLogger keeps successful and unchanged results at DEBUG and emits only one
// INFO record for a user-visible blocked transition. Two independent watch sources may reconcile
// the same generation before the first status patch reaches the informer cache; that race must not
// duplicate an otherwise identical operator log entry.
func reconciliationResultLogger(log logr.Logger, object metav1.Object, state string, before, ready *metav1.Condition, now time.Time) logr.Logger {
	if state == "Ready" || state == "NotFound" || (state == "Pending" && conditionReason(ready) == "") || (state == "Blocked" && sameConditionResult(before, ready)) {
		return log.V(1)
	}
	if state == "Blocked" && !claimReconcileTransitionLog(object, ready, now) {
		return log.V(1)
	}
	return log
}

func claimReconcileTransitionLog(object metav1.Object, ready *metav1.Condition, now time.Time) bool {
	if object == nil || ready == nil || object.GetUID() == "" {
		return true
	}
	key := string(object.GetUID()) + "\x00" + strconv.FormatInt(object.GetGeneration(), 10) + "\x00" + ready.Reason + "\x00" + ready.Message
	recentReconcileTransitionLogs.Lock()
	defer recentReconcileTransitionLogs.Unlock()
	for existing, claimedAt := range recentReconcileTransitionLogs.values {
		if now.Sub(claimedAt) > reconcileTransitionLogDedupeWindow {
			delete(recentReconcileTransitionLogs.values, existing)
		}
	}
	if claimedAt, found := recentReconcileTransitionLogs.values[key]; found && now.Sub(claimedAt) <= reconcileTransitionLogDedupeWindow {
		return false
	}
	recentReconcileTransitionLogs.values[key] = now
	return true
}

func falseConditionCount(conditions []metav1.Condition, excluded ...string) int {
	skip := make(map[string]struct{}, len(excluded))
	for _, conditionType := range excluded {
		skip[conditionType] = struct{}{}
	}
	count := 0
	for _, condition := range conditions {
		if condition.Status != metav1.ConditionFalse {
			continue
		}
		if _, found := skip[condition.Type]; !found {
			count++
		}
	}
	return count
}

func conditionReason(condition *metav1.Condition) string {
	if condition == nil {
		return ""
	}
	return condition.Reason
}

func conditionMessage(condition *metav1.Condition) string {
	if condition == nil {
		return ""
	}
	return condition.Message
}

func conditionLogSummary(conditions []metav1.Condition) []string {
	result := make([]string, 0, len(conditions))
	for _, condition := range conditions {
		if suppressConditionEvent(condition) {
			continue
		}
		result = append(result, condition.Type+"="+string(condition.Status)+"/"+condition.Reason)
	}
	sort.Strings(result)
	return result
}

func durationLogValue(duration time.Duration) string {
	if duration <= 0 {
		return "0s"
	}
	return duration.Round(time.Millisecond).String()
}

func projectAlertStateCounts(statuses map[string]sentryv1alpha1.AlertStatus) map[string]int {
	return countProjectStates(statuses, func(status sentryv1alpha1.AlertStatus) string { return status.State })
}

func countProjectStates[T any](statuses map[string]T, state func(T) string) map[string]int {
	result := map[string]int{}
	for _, status := range statuses {
		result[state(status)]++
	}
	return result
}
