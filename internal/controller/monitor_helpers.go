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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-logr/logr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	sentryv1alpha1 "github.com/Ultrafenrir/sentry-kubernetes-operator/api/v1alpha1"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/audit"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/binding"
	connectionruntime "github.com/Ultrafenrir/sentry-kubernetes-operator/internal/connection"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/monitor"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/monitorstate"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/policy"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/sentryapi"
)

type monitorProject struct {
	Project    *sentryv1alpha1.SentryProject
	Connection *sentryv1alpha1.SentryConnection
	Client     *sentryapi.Client
	Binding    binding.BindingRecord
}

var (
	errMonitorProjectDeleting               = errors.New("referenced project is deleting")
	errMonitorProjectNotReady               = errors.New("referenced project is not ready")
	errMonitorProjectNotManaged             = errors.New("referenced project is not managed")
	errMonitorConnectionNotReady            = errors.New("referenced connection is not ready")
	errMonitorConnectionRuntimeInitializing = errors.New("referenced connection runtime is initializing")
	errMonitorProtectedStateMismatch        = errors.New("protected project binding does not match connection")
)

const monitorDeletionStabilityWindow = 30 * time.Second

type monitorOwnerTeamNotFoundError struct{ Team string }

func (e *monitorOwnerTeamNotFoundError) Error() string { return "monitor owner team was not found" }

type monitorSecretInputError struct {
	Input string
	Key   string
}

func (e *monitorSecretInputError) Error() string { return "monitor Secret input is unavailable" }

type uptimeAPIUnavailableError struct {
	Connection string
	Profile    sentryv1alpha1.AlertCompatibilityProfile
	Operation  string
	cause      error
}

func (e *uptimeAPIUnavailableError) Error() string {
	return "Sentry Uptime API endpoint is unavailable"
}
func (e *uptimeAPIUnavailableError) Unwrap() error { return e.cause }

func classifyUptimeCompatibilityFailure(err error, connection string, profile sentryv1alpha1.AlertCompatibilityProfile) error {
	var apiErr *sentryapi.APIError
	if !sentryapi.AsAPIError(err, &apiErr) || apiErr.Kind != sentryapi.ErrorNotFound {
		return err
	}
	if apiErr.Operation != "list-uptime-monitors" && apiErr.Operation != "preflight-uptime-monitor" {
		return err
	}
	return &uptimeAPIUnavailableError{Connection: connection, Profile: profile, Operation: apiErr.Operation, cause: err}
}

func recordMonitorAudit(ctx context.Context, sink audit.Sink, action audit.Action, local string, generation int64) error {
	if sink == nil {
		return nil
	}
	if generation < 1 {
		generation = 1
	}
	return sink.Record(ctx, audit.Event{Timestamp: time.Now().UTC().Round(0), Component: audit.ComponentMonitors, Action: action, Outcome: audit.OutcomeSucceeded, Reason: audit.ReasonMutationVerified, LocalResource: local, Revision: generation})
}

func resolveMonitorProject(ctx context.Context, kube client.Client, registry *connectionruntime.Registry, bindings *binding.Store, namespace, name string) (monitorProject, error) {
	project := &sentryv1alpha1.SentryProject{}
	if err := kube.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, project); err != nil {
		return monitorProject{}, err
	}
	if !project.DeletionTimestamp.IsZero() {
		return monitorProject{}, errMonitorProjectDeleting
	}
	if project.Status.ObservedGeneration != project.Generation || !meta.IsStatusConditionTrue(project.Status.Conditions, "ProjectReady") {
		return monitorProject{}, errMonitorProjectNotReady
	}
	state, err := bindings.GetBinding(ctx, string(project.UID))
	if err != nil {
		return monitorProject{}, err
	}
	if state.Binding.AccessMode != binding.AccessManage || state.Binding.ExternalIdentity == "" {
		return monitorProject{}, errMonitorProjectNotManaged
	}
	connection := &sentryv1alpha1.SentryConnection{}
	if err := kube.Get(ctx, types.NamespacedName{Name: project.Spec.Sentry}, connection); err != nil {
		return monitorProject{}, err
	}
	apiClient, found := registry.Get(connection.Name)
	if !found {
		if meta.IsStatusConditionTrue(connection.Status.Conditions, "Ready") {
			return monitorProject{}, errMonitorConnectionRuntimeInitializing
		}
		return monitorProject{}, errMonitorConnectionNotReady
	}
	if state.Binding.Connection != connection.Name || state.Binding.Organization != connection.Spec.Organization {
		return monitorProject{}, errMonitorProtectedStateMismatch
	}
	return monitorProject{Project: project, Connection: connection, Client: apiClient, Binding: state}, nil
}

