/*
Copyright 2026 Sentry Kubernetes Operator Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package policy

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"

	sentryv1alpha1 "github.com/Ultrafenrir/sentry-kubernetes-operator/api/v1alpha1"
)

// Authorization failures are intentionally safe for CR status and Events: they identify the
// rejected field without including credential contents or remote response bodies.
var ErrAuthorizationDenied = errors.New("platform authorization denied")

type CredentialPurpose string

const (
	PurposeProjectSecurityToken CredentialPurpose = "ProjectSecurityToken"
	PurposeHTTPSymbolPassword   CredentialPurpose = "HTTPSymbolPassword"
	PurposeS3SymbolAccessKey    CredentialPurpose = "S3SymbolAccessKey"
	PurposeS3SymbolSecretKey    CredentialPurpose = "S3SymbolSecretKey"
	PurposeGCSSymbolPrivateKey  CredentialPurpose = "GCSSymbolPrivateKey"
	PurposeUptimeHeader         CredentialPurpose = "UptimeHeader"
	PurposeUptimeBody           CredentialPurpose = "UptimeBody"
)

type ConnectionBinding struct {
	Name           string                            `json:"name"`
	Origin         string                            `json:"origin"`
	TokenSecretRef sentryv1alpha1.SecretKeyReference `json:"tokenSecretRef"`
}

type CredentialGrant struct {
	SecretName   string              `json:"secretName"`
	Key          string              `json:"key"`
	Purposes     []CredentialPurpose `json:"purposes"`
	Destinations []string            `json:"destinations"`
}

type Grant struct {
	AllowedTeams         []string          `json:"allowedTeams"`
	AllowProjectAdoption bool              `json:"allowProjectAdoption"`
	Credentials          []CredentialGrant `json:"credentials"`
}

// PlatformConfig is supplied only by the platform-owned controller Deployment. Namespace grants
// replace the default Grant for the named namespace; they never widen it.
type PlatformConfig struct {
	Connection      ConnectionBinding `json:"connection"`
	DefaultGrant    Grant             `json:"defaultGrant"`
	NamespaceGrants map[string]Grant  `json:"namespaceGrants"`
}

type Evaluator struct {
	config PlatformConfig
	origin string
}

func (e *Evaluator) ConnectionName() string {
	if e == nil {
		return ""
	}
	return e.config.Connection.Name
}

func ParsePlatformConfig(raw string) (*Evaluator, error) {
	var config PlatformConfig
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		return nil, fmt.Errorf("decode platform authorization: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			err = errors.New("multiple JSON values")
		}
		return nil, fmt.Errorf("decode platform authorization: %w", err)
	}
	return NewEvaluator(config)
}

func NewEvaluator(config PlatformConfig) (*Evaluator, error) {
	if config.Connection.Name == "" || config.Connection.TokenSecretRef.Name == "" || config.Connection.TokenSecretRef.Key == "" {
		return nil, fmt.Errorf("platform authorization connection binding is incomplete")
	}
	origin, err := canonicalOrigin(config.Connection.Origin)
	if err != nil {
		return nil, fmt.Errorf("platform authorization origin: %w", err)
	}
	if err := validateGrant(config.DefaultGrant); err != nil {
		return nil, fmt.Errorf("default authorization grant: %w", err)
	}
	for namespace, grant := range config.NamespaceGrants {
		if namespace == "" || strings.ContainsAny(namespace, "\r\n\x00") {
			return nil, fmt.Errorf("namespace authorization grant has an invalid name")
		}
		if err := validateGrant(grant); err != nil {
			return nil, fmt.Errorf("namespace authorization grant %q: %w", namespace, err)
		}
	}
	return &Evaluator{config: config, origin: origin}, nil
}

func validateGrant(grant Grant) error {
	for _, team := range grant.AllowedTeams {
		if team == "" || strings.ContainsAny(team, "\r\n\x00") {
			return fmt.Errorf("allowed team is invalid")
		}
	}
	for _, credential := range grant.Credentials {
		if credential.SecretName == "" || credential.Key == "" || len(credential.Purposes) == 0 || len(credential.Destinations) == 0 {
			return fmt.Errorf("credential grant is incomplete")
		}
		for _, purpose := range credential.Purposes {
			if !validCredentialPurpose(purpose) {
				return fmt.Errorf("credential purpose %q is invalid", purpose)
			}
		}
		for _, destination := range credential.Destinations {
			if destination == "" || strings.ContainsAny(destination, "\r\n\x00") {
				return fmt.Errorf("credential destination is invalid")
			}
		}
	}
	return nil
}

func validCredentialPurpose(purpose CredentialPurpose) bool {
	switch purpose {
	case PurposeProjectSecurityToken, PurposeHTTPSymbolPassword, PurposeS3SymbolAccessKey,
		PurposeS3SymbolSecretKey, PurposeGCSSymbolPrivateKey, PurposeUptimeHeader, PurposeUptimeBody:
		return true
	default:
		return false
	}
}

func (e *Evaluator) AuthorizeConnection(name string, spec sentryv1alpha1.SentryConnectionSpec) error {
	if e == nil || name != e.config.Connection.Name || spec.Credentials.TokenSecretRef != e.config.Connection.TokenSecretRef {
		return fmt.Errorf("%w: SentryConnection or token Secret reference is not platform-bound", ErrAuthorizationDenied)
	}
	origin, err := canonicalOrigin(spec.URL)
	if err != nil || origin != e.origin {
		return fmt.Errorf("%w: SentryConnection origin is not platform-bound", ErrAuthorizationDenied)
	}
	return nil
}

func (e *Evaluator) AuthorizeConnectionReference(name string) error {
	if e == nil || name != e.config.Connection.Name {
		return fmt.Errorf("%w: spec.sentry does not select the platform-bound connection", ErrAuthorizationDenied)
	}
	return nil
}

func (e *Evaluator) AuthorizeProject(namespace string, spec sentryv1alpha1.SentryProjectSpec) error {
	if err := e.AuthorizeConnectionReference(spec.Sentry); err != nil {
		return err
	}
	grant, ok := e.grant(namespace)
	if !ok {
		return fmt.Errorf("%w: namespace has no authorization grant", ErrAuthorizationDenied)
	}
	for _, team := range projectTeams(spec) {
		if !slices.Contains(grant.AllowedTeams, team) {
			return fmt.Errorf("%w: team %q is not allowed in namespace %q", ErrAuthorizationDenied, team, namespace)
		}
	}
	if spec.Settings != nil && spec.Settings.Security != nil && spec.Settings.Security.TokenSecretRef != nil {
		if err := authorizeCredential(grant, *spec.Settings.Security.TokenSecretRef, PurposeProjectSecurityToken, e.origin); err != nil {
			return err
		}
	}
	if spec.SymbolSources != nil {
		for _, source := range *spec.SymbolSources {
			switch {
			case source.HTTP != nil && source.HTTP.PasswordSecretRef != nil:
				if err := authorizeCredential(grant, *source.HTTP.PasswordSecretRef, PurposeHTTPSymbolPassword, source.HTTP.URL); err != nil {
					return err
				}
			case source.S3 != nil:
				destination := cloudDestination("s3", source.S3.Bucket, source.S3.Prefix)
				if err := authorizeCredential(grant, source.S3.AccessKeySecretRef, PurposeS3SymbolAccessKey, destination); err != nil {
					return err
				}
				if err := authorizeCredential(grant, source.S3.SecretKeySecretRef, PurposeS3SymbolSecretKey, destination); err != nil {
					return err
				}
			case source.GCS != nil:
				destination := cloudDestination("gcs", source.GCS.Bucket, source.GCS.Prefix)
				if err := authorizeCredential(grant, source.GCS.PrivateKeySecretRef, PurposeGCSSymbolPrivateKey, destination); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (e *Evaluator) AuthorizeMonitor(namespace, connectionName, projectTeam, ownerTeam string) error {
	if err := e.AuthorizeConnectionReference(connectionName); err != nil {
		return err
	}
	grant, ok := e.grant(namespace)
	if !ok {
		return fmt.Errorf("%w: namespace has no authorization grant", ErrAuthorizationDenied)
	}
	for _, team := range []string{projectTeam, ownerTeam} {
		if team != "" && !slices.Contains(grant.AllowedTeams, team) {
			return fmt.Errorf("%w: team %q is not allowed in namespace %q", ErrAuthorizationDenied, team, namespace)
		}
	}
	return nil
}

func (e *Evaluator) AuthorizeProjectLifecycle(namespace, connectionName, primaryTeam string) error {
	if primaryTeam == "" {
		return fmt.Errorf("%w: project primary team is empty", ErrAuthorizationDenied)
	}
	return e.AuthorizeMonitor(namespace, connectionName, primaryTeam, "")
}

func (e *Evaluator) AuthorizeUptime(namespace, connectionName, projectTeam string, spec sentryv1alpha1.SentryUptimeMonitorSpec) error {
	if err := e.AuthorizeMonitor(namespace, connectionName, projectTeam, spec.OwnerTeam); err != nil {
		return err
	}
	grant, _ := e.grant(namespace)
	for _, header := range spec.Headers {
		ref := sentryv1alpha1.SecretKeyReference{Name: header.ValueFrom.Name, Key: header.ValueFrom.Key}
		if err := authorizeCredential(grant, ref, PurposeUptimeHeader, spec.URL); err != nil {
			return err
		}
	}
	if spec.BodyFrom != nil {
		ref := sentryv1alpha1.SecretKeyReference{Name: spec.BodyFrom.Name, Key: spec.BodyFrom.Key}
		if err := authorizeCredential(grant, ref, PurposeUptimeBody, spec.URL); err != nil {
			return err
		}
	}
	return nil
}

func (e *Evaluator) AuthorizeAdoption(namespace, requestedTeam string, remoteTeams []string) error {
	grant, ok := e.grant(namespace)
	if !ok || !grant.AllowProjectAdoption || len(remoteTeams) == 0 || !slices.Contains(remoteTeams, requestedTeam) {
		return fmt.Errorf("%w: project adoption is not allowed or the requested team is not attached remotely", ErrAuthorizationDenied)
	}
	for _, team := range remoteTeams {
		if !slices.Contains(grant.AllowedTeams, team) {
			return fmt.Errorf("%w: remote project team %q is not allowed in namespace %q", ErrAuthorizationDenied, team, namespace)
		}
	}
	return nil
}

func (e *Evaluator) grant(namespace string) (Grant, bool) {
	if e == nil || namespace == "" {
		return Grant{}, false
	}
	if grant, ok := e.config.NamespaceGrants[namespace]; ok {
		return grant, true
	}
	if len(e.config.DefaultGrant.AllowedTeams) == 0 && len(e.config.DefaultGrant.Credentials) == 0 && !e.config.DefaultGrant.AllowProjectAdoption {
		return Grant{}, false
	}
	return e.config.DefaultGrant, true
}

func authorizeCredential(grant Grant, ref sentryv1alpha1.SecretKeyReference, purpose CredentialPurpose, destination string) error {
	for _, candidate := range grant.Credentials {
		if candidate.SecretName == ref.Name && candidate.Key == ref.Key && slices.Contains(candidate.Purposes, purpose) && slices.Contains(candidate.Destinations, destination) {
			return nil
		}
	}
	return fmt.Errorf("%w: credential %s/%s is not allowed for %s at destination %q", ErrAuthorizationDenied, ref.Name, ref.Key, purpose, destination)
}

func projectTeams(spec sentryv1alpha1.SentryProjectSpec) []string {
	seen := map[string]bool{}
	add := func(team string) {
		if team != "" {
			seen[team] = true
		}
	}
	add(spec.Team)
	if spec.GrantAccess != nil {
		for _, team := range spec.GrantAccess.Teams {
			add(team)
		}
	}
	if spec.IssueOwnership != nil {
		for _, rule := range spec.IssueOwnership.Rules {
			for _, team := range rule.Teams {
				add(team)
			}
		}
	}
	if spec.Alerts != nil {
		for _, alert := range *spec.Alerts {
			add(alert.OwnerTeam)
			for _, action := range alert.Actions {
				if action.Email != nil {
					add(action.Email.Team)
				}
			}
		}
	}
	result := make([]string, 0, len(seen))
	for team := range seen {
		result = append(result, team)
	}
	slices.Sort(result)
	return result
}

func canonicalOrigin(raw string) (string, error) {
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" || parsed.User != nil {
		return "", fmt.Errorf("origin must be an absolute HTTP(S) URL without userinfo")
	}
	host := strings.ToLower(parsed.Hostname())
	port := parsed.Port()
	if port != "" && !((parsed.Scheme == "https" && port == "443") || (parsed.Scheme == "http" && port == "80")) {
		host += ":" + port
	}
	return strings.ToLower(parsed.Scheme) + "://" + host, nil
}

func cloudDestination(scheme, bucket, prefix string) string {
	if prefix == "" {
		return scheme + "://" + bucket
	}
	// Cloud object prefixes are opaque provider values, not filesystem paths. Preserve the exact
	// string sent to Sentry so distinct prefixes can never alias one authorization destination.
	return scheme + "://" + bucket + "/" + prefix
}
