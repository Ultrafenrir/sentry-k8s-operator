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

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/events"
)

const conditionEventDedupeWindow = 10 * time.Second

var recentConditionEvents = struct {
	sync.Mutex
	values map[string]time.Time
}{values: map[string]time.Time{}}

// emitConditionChanges publishes only fixed, already-redacted condition transitions.
// Raw errors and external responses never cross this boundary, and an unchanged periodic
// reconciliation cannot create duplicate Events.
func emitConditionChanges(recorder events.EventRecorder, object runtime.Object, before, after []metav1.Condition) {
	emitConditionChangesObserved(recorder, nil, "", object, before, after)
}

func emitConditionChangesObserved(recorder events.EventRecorder, observer *Metrics, controller string, object runtime.Object, before, after []metav1.Condition) {
	if object == nil {
		return
	}
	if observer != nil && controller == controllerProject {
		if accessor, err := meta.Accessor(object); err == nil {
			observer.ObserveProjectSynchronization(accessor.GetNamespace()+"/"+accessor.GetName(), after)
		}
	}
	planned := map[string]metav1.Condition{}
	for _, condition := range after {
		previous := meta.FindStatusCondition(before, condition.Type)
		if previous != nil && previous.Status == condition.Status && previous.Reason == condition.Reason && previous.Message == condition.Message {
			continue
		}
		if observer != nil {
			observer.ObserveCondition(controller, condition.Type, condition.Status)
		}
		if recorder == nil || suppressConditionEvent(condition) {
			continue
		}
		// ProjectReady may deliberately remain True while overall Ready becomes False
		// for an invalid requested update. Both conditions then carry the same actionable
		// reason and message; publish that transition once rather than twice.
		eventKey := condition.Reason + "\x00" + condition.Message
		previouslyPlanned, duplicate := planned[eventKey]
		if !duplicate || previouslyPlanned.Status != metav1.ConditionFalse && condition.Status == metav1.ConditionFalse {
			planned[eventKey] = condition
		}
	}
	keys := make([]string, 0, len(planned))
	for key := range planned {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		condition := planned[key]
		if !claimConditionEvent(object, condition, time.Now()) {
			continue
		}
		eventType := corev1.EventTypeNormal
		if condition.Status == metav1.ConditionFalse {
			eventType = corev1.EventTypeWarning
		}
		recorder.Eventf(object, nil, eventType, condition.Reason, "ConditionChanged", "%s", condition.Message)
	}
}

// claimConditionEvent closes the small race where two independent watch sources
// enqueue the same object generation before the first status patch reaches the
// informer cache. Kubernetes Event aggregation would otherwise expose one
// transition with count=2 even though only one user-visible state change occurred.
func claimConditionEvent(object runtime.Object, condition metav1.Condition, now time.Time) bool {
	accessor, err := meta.Accessor(object)
	if err != nil {
		return true
	}
	key := string(accessor.GetUID()) + "\x00" + strconv.FormatInt(accessor.GetGeneration(), 10) + "\x00" + condition.Reason + "\x00" + condition.Message
	recentConditionEvents.Lock()
	defer recentConditionEvents.Unlock()
	for existing, claimedAt := range recentConditionEvents.values {
		if now.Sub(claimedAt) > conditionEventDedupeWindow {
			delete(recentConditionEvents.values, existing)
		}
	}
	if claimedAt, found := recentConditionEvents.values[key]; found && now.Sub(claimedAt) <= conditionEventDedupeWindow {
		return false
	}
	recentConditionEvents.values[key] = now
	return true
}

// OwnershipReady/NotConfigured is useful bounded status, but emitting it as an
// event on every new connection only adds noise for the default non-regional mode.
func suppressConditionEvent(condition metav1.Condition) bool {
	return condition.Type == "OwnershipReady" && condition.Status == metav1.ConditionUnknown && condition.Reason == "NotConfigured"
}