func protectedProjectTeam(project *sentryv1alpha1.SentryProject, state binding.BindingRecord) (string, error) {
	if project == nil || state.Binding.Project.UID != string(project.UID) || state.Binding.Project.Namespace != project.Namespace || state.Binding.Project.Name != project.Name || state.Binding.Connection != project.Spec.Sentry {
		return "", policy.ErrAuthorizationDenied
	}
	if state.Binding.PrimaryTeam != "" {
		return state.Binding.PrimaryTeam, nil
	}
	if state.Binding.Owner != "" {
		return state.Binding.Owner, nil
	}
	return "", policy.ErrAuthorizationDenied
}

func authorizeMonitorDeletion(ctx context.Context, kube client.Client, bindings *binding.Store, evaluator *policy.Evaluator, namespace, projectName, ownerTeam string) error {
	if kube == nil || bindings == nil || evaluator == nil || namespace == "" || projectName == "" {
		return policy.ErrAuthorizationDenied
	}
	project := &sentryv1alpha1.SentryProject{}
	if err := kube.Get(ctx, types.NamespacedName{Namespace: namespace, Name: projectName}, project); err != nil {
		return err
	}
	state, err := bindings.GetBinding(ctx, string(project.UID))
	if err != nil {
		return err
	}
	projectTeam, err := protectedProjectTeam(project, state)
	if err != nil {
		return err
	}
	return evaluator.AuthorizeMonitor(namespace, project.Spec.Sentry, projectTeam, ownerTeam)
}

func desiredDigest(value any) string {
	payload, _ := json.Marshal(value)
	digest := sha256.Sum256(payload)
	return hex.EncodeToString(digest[:])
}

func monitorMarker(uid types.UID) string {
	digest := sha256.Sum256([]byte(uid))
	return hex.EncodeToString(digest[:])[:12]
}

func monitorRemoteName(display, localName string, uid types.UID) string {
	if strings.TrimSpace(display) == "" {
		display = localName
	}
	suffix := " [managed:" + monitorMarker(uid) + "]"
	limit := 128 - len(suffix)
	if len(display) > limit {
		display = display[:limit]
	}
	return display + suffix
}

func monitorDeletionPending(identity, expectedIdentity, status string) bool {
	return identity == expectedIdentity && status == "pending_deletion"
}

func cronDeletionEvidence(items []monitor.CronRemote, expectedIdentity, expectedName string) (bool, error) {
	for _, item := range items {
		if item.Identity != expectedIdentity {
			continue
		}
		if item.Slug != expectedName {
			return false, monitorstate.ErrInvalid
		}
		return monitorDeletionPending(item.Identity, expectedIdentity, item.Status), nil
	}
	return true, nil
}

func uptimeDeletionEvidence(items []monitor.UptimeRemote, expectedIdentity, expectedName string) (bool, error) {
	for _, item := range items {
		if item.Identity != expectedIdentity {
			continue
		}
		if item.Name != expectedName {
			return false, monitorstate.ErrInvalid
		}
		return monitorDeletionPending(item.Identity, expectedIdentity, item.Status), nil
	}
	return true, nil
}

func monitorReason(err error) string {
	if err == nil {
		return "MonitorReady"
	}
	if apierrors.IsNotFound(err) {
		return "ProjectNotFound"
	}
	if errors.Is(err, binding.ErrNotFound) {
		return "ProjectNotReady"
	}
	var ownerErr *monitorOwnerTeamNotFoundError
	if errors.As(err, &ownerErr) {
		return "OwnerTeamNotFound"
	}
	var inputErr *monitorSecretInputError
	if errors.As(err, &inputErr) {
		return "InputUnavailable"
	}
	var uptimeErr *uptimeAPIUnavailableError
	if errors.As(err, &uptimeErr) {
		return "UptimeAPIUnavailable"
	}
	switch {
	case errors.Is(err, errMonitorProjectDeleting):
		return "ProjectDeleting"
	case errors.Is(err, errMonitorProjectNotReady):
		return "ProjectNotReady"
	case errors.Is(err, errMonitorProjectNotManaged):
		return "ProjectNotManaged"
	case errors.Is(err, errMonitorConnectionNotReady):
		return "ConnectionNotReady"
	case errors.Is(err, errMonitorProtectedStateMismatch):
		return "ProtectedStateMismatch"
	}
	var apiErr *sentryapi.APIError
	if sentryapi.AsAPIError(err, &apiErr) {
		switch apiErr.Kind {
		case sentryapi.ErrorUnauthorized, sentryapi.ErrorPermissionDenied:
			return "SentryAuthorizationFailed"
		case sentryapi.ErrorInvalid, sentryapi.ErrorConflict:
			return "SentryRejected"
		case sentryapi.ErrorNotFound:
			return "RemoteObjectMissing"
		case sentryapi.ErrorRateLimited:
			return "SentryRateLimited"
		default:
			return "SentryUnavailable"
		}
	}
	return "ReconciliationFailed"
}

