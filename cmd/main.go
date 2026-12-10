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
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	// Import all Kubernetes client auth plugins (e.g. Azure, GCP, OIDC, etc.)
	// to ensure that exec-entrypoint and run can make use of them.
	_ "k8s.io/client-go/plugin/pkg/client/auth"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	controllermetrics "sigs.k8s.io/controller-runtime/pkg/metrics"
	"sigs.k8s.io/controller-runtime/pkg/metrics/filters"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	sentryconfigurationv1alpha1 "github.com/Ultrafenrir/sentry-kubernetes-operator/api/v1alpha1"
	alertsruntime "github.com/Ultrafenrir/sentry-kubernetes-operator/internal/alerts"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/audit"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/binding"
	connectionruntime "github.com/Ultrafenrir/sentry-kubernetes-operator/internal/connection"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/controller"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/monitorstate"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/policy"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/sentryapi"
	// +kubebuilder:scaffold:imports
)

var (
	scheme   = runtime.NewScheme()
	setupLog = ctrl.Log.WithName("setup")
)

var requiredCRDKinds = []string{
	"SentryAlertPolicy",
	"SentryConnection",
	"SentryCronMonitor",
	"SentryProject",
	"SentryUptimeMonitor",
}

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))

	utilruntime.Must(sentryconfigurationv1alpha1.AddToScheme(scheme))
	// +kubebuilder:scaffold:scheme
}

// disabledWebhookServer satisfies controller-runtime's manager contract without opening a
// listener. Validation and defaulting for the shipped API are provided by the CRD schema.
type disabledWebhookServer struct {
	mux *http.ServeMux
}

func newDisabledWebhookServer() *disabledWebhookServer {
	return &disabledWebhookServer{mux: http.NewServeMux()}
}

func (*disabledWebhookServer) NeedLeaderElection() bool { return false }

func (*disabledWebhookServer) Register(string, http.Handler) {
	panic("runtime callback server is disabled")
}

func (*disabledWebhookServer) Start(ctx context.Context) error {
	<-ctx.Done()
	return nil
}

func (*disabledWebhookServer) StartedChecker() healthz.Checker {
	return func(*http.Request) error { return nil }
}

func (s *disabledWebhookServer) WebhookMux() *http.ServeMux { return s.mux }

