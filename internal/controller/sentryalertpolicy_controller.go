/*
Copyright 2026 Sentry Kubernetes Operator Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package controller

import (
	"context"
	"fmt"
	"slices"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/events"
	"k8s.io/client-go/util/workqueue"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	controllerevent "sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	sentryv1alpha1 "github.com/Ultrafenrir/sentry-kubernetes-operator/api/v1alpha1"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/alerts"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/binding"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/destination"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/validation"
)

const (
	sentryAlertPolicyFinalizer   = "sentryconfiguration.io/alert-policy-protection"
	policyRolloutRequeueInterval = 2 * time.Second
)

// SentryAlertPolicyReconciler maintains bounded aggregate policy status. Policy changes
// enqueue projects; projects remain the only reconcilers that mutate Sentry children.
type SentryAlertPolicyReconciler struct {
	client.Client
	Bindings *binding.Store
	Recorder events.EventRecorder
	Metrics  *Metrics
}

// +kubebuilder:rbac:groups=sentryconfiguration.io,resources=sentryalertpolicies,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=sentryconfiguration.io,resources=sentryalertpolicies/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=sentryconfiguration.io,resources=sentryprojects,verbs=get;list;watch

func (r *SentryAlertPolicyReconciler) Reconcile(ctx context.Context, req ctrl.Request) (reconcileResult ctrl.Result, reconcileErr error) {
	started := time.Now()
	policy := &sentryv1alpha1.SentryAlertPolicy{}
	resourceFound := false
	var readyBefore *metav1.Condition
	defer func() {
		r.Metrics.ObserveReconcile(controllerAlertPolicy, reconcileResult, reconcileErr, time.Since(started))
		logAlertPolicyReconcile(logf.FromContext(ctx), req, policy, resourceFound, readyBefore, reconcileResult, reconcileErr)
	}()
	if err := r.Get(ctx, req.NamespacedName, policy); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	resourceFound = true
	readyBefore = copyCondition(meta.FindStatusCondition(policy.Status.Conditions, "Ready"))
	if policy.DeletionTimestamp.IsZero() {
		if !containsString(policy.Finalizers, sentryAlertPolicyFinalizer) {
			base := policy.DeepCopy()
			policy.Finalizers = append(policy.Finalizers, sentryAlertPolicyFinalizer)
			if err := r.Patch(ctx, policy, client.MergeFrom(base)); err != nil {
				return ctrl.Result{}, err
			}
			return alertPolicyFinalizerResult(), nil
		}
	} else {
		if !containsString(policy.Finalizers, sentryAlertPolicyFinalizer) {
			return ctrl.Result{}, nil
		}
		if r.Bindings == nil {
			return ctrl.Result{}, binding.ErrInvalidRecord
		}
		hasChildren, err := r.Bindings.HasPolicyChildren(ctx, string(policy.UID))
		if err != nil {
			return ctrl.Result{}, err
		}
		if hasChildren {
			return ctrl.Result{RequeueAfter: 2 * time.Second}, nil
		}
		base := policy.DeepCopy()
		policy.Finalizers = removeString(policy.Finalizers, sentryAlertPolicyFinalizer)
		return ctrl.Result{}, r.Patch(ctx, policy, client.MergeFrom(base))
	}
	projects := &sentryv1alpha1.SentryProjectList{}
	if err := r.List(ctx, projects); err != nil {
		return ctrl.Result{}, err
	}
	if err := validation.AlertPolicy(policy.Spec); err != nil {
		base := policy.DeepCopy()
		policy.Status.ObservedGeneration = policy.Generation
		policy.Status.Rollout = sentryv1alpha1.AlertPolicyRolloutStatus{}
		for i := range projects.Items {
			if projectReferencesPolicy(projects.Items[i].Spec, policy.Name) {
				policy.Status.Rollout.DesiredProjects++
				policy.Status.Rollout.FailedProjects++
			}
		}
		meta.SetStatusCondition(&policy.Status.Conditions, metav1.Condition{Type: "Ready", Status: metav1.ConditionFalse, ObservedGeneration: policy.Generation, Reason: "SpecInvalid", Message: "The SentryAlertPolicy specification is invalid: " + err.Error()})
		meta.SetStatusCondition(&policy.Status.Conditions, metav1.Condition{Type: "RolloutComplete", Status: metav1.ConditionFalse, ObservedGeneration: policy.Generation, Reason: "RolloutBlocked", Message: "Policy rollout is blocked until the invalid specification is corrected and Ready becomes True."})
		if statusErr := r.Status().Patch(ctx, policy, client.MergeFrom(base)); statusErr != nil {
			return ctrl.Result{}, statusErr
		}
		emitConditionChangesObserved(r.Recorder, r.Metrics, controllerAlertPolicy, policy, base.Status.Conditions, policy.Status.Conditions)
		return ctrl.Result{}, nil
	}
	base := policy.DeepCopy()
	policy.Status.ObservedGeneration = policy.Generation
	var desired, ready, failed, pending int32
	for i := range projects.Items {
		project := &projects.Items[i]
		if !projectReferencesPolicy(project.Spec, policy.Name) {
			continue
		}
		desired++
		record, bindingErr := r.Bindings.GetBinding(ctx, string(project.UID))
		if bindingErr != nil {
			if bindingErr == binding.ErrNotFound {
				pending++
				continue
			}
			return ctrl.Result{}, bindingErr
		}
		if !bindingContainsPolicy(record.Binding, string(policy.UID), policy.Generation) {
			pending++
			continue
		}
		switch policyConsumerRolloutStatus(policy, project) {
		case metav1.ConditionUnknown:
			pending++
		case metav1.ConditionTrue:
			ready++
		case metav1.ConditionFalse:
			failed++
		}
	}
	policy.Status.Rollout = sentryv1alpha1.AlertPolicyRolloutStatus{DesiredProjects: desired, ReadyProjects: ready, FailedProjects: failed, PendingProjects: pending}
	connection := &sentryv1alpha1.SentryConnection{}
	status, reason, message := metav1.ConditionTrue, "PolicyValid", "The policy is valid and available for project opt-in."
	if err := r.Get(ctx, client.ObjectKey{Name: policy.Spec.Sentry}, connection); err != nil {
		if !apierrors.IsNotFound(err) {
			return ctrl.Result{}, err
		}
		status, reason, message = metav1.ConditionFalse, "SentryConnectionNotFound", alertPolicyMissingConnectionMessage(policy.Spec.Sentry)
	}
	meta.SetStatusCondition(&policy.Status.Conditions, metav1.Condition{Type: "Ready", Status: status, ObservedGeneration: policy.Generation, Reason: reason, Message: message})
	rolloutStatus, rolloutReason, rolloutMessage := metav1.ConditionTrue, "RolloutComplete", "All policy-owned notification targets and alerts have been evaluated across consuming projects."
	if status != metav1.ConditionTrue {
		rolloutStatus, rolloutReason = metav1.ConditionFalse, "RolloutBlocked"
		rolloutMessage = fmt.Sprintf("Policy rollout is blocked until Ready becomes True; resolve %s first.", reason)
	} else if pending > 0 || failed > 0 {
		rolloutStatus, rolloutReason = metav1.ConditionFalse, "RolloutIncomplete"
	}
	meta.SetStatusCondition(&policy.Status.Conditions, metav1.Condition{Type: "RolloutComplete", Status: rolloutStatus, ObservedGeneration: policy.Generation, Reason: rolloutReason, Message: rolloutMessage})
	if err := r.Status().Patch(ctx, policy, client.MergeFrom(base)); err != nil {
		return ctrl.Result{}, err
	}
	emitConditionChangesObserved(r.Recorder, r.Metrics, controllerAlertPolicy, policy, base.Status.Conditions, policy.Status.Conditions)
	return alertPolicyRolloutResult(pending), nil
}

func alertPolicyMissingConnectionMessage(name string) string {
	return fmt.Sprintf("SentryConnection %q referenced by spec.sentry does not exist. Create or restore that cluster-scoped connection before attaching this policy to projects.", name)
}

func alertPolicyFinalizerResult() ctrl.Result {
	// The primary-resource predicate intentionally ignores metadata-only updates. Explicitly
	// enqueue the object after the finalizer patch so every newly created policy gets status.
	return ctrl.Result{Requeue: true}
}

func alertPolicyRolloutResult(pending int32) ctrl.Result {
	if pending > 0 {
		// A project can update its protected binding without changing its public status.
		// Recheck pending rollouts so the aggregate status observes that durable update.
		return ctrl.Result{RequeueAfter: policyRolloutRequeueInterval}
	}
	return ctrl.Result{}
}

func policyConsumerRolloutStatus(policy *sentryv1alpha1.SentryAlertPolicy, project *sentryv1alpha1.SentryProject) metav1.ConditionStatus {
	condition := meta.FindStatusCondition(project.Status.Conditions, "AlertPolicyReady")
	if condition == nil || condition.ObservedGeneration != project.Generation || condition.Status == metav1.ConditionUnknown {
		return metav1.ConditionUnknown
	}
	if condition.Status != metav1.ConditionTrue {
		return metav1.ConditionFalse
	}
	targets, err := policy.Spec.NotificationTargets.Flatten()
	if err != nil {
		return metav1.ConditionFalse
	}
	for key := range targets {
		status, found := project.Status.NotificationTargets[key]
		if !found {
			return metav1.ConditionUnknown
		}
		if status.State != destination.StateActive {
			return metav1.ConditionFalse
		}
	}
	for key := range policy.Spec.Alerts {
		status, found := project.Status.Alerts[key]
		if !found {
			return metav1.ConditionUnknown
		}
		if status.State != alerts.StateReady {
			return metav1.ConditionFalse
		}
	}
	return metav1.ConditionTrue
}

func (r *SentryAlertPolicyReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&sentryv1alpha1.SentryAlertPolicy{}, builder.WithPredicates(primaryResourcePredicate())).
		Watches(&sentryv1alpha1.SentryProject{}, r.projectPolicyEventHandler()).
		Watches(&sentryv1alpha1.SentryConnection{}, handler.EnqueueRequestsFromMapFunc(r.policiesForConnection)).
		Named("sentryalertpolicy").
		Complete(r)
}

func (r *SentryAlertPolicyReconciler) projectPolicyEventHandler() handler.EventHandler {
	enqueue := func(requests []reconcile.Request, queue workqueue.TypedRateLimitingInterface[reconcile.Request]) {
		for _, request := range requests {
			queue.Add(request)
		}
	}
	return handler.Funcs{
		CreateFunc: func(_ context.Context, event controllerevent.CreateEvent, queue workqueue.TypedRateLimitingInterface[reconcile.Request]) {
			enqueue(policyRequestsForProjectObjects(event.Object), queue)
		},
		UpdateFunc: func(_ context.Context, event controllerevent.UpdateEvent, queue workqueue.TypedRateLimitingInterface[reconcile.Request]) {
			// Include both objects so detaching or replacing a policy also refreshes the
			// aggregate status of the policy that is no longer present in the new spec.
			enqueue(policyRequestsForProjectObjects(event.ObjectOld, event.ObjectNew), queue)
		},
		DeleteFunc: func(_ context.Context, event controllerevent.DeleteEvent, queue workqueue.TypedRateLimitingInterface[reconcile.Request]) {
			enqueue(policyRequestsForProjectObjects(event.Object), queue)
		},
		GenericFunc: func(_ context.Context, event controllerevent.GenericEvent, queue workqueue.TypedRateLimitingInterface[reconcile.Request]) {
			enqueue(policyRequestsForProjectObjects(event.Object), queue)
		},
	}
}

func policyRequestsForProjectObjects(objects ...client.Object) []reconcile.Request {
	names := make(map[string]bool)
	for _, object := range objects {
		project, ok := object.(*sentryv1alpha1.SentryProject)
		if !ok || project == nil {
			continue
		}
		for _, name := range project.Spec.AlertPolicies {
			names[name] = true
		}
		if len(project.Spec.AlertPolicies) == 0 && project.Spec.AlertPolicy != "" {
			names[project.Spec.AlertPolicy] = true
		}
	}
	ordered := make([]string, 0, len(names))
	for name := range names {
		ordered = append(ordered, name)
	}
	slices.Sort(ordered)
	requests := make([]reconcile.Request, 0, len(ordered))
	for _, name := range ordered {
		requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKey{Name: name}})
	}
	return requests
}

func projectReferencesPolicy(spec sentryv1alpha1.SentryProjectSpec, name string) bool {
	if spec.AlertPolicy == name {
		return true
	}
	return slices.Contains(spec.AlertPolicies, name)
}
func bindingContainsPolicy(state binding.ProjectBinding, uid string, generation int64) bool {
	if state.AlertPolicy != nil && state.AlertPolicy.UID == uid && state.AlertPolicy.Generation == generation {
		return true
	}
	for _, policy := range state.AlertPolicies {
		if policy.UID == uid && policy.Generation == generation {
			return true
		}
	}
	return false
}

func (r *SentryAlertPolicyReconciler) policiesForConnection(ctx context.Context, object client.Object) []reconcile.Request {
	policies := &sentryv1alpha1.SentryAlertPolicyList{}
	if err := r.List(ctx, policies); err != nil {
		return nil
	}
	result := make([]reconcile.Request, 0)
	for i := range policies.Items {
		if policies.Items[i].Spec.Sentry == object.GetName() {
			result = append(result, reconcile.Request{NamespacedName: client.ObjectKey{Name: policies.Items[i].Name}})
		}
	}
	return result
}
