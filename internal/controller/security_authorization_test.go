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
	"errors"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	sentryv1alpha1 "github.com/Ultrafenrir/sentry-kubernetes-operator/api/v1alpha1"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/binding"
	connectionruntime "github.com/Ultrafenrir/sentry-kubernetes-operator/internal/connection"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/monitorstate"
	platformpolicy "github.com/Ultrafenrir/sentry-kubernetes-operator/internal/policy"
	projectruntime "github.com/Ultrafenrir/sentry-kubernetes-operator/internal/project"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/sentryapi"
)

type secretReadCountingClient struct {
	client.Client
	secretReads int
}

func (c *secretReadCountingClient) Get(ctx context.Context, key client.ObjectKey, object client.Object, options ...client.GetOption) error {
	if _, ok := object.(*corev1.Secret); ok {
		c.secretReads++
	}
	return c.Client.Get(ctx, key, object, options...)
}

func TestConnectionAuthorizationRunsBeforeTokenSecretRead(t *testing.T) {
	scheme := authorizationTestScheme(t)
	connection := &sentryv1alpha1.SentryConnection{ObjectMeta: metav1.ObjectMeta{Name: "company-sentry"}, Spec: sentryv1alpha1.SentryConnectionSpec{
		URL: "https://unapproved.example", Organization: "company", Credentials: sentryv1alpha1.ConnectionCredentials{TokenSecretRef: sentryv1alpha1.SecretKeyReference{Name: "sentry-api-token", Key: "token"}},
	}}
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "sentry-api-token", Namespace: "operator"}, Data: map[string][]byte{"token": []byte("must-not-be-read")}}
	base := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(connection).WithObjects(connection, secret).Build()
	counting := &secretReadCountingClient{Client: base}
	metrics, err := NewMetrics(prometheus.NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	reconciler := &SentryConnectionReconciler{Client: base, SecretReader: counting, Scheme: scheme, OperatorNamespace: "operator", Registry: connectionruntime.NewRegistry(), Metrics: metrics,
		PlatformPolicy: testPlatformPolicy("company-sentry", "https://sentry.example", "sentry-api-token", "token"),
		ProbeConnection: func(context.Context, *sentryapi.Client, string) (string, error) {
			t.Fatal("probe called")
			return "", nil
		},
	}
	if _, err := reconciler.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Name: connection.Name}}); err != nil {
		t.Fatal(err)
	}
	if counting.secretReads != 0 {
		t.Fatalf("token Secret reads=%d, want 0", counting.secretReads)
	}
	updated := &sentryv1alpha1.SentryConnection{}
	if err := base.Get(context.Background(), client.ObjectKey{Name: connection.Name}, updated); err != nil {
		t.Fatal(err)
	}
	condition := meta.FindStatusCondition(updated.Status.Conditions, "Ready")
	if condition == nil || condition.Reason != "AuthorizationDenied" {
		t.Fatalf("Ready condition=%#v", condition)
	}
}

type countingProjectAdapter struct{ calls int }

func (a *countingProjectAdapter) GetBySlug(context.Context, string, string) (projectruntime.RemoteProject, error) {
	a.calls++
	return projectruntime.RemoteProject{}, nil
}
func (*countingProjectAdapter) Create(context.Context, projectruntime.CreateRequest) (projectruntime.RemoteProject, error) {
	return projectruntime.RemoteProject{}, nil
}
func (*countingProjectAdapter) Delete(context.Context, string, string) error { return nil }

