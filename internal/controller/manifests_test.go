package controller

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"

	sentryv1alpha1 "github.com/Ultrafenrir/sentry-kubernetes-operator/api/v1alpha1"
	"github.com/Ultrafenrir/sentry-kubernetes-operator/internal/validation"
)

func TestClusterSecretRBACIsRestrictedToFixedNamespaceSecrets(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile("../../charts/sentry-kubernetes-operator/templates/rbac.yaml")
	if err != nil {
		t.Fatal(err)
	}
	template := string(content)
	for _, required := range []string{
		`resourceNames: ["sentry-dsn"]`,
		`verbs: ["get", "patch", "update", "delete"]`,
		`resources: ["secrets"]
    verbs: ["create"]`,
		`resourceNames: ["sentry-project-inputs"]`,
		`verbs: ["get"]`,
	} {
		if !strings.Contains(template, required) {
			t.Fatalf("RBAC template is missing %q", required)
		}
	}
	clusterRole := strings.Split(template, "kind: ClusterRoleBinding")[0]
	if strings.Contains(clusterRole, `verbs: ["create", "delete"`) ||
		strings.Contains(clusterRole, `resources: ["secrets"]
    verbs: ["get"`) ||
		strings.Contains(clusterRole, `resources: ["secrets"]
    verbs: ["list"`) {
		t.Fatal("ClusterRole grants unrestricted Secret mutation")
	}
}

func TestCRDsDoNotRequireCELValidationSupport(t *testing.T) {
	t.Parallel()

	paths := []string{
		"../../charts/sentry-kubernetes-operator/crds/sentryconfiguration.io_sentryalertpolicies.yaml",
		"../../charts/sentry-kubernetes-operator/crds/sentryconfiguration.io_sentryconnections.yaml",
		"../../charts/sentry-kubernetes-operator/crds/sentryconfiguration.io_sentrycronmonitors.yaml",
		"../../charts/sentry-kubernetes-operator/crds/sentryconfiguration.io_sentryprojects.yaml",
		"../../charts/sentry-kubernetes-operator/crds/sentryconfiguration.io_sentryuptimemonitors.yaml",
	}
	for _, path := range paths {
		objects := readManifestObjects(t, path)
		if len(objects) != 1 {
			t.Fatalf("%s contains %d objects, want 1", path, len(objects))
		}
		if containsMapKey(objects[0].Object, "x-kubernetes-validations") {
			t.Fatalf("%s requires CRD CEL validation support", path)
		}
	}
}

func TestHelmChartContainsEveryControllerCRD(t *testing.T) {
	t.Parallel()
	paths, err := filepath.Glob("../../charts/sentry-kubernetes-operator/crds/*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 5 {
		t.Fatalf("chart contains %d CRD manifests, want exactly 5: %v", len(paths), paths)
	}
	want := map[string]bool{
		"SentryAlertPolicy":   false,
		"SentryConnection":    false,
		"SentryCronMonitor":   false,
		"SentryProject":       false,
		"SentryUptimeMonitor": false,
	}
	for _, path := range paths {
		objects := readManifestObjects(t, path)
		if len(objects) != 1 {
			t.Fatalf("%s contains %d objects, want 1", path, len(objects))
		}
		kind, _, _ := unstructured.NestedString(objects[0].Object, "spec", "names", "kind")
		if _, found := want[kind]; !found {
			t.Fatalf("%s declares unexpected CRD kind %q", path, kind)
		}
		if want[kind] {
			t.Fatalf("CRD kind %q is declared more than once", kind)
		}
		want[kind] = true
	}
	for kind, found := range want {
		if !found {
			t.Errorf("chart is missing CRD kind %q", kind)
		}
	}
}

