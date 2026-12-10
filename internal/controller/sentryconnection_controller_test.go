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
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	sentryconfigurationv1alpha1 "github.com/Ultrafenrir/sentry-kubernetes-operator/api/v1alpha1"
	connectionruntime "github.com/Ultrafenrir/sentry-kubernetes-operator/internal/connection"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/sentryapi"
)

var _ = Describe("SentryConnection Controller", func() {
	It("names the exact CA Secret input when a loaded bundle is not usable PEM", func() {
		resource := &sentryconfigurationv1alpha1.SentryConnection{
			Spec: sentryconfigurationv1alpha1.SentryConnectionSpec{
				Credentials: sentryconfigurationv1alpha1.ConnectionCredentials{
					CABundleSecretRef: &sentryconfigurationv1alpha1.SecretKeyReference{Name: "private-ca", Key: "ca.crt"},
				},
			},
		}
		reason, message := clientConfigurationFailure(resource, "sentry-operator")
		Expect(reason).To(Equal("CABundleInvalid"))
		Expect(message).To(ContainSubstring(`Secret "private-ca" key "ca.crt"`))
		Expect(message).To(ContainSubstring(`operator namespace "sentry-operator"`))
		Expect(message).To(ContainSubstring("PEM format"))
	})

	DescribeTable("classifies organization probe failures into actionable status",
		func(apiErr *sentryapi.APIError, credentialsStatus metav1.ConditionStatus, credentialsReason, readyReason, messageFragment string) {
			failure := classifyConnectionProbeFailure(apiErr, "acme")
			Expect(failure.credentialsStatus).To(Equal(credentialsStatus))
			Expect(failure.credentialsReason).To(Equal(credentialsReason))
			Expect(failure.readyReason).To(Equal(readyReason))
			Expect(failure.readyMessage).To(ContainSubstring(messageFragment))
		},
		Entry("rejected token", &sentryapi.APIError{Kind: sentryapi.ErrorUnauthorized, StatusCode: http.StatusUnauthorized}, metav1.ConditionFalse, "CredentialsRejected", "CredentialsRejected", "HTTP 401"),
		Entry("missing organization access", &sentryapi.APIError{Kind: sentryapi.ErrorPermissionDenied, StatusCode: http.StatusForbidden}, metav1.ConditionTrue, "CredentialsAccepted", "OrganizationAccessDenied", "HTTP 403"),
		Entry("wrong or hidden organization", &sentryapi.APIError{Kind: sentryapi.ErrorNotFound, StatusCode: http.StatusNotFound}, metav1.ConditionUnknown, "CredentialsNotVerified", "OrganizationNotFoundOrInaccessible", "spec.organization"),
		Entry("network failure", &sentryapi.APIError{Kind: sentryapi.ErrorTransport}, metav1.ConditionUnknown, "CredentialsNotVerified", "SentryUnreachable", "DNS"),
		Entry("TLS certificate failure", &sentryapi.APIError{Kind: sentryapi.ErrorTransport, TransportCause: sentryapi.TransportCauseTLSCertificate}, metav1.ConditionUnknown, "CredentialsNotVerified", "TLSCertificateRejected", "caBundleSecretRef"),
		Entry("TLS protocol failure", &sentryapi.APIError{Kind: sentryapi.ErrorTransport, TransportCause: sentryapi.TransportCauseTLSHandshake}, metav1.ConditionUnknown, "CredentialsNotVerified", "TLSHandshakeFailed", "scheme and port"),
		Entry("DNS failure", &sentryapi.APIError{Kind: sentryapi.ErrorTransport, TransportCause: sentryapi.TransportCauseDNS}, metav1.ConditionUnknown, "CredentialsNotVerified", "SentryDNSFailure", "cluster DNS"),
		Entry("timeout", &sentryapi.APIError{Kind: sentryapi.ErrorTimeout}, metav1.ConditionUnknown, "CredentialsNotVerified", "SentryTimeout", "timed out"),
		Entry("rate limit", &sentryapi.APIError{Kind: sentryapi.ErrorRateLimited, StatusCode: http.StatusTooManyRequests}, metav1.ConditionUnknown, "CredentialsNotVerified", "SentryRateLimited", "HTTP 429"),
	)

	It("reports a missing bound connection Secret without dynamic metric labels", func() {
		const connectionCount = 1
		loadContext, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		DeferCleanup(cancel)
		names := make([]string, connectionCount)
		for index := range connectionCount {
			names[index] = fmt.Sprintf("load-connection-%02d", index)
			resource := &sentryconfigurationv1alpha1.SentryConnection{
				ObjectMeta: metav1.ObjectMeta{Name: names[index]},
				Spec: sentryconfigurationv1alpha1.SentryConnectionSpec{
					URL: "https://sentry.example.invalid", Organization: "company",
					Credentials: sentryconfigurationv1alpha1.ConnectionCredentials{
						TokenSecretRef: sentryconfigurationv1alpha1.SecretKeyReference{
							Name: fmt.Sprintf("missing-load-secret-%02d", index), Key: "token",
						},
					},
				},
			}
			Expect(k8sClient.Create(loadContext, resource)).To(Succeed())
		}
		DeferCleanup(func() {
			for _, name := range names {
				resource := &sentryconfigurationv1alpha1.SentryConnection{ObjectMeta: metav1.ObjectMeta{Name: name}}
				if err := k8sClient.Delete(context.Background(), resource); err != nil {
					Expect(errors.IsNotFound(err)).To(BeTrue())
				}
			}
		})

		metrics, err := NewMetrics(prometheus.NewRegistry())
		Expect(err).NotTo(HaveOccurred())
		reconciler := &SentryConnectionReconciler{
			Client: k8sClient, SecretReader: k8sClient, Scheme: k8sClient.Scheme(), OperatorNamespace: "default",
			Registry: connectionruntime.NewRegistry(), Metrics: metrics,
			PlatformPolicy: testPlatformPolicy(names[0], "https://sentry.example.invalid", "missing-load-secret-00", "token"),
		}
		type reconcileResult struct {
			name   string
			result reconcile.Result
			err    error
		}
		results := make(chan reconcileResult, connectionCount)
		start := make(chan struct{})
		var wait sync.WaitGroup
		wait.Add(connectionCount)
		for _, name := range names {
			go func() {
				defer wait.Done()
				<-start
				result, err := reconciler.Reconcile(loadContext, reconcile.Request{NamespacedName: types.NamespacedName{Name: name}})
				results <- reconcileResult{name: name, result: result, err: err}
			}()
		}
		close(start)
		wait.Wait()
		close(results)
		for result := range results {
			Expect(result.err).NotTo(HaveOccurred(), result.name)
			Expect(result.result.RequeueAfter).To(BeNumerically(">", 0), result.name)
		}

		for _, name := range names {
			resource := &sentryconfigurationv1alpha1.SentryConnection{}
			Expect(k8sClient.Get(loadContext, types.NamespacedName{Name: name}, resource)).To(Succeed())
			Expect(resource.Status.Conditions).To(ContainElement(And(
				HaveField("Type", "CredentialsReady"),
				HaveField("Status", metav1.ConditionFalse),
				HaveField("Reason", "SecretInputInvalid"),
			)))
			Expect(resource.Status.Conditions).To(ContainElement(And(
				HaveField("Type", "Ready"),
				HaveField("Status", metav1.ConditionFalse),
				HaveField("Reason", "SecretInputInvalid"),
			)))
		}
		reconcileMetric := &dto.Metric{}
		Expect(metrics.reconciles.WithLabelValues(controllerConnection, "requeue").Write(reconcileMetric)).To(Succeed())
		Expect(reconcileMetric.GetCounter().GetValue()).To(Equal(float64(connectionCount)))
		conditionMetric := &dto.Metric{}
		Expect(metrics.conditionTransitions.WithLabelValues(controllerConnection, "CredentialsReady", "False").Write(conditionMetric)).To(Succeed())
		Expect(conditionMetric.GetCounter().GetValue()).To(Equal(float64(connectionCount)))
	})

	Context("When reconciling a resource", func() {
		const (
			resourceName      = "test-resource"
			operatorNamespace = "default"
		)

		ctx := context.Background()

		typeNamespacedName := types.NamespacedName{
			Name: resourceName,
		}
		sentryconnection := &sentryconfigurationv1alpha1.SentryConnection{}

		BeforeEach(func() {
			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "sentry-token", Namespace: operatorNamespace},
				Data:       map[string][]byte{"token": []byte("token-one")},
			}
			if err := k8sClient.Create(ctx, secret); err != nil && !errors.IsAlreadyExists(err) {
				Expect(err).NotTo(HaveOccurred())
			}
			By("creating the custom resource for the Kind SentryConnection")
			err := k8sClient.Get(ctx, typeNamespacedName, sentryconnection)
			if err != nil && errors.IsNotFound(err) {
				resource := &sentryconfigurationv1alpha1.SentryConnection{
					ObjectMeta: metav1.ObjectMeta{
						Name: resourceName,
					},
					Spec: sentryconfigurationv1alpha1.SentryConnectionSpec{
						URL:          "https://sentry.example.test",
						Organization: "company",
						Credentials: sentryconfigurationv1alpha1.ConnectionCredentials{
							TokenSecretRef: sentryconfigurationv1alpha1.SecretKeyReference{
								Name: "sentry-token",
								Key:  "token",
							},
						},
					},
				}
				Expect(k8sClient.Create(ctx, resource)).To(Succeed())
			}
		})

		AfterEach(func() {
			// TODO(user): Cleanup logic after each test, like removing the resource instance.
			resource := &sentryconfigurationv1alpha1.SentryConnection{}
			err := k8sClient.Get(ctx, typeNamespacedName, resource)
			Expect(err).NotTo(HaveOccurred())

			By("Cleanup the specific resource instance SentryConnection")
			Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
			secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "sentry-token", Namespace: operatorNamespace}}
			if err := k8sClient.Delete(ctx, secret); err != nil {
				Expect(errors.IsNotFound(err)).To(BeTrue())
			}
		})
		It("loads and polls rotated Secret inputs without recreating the connection client", func() {
			By("Reconciling the created resource")
			registry := connectionruntime.NewRegistry()
			controllerReconciler := &SentryConnectionReconciler{
				Client:            k8sClient,
				SecretReader:      k8sClient,
				Scheme:            k8sClient.Scheme(),
				OperatorNamespace: operatorNamespace,
				Registry:          registry,
				PlatformPolicy:    testPlatformPolicy(resourceName, "https://sentry.example.test", "sentry-token", "token"),
				ProbeConnection: func(context.Context, *sentryapi.Client, string) (string, error) {
					return "company", nil
				},
			}

			_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: typeNamespacedName,
			})
			Expect(err).NotTo(HaveOccurred())
			clientBefore, found := registry.Get(resourceName)
			Expect(found).To(BeTrue())
			versionBefore, found := registry.Versions(resourceName)
			Expect(found).To(BeTrue())

			secret := &corev1.Secret{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "sentry-token", Namespace: operatorNamespace}, secret)).To(Succeed())
			secret.Data["token"] = []byte("token-two")
			Expect(k8sClient.Update(ctx, secret)).To(Succeed())
			_, err = controllerReconciler.Reconcile(ctx, reconcile.Request{NamespacedName: typeNamespacedName})
			Expect(err).NotTo(HaveOccurred())
			clientAfter, found := registry.Get(resourceName)
			Expect(found).To(BeTrue())
			versionAfter, _ := registry.Versions(resourceName)
			Expect(clientAfter).To(BeIdenticalTo(clientBefore))
			Expect(versionAfter).NotTo(Equal(versionBefore))

			updated := &sentryconfigurationv1alpha1.SentryConnection{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, updated)).To(Succeed())
			Expect(updated.Status.Conditions).To(ContainElement(And(
				HaveField("Type", "CredentialsReady"),
				HaveField("Status", metav1.ConditionTrue),
			)))
			Expect(updated.Status.Conditions).To(ContainElement(And(
				HaveField("Type", "Ready"),
				HaveField("Status", metav1.ConditionTrue),
				HaveField("Reason", "ConnectionVerified"),
			)))
		})
		It("rejects invalid cross-field configuration before creating or probing a client", func() {
			resource := &sentryconfigurationv1alpha1.SentryConnection{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, resource)).To(Succeed())
			resource.Spec.URL = "http://sentry.example.test"
			Expect(k8sClient.Update(ctx, resource)).To(Succeed())

			probes := 0
			registry := connectionruntime.NewRegistry()
			_, _, err := registry.Apply(resourceName, "https://sentry.example.test", connectionruntime.SecretInputs{Token: []byte("test")})
			Expect(err).NotTo(HaveOccurred())
			_, found := registry.Get(resourceName)
			Expect(found).To(BeTrue())
			reconciler := &SentryConnectionReconciler{
				Client: k8sClient, SecretReader: k8sClient, Scheme: k8sClient.Scheme(), OperatorNamespace: operatorNamespace, Registry: registry,
				PlatformPolicy: testPlatformPolicy(resourceName, "https://sentry.example.test", "sentry-token", "token"),
				ProbeConnection: func(context.Context, *sentryapi.Client, string) (string, error) {
					probes++
					return "company", nil
				},
			}
			result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: typeNamespacedName})
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(Equal(reconcile.Result{}))
			Expect(probes).To(Equal(0))
			_, found = registry.Get(resourceName)
			Expect(found).To(BeFalse())

			updated := &sentryconfigurationv1alpha1.SentryConnection{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, updated)).To(Succeed())
			Expect(updated.Status.Conditions).To(ContainElement(And(
				HaveField("Type", "Ready"),
				HaveField("Status", metav1.ConditionFalse),
				HaveField("Reason", "SpecInvalid"),
			)))
		})
	})
})
