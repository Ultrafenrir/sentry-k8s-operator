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
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	legacyRecordTypeLabel = "sentryconfiguration.io/record-type"
	legacyRecordTypeAudit = "mutation-audit"
	legacyAuditNamePrefix = "sentry-audit-"
)

// PurgeLegacyRecords removes the obsolete per-event audit Secrets created by
// earlier alpha builds. Mutation audits are now structured log records; protected
// bindings and operation journals remain untouched.
func PurgeLegacyRecords(ctx context.Context, kubeClient client.Client, namespace string) (int, error) {
	if kubeClient == nil || namespace == "" {
		return 0, ErrInvalidEvent
	}
	secrets := &corev1.SecretList{}
	if err := kubeClient.List(ctx, secrets, client.InNamespace(namespace), client.MatchingLabels{legacyRecordTypeLabel: legacyRecordTypeAudit}); err != nil {
		return 0, err
	}
	deleted := 0
	for index := range secrets.Items {
		secret := &secrets.Items[index]
		if !strings.HasPrefix(secret.Name, legacyAuditNamePrefix) || secret.Labels["app.kubernetes.io/managed-by"] != "sentry-kubernetes-operator" {
			continue
		}
		resourceVersion := secret.ResourceVersion
		stub := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: secret.Name}}
		if err := kubeClient.Delete(ctx, stub, client.Preconditions{ResourceVersion: &resourceVersion}); err != nil && !apierrors.IsNotFound(err) {
			return deleted, err
		}
		deleted++
	}
	return deleted, nil
}
