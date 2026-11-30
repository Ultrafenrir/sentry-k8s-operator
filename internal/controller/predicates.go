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

	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
)

// primaryResourcePredicate ignores updates that changed only status. Spec updates increment
// generation; labels can change alert-policy targeting; deletion timestamps must bypass the
// filter so finalizers are always processed.
func primaryResourcePredicate() predicate.Predicate {
	return predicate.Funcs{
		CreateFunc:  func(event.CreateEvent) bool { return true },
		DeleteFunc:  func(event.DeleteEvent) bool { return true },
		GenericFunc: func(event.GenericEvent) bool { return true },
		UpdateFunc: func(update event.UpdateEvent) bool {
			if update.ObjectOld == nil || update.ObjectNew == nil {
				return true
			}
			return update.ObjectOld.GetGeneration() != update.ObjectNew.GetGeneration() ||
				!reflect.DeepEqual(update.ObjectOld.GetDeletionTimestamp(), update.ObjectNew.GetDeletionTimestamp()) ||
				!reflect.DeepEqual(update.ObjectOld.GetLabels(), update.ObjectNew.GetLabels()) ||
				!reflect.DeepEqual(update.ObjectOld.GetAnnotations(), update.ObjectNew.GetAnnotations())
		},
	}
}