func TestProjectTeamAuthorizationRunsBeforeSentryLookup(t *testing.T) {
	scheme := authorizationTestScheme(t)
	connection := &sentryv1alpha1.SentryConnection{ObjectMeta: metav1.ObjectMeta{Name: "company-sentry"}, Spec: sentryv1alpha1.SentryConnectionSpec{URL: "https://sentry.example", Organization: "company", Credentials: sentryv1alpha1.ConnectionCredentials{TokenSecretRef: sentryv1alpha1.SecretKeyReference{Name: "token", Key: "token"}}}}
	project := &sentryv1alpha1.SentryProject{ObjectMeta: metav1.ObjectMeta{Name: "checkout", Namespace: "payments", UID: types.UID("project-uid"), Generation: 1, Finalizers: []string{sentryProjectFinalizer}}, Spec: sentryv1alpha1.SentryProjectSpec{Sentry: connection.Name, Team: "security"}}
	base := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(project, connection).WithObjects(connection, project).Build()
	registry := connectionruntime.NewRegistry()
	if _, _, err := registry.Apply(connection.Name, connection.Spec.URL, connectionruntime.SecretInputs{Token: []byte("test")}); err != nil {
		t.Fatal(err)
	}
	metrics, err := NewMetrics(prometheus.NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	authorizer, err := platformpolicy.NewEvaluator(platformpolicy.PlatformConfig{Connection: platformpolicy.ConnectionBinding{Name: connection.Name, Origin: connection.Spec.URL, TokenSecretRef: connection.Spec.Credentials.TokenSecretRef}, DefaultGrant: platformpolicy.Grant{AllowedTeams: []string{"payments"}}})
	if err != nil {
		t.Fatal(err)
	}
	adapter := &countingProjectAdapter{}
	reconciler := &SentryProjectReconciler{Client: base, Scheme: scheme, Registry: registry, Bindings: &binding.Store{Client: base, Namespace: "operator"}, OutputSecrets: base, ManagedBy: "test-operator", Metrics: metrics, PlatformPolicy: authorizer, NewAdapter: func(*sentryapi.Client) projectruntime.Adapter { return adapter }}
	if _, err := reconciler.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Namespace: project.Namespace, Name: project.Name}}); err != nil {
		t.Fatal(err)
	}
	if adapter.calls != 0 {
		t.Fatalf("Sentry project lookups=%d, want 0", adapter.calls)
	}
	updated := &sentryv1alpha1.SentryProject{}
	if err := base.Get(context.Background(), client.ObjectKeyFromObject(project), updated); err != nil {
		t.Fatal(err)
	}
	condition := meta.FindStatusCondition(updated.Status.Conditions, "Ready")
	if condition == nil || condition.Reason != "AuthorizationDenied" {
		t.Fatalf("Ready condition=%#v", condition)
	}
}

