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

package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	sentryv1alpha1 "github.com/Ultrafenrir/sentry-kubernetes-operator/api/v1alpha1"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/sentryapi"
)

func TestVerifyRequiredCRDs(t *testing.T) {
	mapper := meta.NewDefaultRESTMapper([]schema.GroupVersion{sentryv1alpha1.GroupVersion})
	for _, kind := range requiredCRDKinds {
		mapper.Add(schema.GroupVersionKind{Group: sentryv1alpha1.GroupVersion.Group, Version: sentryv1alpha1.GroupVersion.Version, Kind: kind}, meta.RESTScopeRoot)
	}
	if err := verifyRequiredCRDs(mapper); err != nil {
		t.Fatalf("verifyRequiredCRDs() error = %v", err)
	}
}

func TestVerifyRequiredCRDsReportsEveryMissingKind(t *testing.T) {
	mapper := meta.NewDefaultRESTMapper([]schema.GroupVersion{sentryv1alpha1.GroupVersion})
	err := verifyRequiredCRDs(mapper)
	if err == nil {
		t.Fatal("verifyRequiredCRDs() succeeded without mappings")
	}
	for _, kind := range requiredCRDKinds {
		if !strings.Contains(err.Error(), kind) {
			t.Errorf("error %q does not name missing kind %q", err, kind)
		}
	}
}

func TestPruneOrphanedVerifiedAlertJournalsUsesLiveConnectionScopes(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := sentryv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&sentryv1alpha1.SentryConnection{ObjectMeta: metav1.ObjectMeta{Name: "main"}, Spec: sentryv1alpha1.SentryConnectionSpec{Organization: "company"}},
		&sentryv1alpha1.SentryProject{ObjectMeta: metav1.ObjectMeta{Name: "live", Namespace: "payments"}, Spec: sentryv1alpha1.SentryProjectSpec{Sentry: "main"}},
		&sentryv1alpha1.SentryProject{ObjectMeta: metav1.ObjectMeta{Name: "unresolved", Namespace: "payments"}, Spec: sentryv1alpha1.SentryProjectSpec{Sentry: "missing"}},
	).Build()
	journal := &mainTestJournal{operations: map[string]sentryapi.Operation{}}
	add := func(key string, phase sentryapi.OperationPhase) {
		journal.operations[key] = sentryapi.Operation{Key: key, Phase: phase}
	}
	add("alerts:ensure:company:live:rule", sentryapi.OperationVerified)
	add("alerts:ensure:other:unresolved:rule", sentryapi.OperationVerified)
	add("alerts:ensure:company:orphan:rule", sentryapi.OperationVerified)
	add("alerts:update:company:orphan:rule", sentryapi.OperationSubmitted)

	removed, err := pruneOrphanedVerifiedAlertJournals(context.Background(), kube, journal)
	if err != nil || removed != 1 {
		t.Fatalf("removed=%d err=%v", removed, err)
	}
	if len(journal.operations) != 3 || journal.operations["alerts:update:company:orphan:rule"].Phase != sentryapi.OperationSubmitted {
		t.Fatalf("journals after cleanup = %#v", journal.operations)
	}
}

type mainTestJournal struct {
	operations map[string]sentryapi.Operation
}

func (j *mainTestJournal) Load(_ context.Context, key string) (sentryapi.Operation, bool, error) {
	operation, found := j.operations[key]
	return operation, found, nil
}

func (j *mainTestJournal) CompareAndSwap(context.Context, int64, sentryapi.Operation) error {
	return errors.New("not implemented")
}

func (j *mainTestJournal) ListOperations(context.Context) ([]sentryapi.Operation, error) {
	result := make([]sentryapi.Operation, 0, len(j.operations))
	for _, operation := range j.operations {
		result = append(result, operation)
	}
	return result, nil
}

func (j *mainTestJournal) DeleteOperation(_ context.Context, key string) error {
	operation, found := j.operations[key]
	if !found {
		return nil
	}
	if operation.Phase != sentryapi.OperationVerified {
		return errors.New("uncertain operation")
	}
	delete(j.operations, key)
	return nil
}