// nolint:gocyclo
func main() {
	var metricsAddr string
	var metricsCertPath, metricsCertName, metricsCertKey string
	var operatorNamespace string
	var stateNamespace string
	var managedBy string
	var authorizationConfig string
	var enableLeaderElection bool
	var leaderElectionID string
	var probeAddr string
	var secureMetrics bool
	var enableHTTP2 bool
	var tlsOpts []func(*tls.Config)
	flag.StringVar(&metricsAddr, "metrics-bind-address", "0", "The address the metrics endpoint binds to. "+
		"Use :8443 for HTTPS or :8080 for HTTP, or leave as 0 to disable the metrics service.")
	flag.StringVar(&probeAddr, "health-probe-bind-address", ":8081", "The address the probe endpoint binds to.")
	flag.BoolVar(&enableLeaderElection, "leader-elect", false,
		"Enable leader election for controller manager. "+
			"Enabling this will ensure there is only one active controller manager.")
	flag.StringVar(&leaderElectionID, "leader-election-id", "sentry-kubernetes-operator", "Leader election lease name.")
	flag.BoolVar(&secureMetrics, "metrics-secure", true,
		"If set, the metrics endpoint is served securely via HTTPS. Use --metrics-secure=false to use HTTP instead.")
	defaultOperatorNamespace := os.Getenv("POD_NAMESPACE")
	flag.StringVar(&operatorNamespace, "operator-namespace", defaultOperatorNamespace,
		"Fixed namespace from which platform-owned connection Secrets are read.")
	defaultStateNamespace := os.Getenv("STATE_NAMESPACE")
	if defaultStateNamespace == "" {
		defaultStateNamespace = defaultOperatorNamespace
	}
	flag.StringVar(&stateNamespace, "state-namespace", defaultStateNamespace,
		"Namespace for protected binding and operation state Secrets.")
	flag.StringVar(&managedBy, "managed-by", "company-sentry-op",
		"Lowercase human-readable operator alias embedded in external ownership markers.")
	flag.StringVar(&authorizationConfig, "authorization-config", "",
		"Platform-owned JSON authorization policy for the connection, teams, adoption, and credential destinations.")
	flag.StringVar(&metricsCertPath, "metrics-cert-path", "",
		"The directory that contains the metrics server certificate.")
	flag.StringVar(&metricsCertName, "metrics-cert-name", "tls.crt", "The name of the metrics server certificate file.")
	flag.StringVar(&metricsCertKey, "metrics-cert-key", "tls.key", "The name of the metrics server key file.")
	flag.BoolVar(&enableHTTP2, "enable-http2", false,
		"If set, HTTP/2 will be enabled for a secure metrics server")
	opts := zap.Options{
		Development: false,
	}
	opts.BindFlags(flag.CommandLine)
	flag.Parse()

	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))
	if operatorNamespace == "" || stateNamespace == "" || leaderElectionID == "" || authorizationConfig == "" {
		setupLog.Error(errors.New("invalid manager configuration"), "Namespaces and leader election ID must be valid")
		os.Exit(1)
	}
	platformPolicy, err := policy.ParsePlatformConfig(authorizationConfig)
	if err != nil {
		setupLog.Error(err, "Platform authorization policy is invalid")
		os.Exit(1)
	}

	// if the enable-http2 flag is false (the default), http/2 should be disabled
	// due to its vulnerabilities. More specifically, disabling http/2 will
	// prevent from being vulnerable to the HTTP/2 Stream Cancellation and
	// Rapid Reset CVEs. For more information see:
	// - https://github.com/advisories/GHSA-qppj-fm5r-hxr3
	// - https://github.com/advisories/GHSA-4374-p667-p6c8
	disableHTTP2 := func(c *tls.Config) {
		setupLog.Info("Disabling HTTP/2")
		c.NextProtos = []string{"http/1.1"}
	}

	if !enableHTTP2 {
		tlsOpts = append(tlsOpts, disableHTTP2)
	}

	// Metrics options configure the controller-runtime server. More info:
	// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.24.1/pkg/metrics/server
	// - https://book.kubebuilder.io/reference/metrics.html
	metricsServerOptions := metricsserver.Options{
		BindAddress:   metricsAddr,
		SecureServing: secureMetrics,
		TLSOpts:       tlsOpts,
	}

	if secureMetrics {
		// FilterProvider is used to protect the metrics endpoint with authn/authz.
		// These configurations ensure that only authorized users and service accounts
		// can access the metrics endpoint. More info:
		// https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.24.1/pkg/metrics/filters#WithAuthenticationAndAuthorization
		metricsServerOptions.FilterProvider = filters.WithAuthenticationAndAuthorization
	}

	// A custom certificate remains available for non-default secure metrics deployments.
	if len(metricsCertPath) > 0 {
		setupLog.Info("Initializing metrics certificate watcher using provided certificates",
			"metrics-cert-path", metricsCertPath, "metrics-cert-name", metricsCertName, "metrics-cert-key", metricsCertKey)

		metricsServerOptions.CertDir = metricsCertPath
		metricsServerOptions.CertName = metricsCertName
		metricsServerOptions.KeyName = metricsCertKey
	}

	restConfig := ctrl.GetConfigOrDie()
	mgr, err := ctrl.NewManager(restConfig, ctrl.Options{
		Scheme:                 scheme,
		Client:                 client.Options{Cache: &client.CacheOptions{DisableFor: []client.Object{&corev1.Secret{}}}},
		Metrics:                metricsServerOptions,
		WebhookServer:          newDisabledWebhookServer(),
		HealthProbeBindAddress: probeAddr,
		LeaderElection:         enableLeaderElection,
		LeaderElectionID:       leaderElectionID,
		// LeaderElectionReleaseOnCancel defines if the leader should step down voluntarily
		// when the Manager ends. This requires the binary to immediately end when the
		// Manager is stopped, otherwise, this setting is unsafe. Setting this significantly
		// speeds up voluntary leader transitions as the new leader don't have to wait
		// LeaseDuration time first.
		//
		// In the default scaffold provided, the program ends immediately after
		// the manager stops, so would be fine to enable this option. However,
		// if you are doing or is intended to do any operation such as perform cleanups
		// after the manager stops then its usage might be unsafe.
		// LeaderElectionReleaseOnCancel: true,
	})
	if err != nil {
		setupLog.Error(err, "Failed to start manager")
		os.Exit(1)
	}
	if err := verifyRequiredCRDs(mgr.GetRESTMapper()); err != nil {
		setupLog.Error(err, "Cannot start controllers until every required CRD is installed")
		os.Exit(1)
	}
	controllerMetrics, err := controller.NewMetrics(controllermetrics.Registry)
	if err != nil {
		setupLog.Error(err, "Failed to initialize controller metrics")
		os.Exit(1)
	}

	connectionRegistry := connectionruntime.NewRegistry()
	uncachedClient, err := client.New(restConfig, client.Options{
		HTTPClient: mgr.GetHTTPClient(),
		Scheme:     mgr.GetScheme(),
		Mapper:     mgr.GetRESTMapper(),
	})
	if err != nil {
		setupLog.Error(err, "Failed to create uncached protected-state and output Secret client")
		os.Exit(1)
	}
	// Protected records are compare-and-swap state. Reading them through the
	// informer cache can return an old resourceVersion immediately after a
	// successful mutation and publish a false transient failure. Use direct API
	// reads for bindings, journals and monitor state as well as output Secrets.
	bindingStore := &binding.Store{Client: uncachedClient, Namespace: stateNamespace}
	monitorBindingStore := &monitorstate.Store{Client: uncachedClient, Namespace: stateNamespace}
	cleanupContext, cancelCleanup := context.WithTimeout(context.Background(), 30*time.Second)
	legacyAuditRecords, err := audit.PurgeLegacyRecords(cleanupContext, uncachedClient, stateNamespace)
	cancelCleanup()
	if err != nil {
		setupLog.Error(err, "Failed to remove obsolete per-event audit Secrets")
		os.Exit(1)
	}
	if legacyAuditRecords > 0 {
		setupLog.Info("Removed obsolete per-event audit Secrets", "count", legacyAuditRecords)
	}
	mutationAudit := &audit.LogSink{Logger: ctrl.Log.WithName("mutation-audit")}
	if err := (&controller.SentryConnectionReconciler{
		Client:            mgr.GetClient(),
		SecretReader:      uncachedClient,
		Scheme:            mgr.GetScheme(),
		OperatorNamespace: operatorNamespace,
		Registry:          connectionRegistry,
		Recorder:          mgr.GetEventRecorder("sentryconnection-controller"),
		Metrics:           controllerMetrics,
		PlatformPolicy:    platformPolicy,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "sentryconnection")
		os.Exit(1)
	}
	if err := (&controller.SentryAlertPolicyReconciler{
		Client: mgr.GetClient(), Bindings: bindingStore,
		Recorder: mgr.GetEventRecorder("sentryalertpolicy-controller"), Metrics: controllerMetrics,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "sentryalertpolicy")
		os.Exit(1)
	}
	if err := (&controller.SentryProjectReconciler{
		Client:         mgr.GetClient(),
		Scheme:         mgr.GetScheme(),
		Registry:       connectionRegistry,
		Bindings:       bindingStore,
		OutputSecrets:  uncachedClient,
		ManagedBy:      managedBy,
		Recorder:       mgr.GetEventRecorder("sentryproject-controller"),
		Metrics:        controllerMetrics,
		Audit:          mutationAudit,
		PlatformPolicy: platformPolicy,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "sentryproject")
		os.Exit(1)
	}
	if err := (&controller.SentryCronMonitorReconciler{
		Client: mgr.GetClient(), Scheme: mgr.GetScheme(), Registry: connectionRegistry,
		ProjectBindings: bindingStore, MonitorBindings: monitorBindingStore,
		Audit:          mutationAudit,
		PlatformPolicy: platformPolicy,
		Recorder:       mgr.GetEventRecorder("sentrycronmonitor-controller"), Metrics: controllerMetrics,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "sentrycronmonitor")
		os.Exit(1)
	}
	if err := (&controller.SentryUptimeMonitorReconciler{
		Client: mgr.GetClient(), Scheme: mgr.GetScheme(), Registry: connectionRegistry,
		ProjectBindings: bindingStore, MonitorBindings: monitorBindingStore, SecretClient: uncachedClient,
		Audit:          mutationAudit,
		PlatformPolicy: platformPolicy,
		Recorder:       mgr.GetEventRecorder("sentryuptimemonitor-controller"), Metrics: controllerMetrics,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "sentryuptimemonitor")
		os.Exit(1)
	}
	// Run orphan maintenance only on the elected manager and only after the shared cache is
	// synchronized. This prevents non-leader replicas from racing active reconciliation while
	// still cleaning verified records left by older controller versions.
	if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		if !mgr.GetCache().WaitForCacheSync(ctx) {
			return nil
		}
		removed, cleanupErr := pruneOrphanedVerifiedAlertJournals(ctx, mgr.GetClient(), bindingStore)
		if cleanupErr != nil {
			return cleanupErr
		}
		if removed > 0 {
			setupLog.Info("Removed orphaned verified alert journals", "count", removed)
		}
		<-ctx.Done()
		return nil
	})); err != nil {
		setupLog.Error(err, "Failed to register protected-state maintenance")
		os.Exit(1)
	}
	// +kubebuilder:scaffold:builder

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		setupLog.Error(err, "Failed to set up health check")
		os.Exit(1)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		setupLog.Error(err, "Failed to set up ready check")
		os.Exit(1)
	}

	setupLog.Info("Starting manager")
	if err := mgr.Start(ctrl.SetupSignalHandler()); err != nil {
		setupLog.Error(err, "Failed to run manager")
		os.Exit(1)
	}
}