func monitorOperationFailureMessage(err error, subject string) string {
	var ownerErr *monitorOwnerTeamNotFoundError
	if errors.As(err, &ownerErr) {
		return fmt.Sprintf("Sentry team %q configured in spec.ownerTeam was not found or is inaccessible. Verify the team slug and Team Read permission.", ownerErr.Team)
	}
	var inputErr *monitorSecretInputError
	if errors.As(err, &inputErr) {
		return fmt.Sprintf("%s %s requires non-empty key %q in Secret %q in the monitor namespace.", subject, inputErr.Input, inputErr.Key, "sentry-uptime-inputs")
	}
	var uptimeErr *uptimeAPIUnavailableError
	if errors.As(err, &uptimeErr) {
		return fmt.Sprintf("SentryConnection %q selects compatibility profile %q, but the live server returned HTTP 404 for the required Uptime API operation %q. Verify that the connection URL points to Sentry 26.10.1 and set spec.compatibility.alerts to the actual Sentry profile; Uptime Monitors are unavailable on 24.7.1.", uptimeErr.Connection, uptimeErr.Profile, uptimeErr.Operation)
	}
	var apiErr *sentryapi.APIError
	if sentryapi.AsAPIError(err, &apiErr) {
		failure := fmt.Sprintf("%s Sentry API operation %q failed as %s", subject, apiErr.Operation, apiErr.Kind)
		if apiErr.StatusCode != 0 {
			failure += fmt.Sprintf(" (HTTP %d)", apiErr.StatusCode)
		}
		switch apiErr.Kind {
		case sentryapi.ErrorUnauthorized:
			return failure + ". Verify the Sentry token and required scopes on the referenced connection."
		case sentryapi.ErrorPermissionDenied:
			return failure + ". Verify Project Read & Write and Team Read permissions."
		case sentryapi.ErrorNotFound:
			return failure + ". Verify the project, team, and protected remote identity."
		case sentryapi.ErrorInvalid:
			return failure + ". Correct the referenced value or unsupported operation before retrying."
		case sentryapi.ErrorConflict:
			return failure + ". Verify its protected identity and readable name."
		case sentryapi.ErrorRateLimited:
			return failure + ". Retry after the server-provided delay."
		case sentryapi.ErrorServer:
			return failure + ". Retry after verifying Sentry health and that this operation is supported by the selected compatibility profile."
		case sentryapi.ErrorTimeout:
			return failure + ". Verify Sentry health and network latency."
		case sentryapi.ErrorTransport:
			return failure + ". Verify DNS, routing, TLS, and the connection URL."
		case sentryapi.ErrorDecode:
			return failure + ". Verify the selected compatibility profile and Sentry API response contract."
		}
	}
	return subject + " could not be verified after the requested operation. Inspect the operator error log for the exact operation and correct the referenced value before retrying."
}

func logMonitorOperationFailure(log logr.Logger, err error, subject, reason, message string) {
	if monitorFailureIsActionable(err) {
		fields := []any{"reason", reason, "message", message}
		var apiErr *sentryapi.APIError
		if sentryapi.AsAPIError(err, &apiErr) {
			fields = append(fields, "operation", apiErr.Operation, "httpStatus", apiErr.StatusCode)
		}
		log.Info(subject+" reconciliation blocked", fields...)
		return
	}
	log.Error(err, subject+" cannot reach the requested state", "reason", reason)
}

func monitorFailureIsActionable(err error) bool {
	var uptimeErr *uptimeAPIUnavailableError
	if errors.As(err, &uptimeErr) {
		return true
	}
	var apiErr *sentryapi.APIError
	if !sentryapi.AsAPIError(err, &apiErr) {
		return false
	}
	switch apiErr.Kind {
	case sentryapi.ErrorUnauthorized, sentryapi.ErrorPermissionDenied, sentryapi.ErrorNotFound,
		sentryapi.ErrorInvalid, sentryapi.ErrorConflict, sentryapi.ErrorRateLimited, sentryapi.ErrorServer:
		return true
	default:
		return false
	}
}

func monitorProjectFailureMessage(err error) string {
	switch {
	case errors.Is(err, errMonitorProjectDeleting):
		return "The referenced SentryProject is deleting; monitor reconciliation is paused."
	case errors.Is(err, errMonitorProjectNotReady), errors.Is(err, binding.ErrNotFound):
		return "The referenced SentryProject is not ready yet. Inspect its Ready condition before retrying the monitor."
	case errors.Is(err, errMonitorProjectNotManaged):
		return "The referenced SentryProject is not in managed mode; independently owned monitors require accessMode Manage."
	case errors.Is(err, errMonitorConnectionNotReady):
		return "The referenced SentryConnection is not ready. Inspect its Ready condition for the credential, organization, or network diagnosis."
	case errors.Is(err, errMonitorProtectedStateMismatch):
		return "Protected project state does not match the referenced connection; no Sentry mutation was attempted."
	default:
		return "The referenced managed project could not be resolved. Inspect the project and connection conditions."
	}
}

func readyCondition(generation int64, ready bool, reason, message string) metav1.Condition {
	status := metav1.ConditionFalse
	if ready {
		status = metav1.ConditionTrue
	}
	return metav1.Condition{Type: "Ready", Status: status, ObservedGeneration: generation, Reason: reason, Message: message}
}