func TestProjectDeletionRechecksCurrentPlatformGrant(t *testing.T) {
	scheme := authorizationTestScheme(t)
	now := metav1.Now()
	project := &sentryv1alpha1.SentryProject{
		ObjectMeta: metav1.ObjectMeta{Name: "checkout", Namespace: "payments", UID: types.UID("project-uid"), Generation: 1, Finalizers: []string{sentryProjectFinalizer}, DeletionTimestamp: &now},
		Spec:       sentryv1alpha1.SentryProjectSpec{Sentry: "company-sentry", Team: "payments", Lifecycle: sentryv1alpha1.LifecycleSpec{OnDelete: sentryv1alpha1.OnDeleteDeleteProject}},
	}
	base := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(project).WithObjects(project).Build()
	store := &binding.Store{Client: base, Namespace: "operator"}
	if _, err := store.CreateBinding(context.Background(), authorizationTestBinding(project, "security")); err != nil {
		t.Fatal(err)
	}
	metrics, err := NewMetrics(prometheus.NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	authorizer, err := platformpolicy.NewEvaluator(platformpolicy.PlatformConfig{
		Connection:   platformpolicy.ConnectionBinding{Name: "company-sentry", Origin: "https://sentry.example", TokenSecretRef: sentryv1alpha1.SecretKeyReference{Name: "token", Key: "token"}},
		DefaultGrant: platformpolicy.Grant{AllowedTeams: []string{"payments"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	adapter := &countingProjectAdapter{}
	reconciler := &SentryProjectReconciler{
		Client: base, Scheme: scheme, Registry: connectionruntime.NewRegistry(), Bindings: store, OutputSecrets: base,
		ManagedBy: "test-operator", Metrics: metrics, PlatformPolicy: authorizer, NewAdapter: func(*sentryapi.Client) projectruntime.Adapter { return adapter },
	}
	if _, err := reconciler.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Namespace: project.Namespace, Name: project.Name}}); err != nil {
		t.Fatal(err)
	}
	if adapter.calls != 0 {
		t.Fatalf("unauthorized deletion made %d Sentry lookups", adapter.calls)
	}
	updated := &sentryv1alpha1.SentryProject{}
	if err := base.Get(context.Background(), client.ObjectKeyFromObject(project), updated); err != nil {
		t.Fatal(err)
	}
	condition := meta.FindStatusCondition(updated.Status.Conditions, "Ready")
	if condition == nil || condition.Reason != "AuthorizationDenied" || !containsString(updated.Finalizers, sentryProjectFinalizer) {
		t.Fatalf("deletion condition=%#v finalizers=%v", condition, updated.Finalizers)
	}
}

func TestMonitorDeletionRequiresCurrentParentTeamGrant(t *testing.T) {
	scheme := authorizationTestScheme(t)
	project := &sentryv1alpha1.SentryProject{ObjectMeta: metav1.ObjectMeta{Name: "checkout", Namespace: "payments", UID: types.UID("project-uid"), Generation: 1}, Spec: sentryv1alpha1.SentryProjectSpec{Sentry: "company-sentry", Team: "payments"}}
	base := fake.NewClientBuilder().WithScheme(scheme).WithObjects(project).Build()
	store := &binding.Store{Client: base, Namespace: "operator"}
	if _, err := store.CreateBinding(context.Background(), authorizationTestBinding(project, "security")); err != nil {
		t.Fatal(err)
	}
	authorizer, err := platformpolicy.NewEvaluator(platformpolicy.PlatformConfig{
		Connection:   platformpolicy.ConnectionBinding{Name: "company-sentry", Origin: "https://sentry.example", TokenSecretRef: sentryv1alpha1.SecretKeyReference{Name: "token", Key: "token"}},
		DefaultGrant: platformpolicy.Grant{AllowedTeams: []string{"payments"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := authorizeMonitorDeletion(context.Background(), base, store, authorizer, "payments", "checkout", ""); !errors.Is(err, platformpolicy.ErrAuthorizationDenied) {
		t.Fatalf("monitor deletion authorization error=%v", err)
	}
}

func TestDeniedResourcesWithoutProtectedStateRemainDeletable(t *testing.T) {
	scheme := authorizationTestScheme(t)
	now := metav1.Now()
	project := &sentryv1alpha1.SentryProject{
		ObjectMeta: metav1.ObjectMeta{Name: "invalid-project", Namespace: "payments", UID: types.UID("invalid-project-uid"), Generation: 1, Finalizers: []string{sentryProjectFinalizer}, DeletionTimestamp: &now},
		Spec:       sentryv1alpha1.SentryProjectSpec{Sentry: "wrong-connection", Team: "security"},
	}
	cron := &sentryv1alpha1.SentryCronMonitor{
		ObjectMeta: metav1.ObjectMeta{Name: "invalid-cron", Namespace: "payments", UID: types.UID("invalid-cron-uid"), Generation: 1, Finalizers: []string{sentryCronMonitorFinalizer}, DeletionTimestamp: &now},
		Spec:       sentryv1alpha1.SentryCronMonitorSpec{ProjectRef: "missing-project"},
	}
	base := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(project, cron).WithObjects(project, cron).Build()
	metrics, err := NewMetrics(prometheus.NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	authorizer, err := platformpolicy.NewEvaluator(platformpolicy.PlatformConfig{
		Connection:   platformpolicy.ConnectionBinding{Name: "company-sentry", Origin: "https://sentry.example", TokenSecretRef: sentryv1alpha1.SecretKeyReference{Name: "token", Key: "token"}},
		DefaultGrant: platformpolicy.Grant{AllowedTeams: []string{"payments"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	projectStore := &binding.Store{Client: base, Namespace: "operator"}
	projectReconciler := &SentryProjectReconciler{Client: base, Registry: connectionruntime.NewRegistry(), Bindings: projectStore, OutputSecrets: base, ManagedBy: "test-operator", Metrics: metrics, PlatformPolicy: authorizer}
	if _, err := projectReconciler.Reconcile(context.Background(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(project)}); err != nil {
		t.Fatal(err)
	}
	monitorStore := &monitorstate.Store{Client: base, Namespace: "operator"}
	cronReconciler := &SentryCronMonitorReconciler{Client: base, Registry: connectionruntime.NewRegistry(), ProjectBindings: projectStore, MonitorBindings: monitorStore, Metrics: metrics, PlatformPolicy: authorizer}
	if _, err := cronReconciler.Reconcile(context.Background(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(cron)}); err != nil {
		t.Fatal(err)
	}
	for _, object := range []client.Object{project.DeepCopy(), cron.DeepCopy()} {
		err := base.Get(context.Background(), client.ObjectKeyFromObject(object), object)
		if err == nil && len(object.GetFinalizers()) != 0 {
			t.Fatalf("resource %s retained finalizers %v", client.ObjectKeyFromObject(object), object.GetFinalizers())
		}
		if err != nil && !apierrors.IsNotFound(err) {
			t.Fatal(err)
		}
	}
}

func authorizationTestBinding(project *sentryv1alpha1.SentryProject, primaryTeam string) binding.ProjectBinding {
	return binding.ProjectBinding{
		Version:    binding.CurrentVersion,
		Project:    binding.ProjectReference{Namespace: project.Namespace, Name: project.Name, UID: string(project.UID), Generation: project.Generation},
		Connection: "company-sentry", Installation: "https://sentry.example", Organization: "company", Slug: project.Name,
		Owner: primaryTeam, PrimaryTeam: primaryTeam, Origin: binding.OriginManaged, AccessMode: binding.AccessManage, ExternalIdentity: "remote-id",
		Marker: &binding.Marker{Origin: "managed", Owner: primaryTeam, ManagedBy: "test-operator"}, ManagerUID: string(project.UID), ClaimName: "test-claim",
	}
}

func authorizationTestScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := sentryv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return scheme
}
