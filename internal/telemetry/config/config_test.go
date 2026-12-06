package telemetryconfig

import (
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// spec: configuration-settings/telemetry-endpoint-credentials-are-not-logged
// spec: configuration-settings/unparseable-telemetry-urls-fail-closed
func TestTelemetryURLValidationErrorsRedactCredentials(t *testing.T) {
	for _, tc := range []struct {
		name  string
		check func() error
		host  string
		parse bool
	}{
		{"syntax parse", func() error {
			return ValidateEndpointSyntax("https://am-user:am-secret@collector.example/otlp\x7f?token=am-query-secret am-space-secret")
		}, "[redacted URL]", true},
		{"syntax scheme", func() error {
			return ValidateEndpointSyntax("ftp://am-user:am-secret@collector.example/otlp?token=am-query-secret am-space-secret")
		}, "collector.example/otlp", false},
		{"transport parse", func() error {
			return ValidateEndpoint("https://am-user:am-secret@collector.example/otlp\x7f?token=am-query-secret am-space-secret", false)
		}, "[redacted URL]", true},
		{"transport HTTPS", func() error {
			return ValidateEndpoint("http://am-user:am-secret@203.0.113.10/otlp?token=am-query-secret am-space-secret", false)
		}, "203.0.113.10/otlp", false},
		{"retention parse", func() error {
			return ValidateRetentionPolicy("https://am-user:am-secret@policy.example/retention\x7f?token=am-query-secret am-space-secret")
		}, "[redacted URL]", true},
		{"retention scheme", func() error {
			return ValidateRetentionPolicy("ftp://am-user:am-secret@policy.example/retention?token=am-query-secret am-space-secret")
		}, "policy.example/retention", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.check()
			if err == nil {
				t.Fatal("invalid telemetry URL accepted")
			}
			message := err.Error()
			if strings.Contains(message, "am-user") || strings.Contains(message, "am-secret") || strings.Contains(message, "am-query-secret") || strings.Contains(message, "am-space-secret") || !strings.Contains(message, tc.host) {
				t.Fatalf("error = %q, want credentials removed and %s retained", message, tc.host)
			}
			var parseErr *url.Error
			if errors.As(err, &parseErr) != tc.parse {
				t.Fatalf("errors.As(*url.Error) = %v, want %v", !tc.parse, tc.parse)
			}
		})
	}
}

// spec: telemetry/endpoint-transport-follows-organization-permission
func TestValidateEndpointForDeliveryRejectsUnresolvedHostname(t *testing.T) {
	old := LookupIP
	defer func() { LookupIP = old }()
	LookupIP = func(host string) ([]net.IP, error) {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}

	if err := ValidateEndpoint("http://unresolvable.local", true); err != nil {
		t.Fatalf("configuration validation should defer DNS failure: %v", err)
	}
	if err := ValidateEndpointForDelivery("http://unresolvable.local", true); err == nil {
		t.Fatal("delivery validation should reject an unresolved insecure hostname")
	}
}

// spec: telemetry/header-and-ca-files-require-private-ownership
func TestValidateCAFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	cert := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(cert, []byte("cert\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	badPerm := filepath.Join(dir, "ca-bad.pem")
	if err := os.WriteFile(badPerm, []byte("cert\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	linkTarget := filepath.Join(dir, "ca-link-target.pem")
	if err := os.WriteFile(linkTarget, []byte("cert\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	symlink := filepath.Join(dir, "ca-symlink.pem")
	if err := os.Symlink(linkTarget, symlink); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}

	tests := []struct {
		caFile  string
		wantErr bool
	}{
		{cert, false},
		{filepath.Join(dir, "missing"), false},
		{dir, true},
		{badPerm, true},
		{symlink, true},
	}
	for _, tc := range tests {
		t.Run(tc.caFile, func(t *testing.T) {
			cfg := &TelemetryConfig{Level: LevelBasic, CAFile: tc.caFile}
			errs := Validate(cfg, "user personal")
			if tc.wantErr {
				if len(errs) == 0 {
					t.Fatalf("expected ca_file validation error")
				}
			} else if len(errs) > 0 {
				t.Fatalf("expected no ca_file errors, got %v", errs)
			}
		})
	}
}