func pruneOrphanedVerifiedAlertJournals(ctx context.Context, kube client.Client, journal sentryapi.OperationJournal) (int, error) {
	connections := &sentryconfigurationv1alpha1.SentryConnectionList{}
	if err := kube.List(ctx, connections); err != nil {
		return 0, err
	}
	organizations := make(map[string]string, len(connections.Items))
	for index := range connections.Items {
		connection := &connections.Items[index]
		organizations[connection.Name] = connection.Spec.Organization
	}
	projects := &sentryconfigurationv1alpha1.SentryProjectList{}
	if err := kube.List(ctx, projects); err != nil {
		return 0, err
	}
	active := make([]alertsruntime.ProjectScope, 0, len(projects.Items))
	unresolvedSlugs := make(map[string]bool)
	for index := range projects.Items {
		project := &projects.Items[index]
		organization, found := organizations[project.Spec.Sentry]
		if !found || organization == "" {
			unresolvedSlugs[project.Name] = true
			continue
		}
		active = append(active, alertsruntime.ProjectScope{Organization: organization, ProjectSlug: project.Name})
	}
	return alertsruntime.PruneOrphanedVerifiedJournals(ctx, journal, active, unresolvedSlugs)
}

func verifyRequiredCRDs(mapper meta.RESTMapper) error {
	missing := make([]string, 0)
	for _, kind := range requiredCRDKinds {
		_, err := mapper.RESTMapping(schema.GroupKind{Group: sentryconfigurationv1alpha1.GroupVersion.Group, Kind: kind}, sentryconfigurationv1alpha1.GroupVersion.Version)
		if err != nil {
			missing = append(missing, kind)
		}
	}
	if len(missing) != 0 {
		return fmt.Errorf("missing sentryconfiguration.io/v1alpha1 CRDs for kinds: %s", strings.Join(missing, ", "))
	}
	return nil
}
