/*
Copyright 2026 Sentry Kubernetes Operator Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package policy

import (
	"errors"
	"testing"

	sentryv1alpha1 "github.com/Ultrafenrir/sentry-kubernetes-operator/api/v1alpha1"
)

func TestConnectionBindingRejectsUnapprovedOriginAndTokenReference(t *testing.T) {
	evaluator := testPlatformEvaluator(t)
	spec := sentryv1alpha1.SentryConnectionSpec{URL: "https://sentry.example.com/api", Credentials: sentryv1alpha1.ConnectionCredentials{TokenSecretRef: sentryv1alpha1.SecretKeyReference{Name: "sentry-api-token", Key: "token"}}}
	if err := evaluator.AuthorizeConnection("company-sentry", spec); err != nil {
		t.Fatal(err)
	}
	spec.URL = "https://attacker.example"
	if err := evaluator.AuthorizeConnection("company-sentry", spec); !errors.Is(err, ErrAuthorizationDenied) {
		t.Fatalf("origin error=%v", err)
	}
	spec.URL = "https://sentry.example.com"
	spec.Credentials.TokenSecretRef.Key = "other"
	if err := evaluator.AuthorizeConnection("company-sentry", spec); !errors.Is(err, ErrAuthorizationDenied) {
		t.Fatalf("token error=%v", err)
	}
}

func TestPlatformConfigRejectsTrailingJSONAndUnknownCredentialPurpose(t *testing.T) {
	raw := `{"connection":{"name":"company-sentry","origin":"https://sentry.example.com","tokenSecretRef":{"name":"token","key":"token"}},"defaultGrant":{"allowedTeams":["payments"],"allowProjectAdoption":false,"credentials":[]},"namespaceGrants":{}}`
	if _, err := ParsePlatformConfig(raw + raw); err == nil {
		t.Fatal("trailing JSON value was accepted")
	}
	if validCredentialPurpose(CredentialPurpose("Unknown")) {
		t.Fatal("unknown credential purpose was accepted")
	}
}

func TestNamespaceGrantOverridesDefaultTeams(t *testing.T) {
	evaluator := testPlatformEvaluator(t)
	spec := sentryv1alpha1.SentryProjectSpec{Sentry: "company-sentry", Team: "payments"}
	if err := evaluator.AuthorizeProject("shared", spec); err != nil {
		t.Fatal(err)
	}
	if err := evaluator.AuthorizeProject("billing", spec); !errors.Is(err, ErrAuthorizationDenied) {
		t.Fatalf("override error=%v", err)
	}
	spec.Team = "billing"
	if err := evaluator.AuthorizeProject("billing", spec); err != nil {
		t.Fatal(err)
	}
	if err := evaluator.AuthorizeProject("unconfigured", spec); !errors.Is(err, ErrAuthorizationDenied) {
		t.Fatalf("default team error=%v", err)
	}
}

func TestProjectRejectsUnauthorizedRelatedTeamsBeforeMutation(t *testing.T) {
	evaluator := testPlatformEvaluator(t)
	spec := sentryv1alpha1.SentryProjectSpec{Sentry: "company-sentry", Team: "payments", GrantAccess: &sentryv1alpha1.ProjectGrantAccess{Teams: []string{"security"}}}
	if err := evaluator.AuthorizeProject("shared", spec); !errors.Is(err, ErrAuthorizationDenied) {
		t.Fatalf("grantAccess error=%v", err)
	}
	spec.GrantAccess = nil
	spec.Alerts = &map[string]sentryv1alpha1.AlertSpec{"latency": {OwnerTeam: "security"}}
	if err := evaluator.AuthorizeProject("shared", spec); !errors.Is(err, ErrAuthorizationDenied) {
		t.Fatalf("alert owner error=%v", err)
	}
}

func TestCredentialPurposeAndDestinationAreExact(t *testing.T) {
	evaluator := testPlatformEvaluator(t)
	spec := sentryv1alpha1.SentryUptimeMonitorSpec{URL: "https://checkout.example.com/health", OwnerTeam: "payments", Headers: []sentryv1alpha1.UptimeHeader{{Name: "Authorization", ValueFrom: sentryv1alpha1.SecretValueReference{Name: "sentry-uptime-inputs", Key: "probe-header"}}}}
	if err := evaluator.AuthorizeUptime("shared", "company-sentry", "payments", spec); err != nil {
		t.Fatal(err)
	}
	spec.URL = "https://evil.example/collect"
	if err := evaluator.AuthorizeUptime("shared", "company-sentry", "payments", spec); !errors.Is(err, ErrAuthorizationDenied) {
		t.Fatalf("destination error=%v", err)
	}
	spec.URL = "https://checkout.example.com/health"
	spec.Headers[0].ValueFrom.Key = "request-body"
	if err := evaluator.AuthorizeUptime("shared", "company-sentry", "payments", spec); !errors.Is(err, ErrAuthorizationDenied) {
		t.Fatalf("purpose error=%v", err)
	}
}

func TestMonitorRequiresParentProjectTeamAuthorization(t *testing.T) {
	evaluator := testPlatformEvaluator(t)
	if err := evaluator.AuthorizeMonitor("shared", "company-sentry", "payments", ""); err != nil {
		t.Fatal(err)
	}
	if err := evaluator.AuthorizeMonitor("shared", "company-sentry", "security", "payments"); !errors.Is(err, ErrAuthorizationDenied) {
		t.Fatalf("parent project team error=%v", err)
	}
	if err := evaluator.AuthorizeProjectLifecycle("shared", "company-sentry", "security"); !errors.Is(err, ErrAuthorizationDenied) {
		t.Fatalf("lifecycle team error=%v", err)
	}
}

func TestProjectSymbolCredentialAllowsOnlyConfiguredSource(t *testing.T) {
	evaluator := testPlatformEvaluator(t)
	sources := map[string]sentryv1alpha1.CustomSymbolSourceSpec{"symbols": {HTTP: &sentryv1alpha1.HTTPSymbolSource{URL: "https://symbols.example.com/", PasswordSecretRef: &sentryv1alpha1.SecretKeyReference{Name: "sentry-project-inputs", Key: "symbols-password"}}}}
	spec := sentryv1alpha1.SentryProjectSpec{Sentry: "company-sentry", Team: "payments", SymbolSources: &sources}
	if err := evaluator.AuthorizeProject("shared", spec); err != nil {
		t.Fatal(err)
	}
	source := sources["symbols"]
	source.HTTP.URL = "https://other.example.com/"
	sources["symbols"] = source
	if err := evaluator.AuthorizeProject("shared", spec); !errors.Is(err, ErrAuthorizationDenied) {
		t.Fatalf("symbol destination error=%v", err)
	}
}

func TestCloudCredentialDestinationPreservesOpaquePrefix(t *testing.T) {
	evaluator, err := NewEvaluator(PlatformConfig{
		Connection: ConnectionBinding{Name: "company-sentry", Origin: "https://sentry.example.com", TokenSecretRef: sentryv1alpha1.SecretKeyReference{Name: "sentry-api-token", Key: "token"}},
		DefaultGrant: Grant{AllowedTeams: []string{"payments"}, Credentials: []CredentialGrant{
			{SecretName: "sentry-project-inputs", Key: "access", Purposes: []CredentialPurpose{PurposeS3SymbolAccessKey}, Destinations: []string{"s3://symbols/allowed"}},
			{SecretName: "sentry-project-inputs", Key: "secret", Purposes: []CredentialPurpose{PurposeS3SymbolSecretKey}, Destinations: []string{"s3://symbols/allowed"}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sources := map[string]sentryv1alpha1.CustomSymbolSourceSpec{"symbols": {S3: &sentryv1alpha1.S3SymbolSource{
		Bucket: "symbols", Region: "us-east-1", Prefix: "other/../allowed",
		AccessKeySecretRef: sentryv1alpha1.SecretKeyReference{Name: "sentry-project-inputs", Key: "access"},
		SecretKeySecretRef: sentryv1alpha1.SecretKeyReference{Name: "sentry-project-inputs", Key: "secret"},
	}}}
	spec := sentryv1alpha1.SentryProjectSpec{Sentry: "company-sentry", Team: "payments", SymbolSources: &sources}
	if err := evaluator.AuthorizeProject("shared", spec); !errors.Is(err, ErrAuthorizationDenied) {
		t.Fatalf("opaque cloud prefix error=%v", err)
	}
}

func TestAdoptionRequiresPlatformFlagRequestedTeamAndAllowedRemoteTeams(t *testing.T) {
	evaluator := testPlatformEvaluator(t)
	if err := evaluator.AuthorizeAdoption("payments", "payments", []string{"payments"}); err != nil {
		t.Fatal(err)
	}
	if err := evaluator.AuthorizeAdoption("shared", "payments", []string{"payments"}); !errors.Is(err, ErrAuthorizationDenied) {
		t.Fatalf("flag error=%v", err)
	}
	if err := evaluator.AuthorizeAdoption("payments", "payments", []string{"payments", "security"}); !errors.Is(err, ErrAuthorizationDenied) {
		t.Fatalf("remote team error=%v", err)
	}
}

func testPlatformEvaluator(t *testing.T) *Evaluator {
	t.Helper()
	evaluator, err := NewEvaluator(PlatformConfig{
		Connection: ConnectionBinding{Name: "company-sentry", Origin: "https://sentry.example.com", TokenSecretRef: sentryv1alpha1.SecretKeyReference{Name: "sentry-api-token", Key: "token"}},
		DefaultGrant: Grant{AllowedTeams: []string{"payments"}, Credentials: []CredentialGrant{
			{SecretName: "sentry-uptime-inputs", Key: "probe-header", Purposes: []CredentialPurpose{PurposeUptimeHeader}, Destinations: []string{"https://checkout.example.com/health"}},
			{SecretName: "sentry-uptime-inputs", Key: "request-body", Purposes: []CredentialPurpose{PurposeUptimeBody}, Destinations: []string{"https://checkout.example.com/health"}},
			{SecretName: "sentry-project-inputs", Key: "symbols-password", Purposes: []CredentialPurpose{PurposeHTTPSymbolPassword}, Destinations: []string{"https://symbols.example.com/"}},
		}},
		NamespaceGrants: map[string]Grant{
			"billing":  {AllowedTeams: []string{"billing"}},
			"payments": {AllowedTeams: []string{"payments"}, AllowProjectAdoption: true},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return evaluator
}
