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

package audit

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestPurgeLegacyRecordsDeletesOnlyOperatorAuditSecrets(t *testing.T) {
	t.Parallel()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	labels := map[string]string{legacyRecordTypeLabel: legacyRecordTypeAudit, "app.kubernetes.io/managed-by": "sentry-kubernetes-operator"}
	kubeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: "operator", Name: legacyAuditNamePrefix + "old", Labels: labels}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: "operator", Name: "unrelated", Labels: labels}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: "operator", Name: "sentry-binding", Labels: map[string]string{legacyRecordTypeLabel: "project-binding"}}},
	).Build()
	deleted, err := PurgeLegacyRecords(context.Background(), kubeClient, "operator")
	if err != nil || deleted != 1 {
		t.Fatalf("deleted=%d err=%v", deleted, err)
	}
	remaining := &corev1.SecretList{}
	if err := kubeClient.List(context.Background(), remaining, client.InNamespace("operator")); err != nil || len(remaining.Items) != 2 {
		t.Fatalf("remaining=%v err=%v", remaining.Items, err)
	}
}