func TestVersionedDocumentationExamplesMatchPublicValidation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		path    string
		profile sentryv1alpha1.AlertCompatibilityProfile
		kinds   map[string]int
	}{
		{
			path: "../../docs/examples/sentry-24.7.1/connection.yaml", profile: sentryv1alpha1.AlertCompatibilitySentry24,
			kinds: map[string]int{"SentryConnection": 1},
		},
		{
			path: "../../docs/examples/sentry-24.7.1/alert-policy.yaml", profile: sentryv1alpha1.AlertCompatibilitySentry24,
			kinds: map[string]int{"SentryAlertPolicy": 1},
		},
		{
			path: "../../docs/examples/sentry-24.7.1/project.yaml", profile: sentryv1alpha1.AlertCompatibilitySentry24,
			kinds: map[string]int{"SentryProject": 1},
		},
		{
			path: "../../docs/examples/sentry-24.7.1/cron-monitor.yaml", profile: sentryv1alpha1.AlertCompatibilitySentry24,
			kinds: map[string]int{"SentryCronMonitor": 1},
		},
		{
			path: "../../docs/examples/manifests/sentry-24.7.1.yaml", profile: sentryv1alpha1.AlertCompatibilitySentry24,
			kinds: map[string]int{"SentryAlertPolicy": 1, "SentryProject": 1, "SentryCronMonitor": 1},
		},
		{
			path: "../../docs/examples/sentry-26.10.1/connection.yaml", profile: sentryv1alpha1.AlertCompatibilitySentry26,
			kinds: map[string]int{"SentryConnection": 1},
		},
		{
			path: "../../docs/examples/sentry-26.10.1/alert-policy.yaml", profile: sentryv1alpha1.AlertCompatibilitySentry26,
			kinds: map[string]int{"SentryAlertPolicy": 1},
		},
		{
			path: "../../docs/examples/sentry-26.10.1/project.yaml", profile: sentryv1alpha1.AlertCompatibilitySentry26,
			kinds: map[string]int{"SentryProject": 1},
		},
		{
			path: "../../docs/examples/sentry-26.10.1/cron-monitor.yaml", profile: sentryv1alpha1.AlertCompatibilitySentry26,
			kinds: map[string]int{"SentryCronMonitor": 1},
		},
		{
			path: "../../docs/examples/sentry-26.10.1/uptime-monitor.yaml", profile: sentryv1alpha1.AlertCompatibilitySentry26,
			kinds: map[string]int{"SentryUptimeMonitor": 1},
		},
		{
			path: "../../docs/examples/manifests/sentry-26.10.1.yaml", profile: sentryv1alpha1.AlertCompatibilitySentry26,
			kinds: map[string]int{"SentryAlertPolicy": 1, "SentryProject": 1, "SentryCronMonitor": 1, "SentryUptimeMonitor": 1},
		},
	}
	standalonePaths, err := filepath.Glob("../../docs/examples/sentry-*/*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(standalonePaths) != len(tests)-2 {
		t.Fatalf("found %d standalone example manifests, but %d are covered by validation cases", len(standalonePaths), len(tests)-2)
	}
	for _, test := range tests {
		test := test
		t.Run(filepath.Base(test.path), func(t *testing.T) {
			found := map[string]int{}
			for _, object := range readManifestObjects(t, test.path) {
				found[object.GetKind()]++
				switch object.GetKind() {
				case "SentryConnection":
					resource := &sentryv1alpha1.SentryConnection{}
					if err := runtime.DefaultUnstructuredConverter.FromUnstructured(object.Object, resource); err != nil {
						t.Fatal(err)
					}
					if err := validation.Connection(resource.Spec); err != nil {
						t.Fatalf("%s/%s: %v", object.GetKind(), object.GetName(), err)
					}
					if resource.Spec.Compatibility == nil || resource.Spec.Compatibility.Alerts != test.profile {
						t.Fatalf("%s/%s profile = %#v, want %s", object.GetKind(), object.GetName(), resource.Spec.Compatibility, test.profile)
					}
				case "SentryAlertPolicy":
					resource := &sentryv1alpha1.SentryAlertPolicy{}
					if err := runtime.DefaultUnstructuredConverter.FromUnstructured(object.Object, resource); err != nil {
						t.Fatal(err)
					}
					if err := validation.AlertPolicy(resource.Spec); err != nil {
						t.Fatalf("%s/%s: %v", object.GetKind(), object.GetName(), err)
					}
					alerts := resource.Spec.Alerts
					if err := validation.ProjectCompatibility(sentryv1alpha1.SentryProjectSpec{Alerts: &alerts}, test.profile); err != nil {
						t.Fatalf("%s/%s compatibility: %v", object.GetKind(), object.GetName(), err)
					}
				case "SentryProject":
					resource := &sentryv1alpha1.SentryProject{}
					if err := runtime.DefaultUnstructuredConverter.FromUnstructured(object.Object, resource); err != nil {
						t.Fatal(err)
					}
					if err := validation.Project(resource.Spec); err != nil {
						t.Fatalf("%s/%s: %v", object.GetKind(), object.GetName(), err)
					}
					if err := validation.ProjectCompatibility(resource.Spec, test.profile); err != nil {
						t.Fatalf("%s/%s compatibility: %v", object.GetKind(), object.GetName(), err)
					}
				case "SentryCronMonitor":
					resource := &sentryv1alpha1.SentryCronMonitor{}
					if err := runtime.DefaultUnstructuredConverter.FromUnstructured(object.Object, resource); err != nil {
						t.Fatal(err)
					}
					if err := validation.CronMonitor(resource.Spec); err != nil {
						t.Fatalf("%s/%s: %v", object.GetKind(), object.GetName(), err)
					}
				case "SentryUptimeMonitor":
					if test.profile != sentryv1alpha1.AlertCompatibilitySentry26 {
						t.Fatalf("%s is documented for unsupported profile %s", object.GetKind(), test.profile)
					}
					resource := &sentryv1alpha1.SentryUptimeMonitor{}
					if err := runtime.DefaultUnstructuredConverter.FromUnstructured(object.Object, resource); err != nil {
						t.Fatal(err)
					}
					if err := validation.UptimeMonitor(resource.Spec); err != nil {
						t.Fatalf("%s/%s: %v", object.GetKind(), object.GetName(), err)
					}
				default:
					t.Fatalf("unsupported documented kind %q", object.GetKind())
				}
			}
			if !reflect.DeepEqual(found, test.kinds) {
				t.Fatalf("documented kinds = %v, want %v", found, test.kinds)
			}
		})
	}
}

func containsMapKey(value any, key string) bool {
	switch typed := value.(type) {
	case map[string]any:
		for name, child := range typed {
			if name == key || containsMapKey(child, key) {
				return true
			}
		}
	case []any:
		for _, child := range typed {
			if containsMapKey(child, key) {
				return true
			}
		}
	}
	return false
}

func readManifestObjects(t *testing.T, path string) []unstructured.Unstructured {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	decoder := utilyaml.NewYAMLOrJSONDecoder(file, 4096)
	var objects []unstructured.Unstructured
	for {
		var object unstructured.Unstructured
		err = decoder.Decode(&object)
		if errors.Is(err, io.EOF) {
			return objects
		}
		if err != nil {
			t.Fatal(err)
		}
		if len(object.Object) != 0 {
			objects = append(objects, object)
		}
	}
}
