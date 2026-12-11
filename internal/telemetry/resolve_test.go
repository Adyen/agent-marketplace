package telemetry

import (
	amconfig "github.com/Adyen/agent-marketplace/internal/config"
	tmcfg "github.com/Adyen/agent-marketplace/internal/telemetry/config"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func boolPtr(b bool) *bool { return &b }

func setStateRoot(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	return dir
}

func expectedInstallID(dir string) string {
	return filepath.Join(dir, "agent-marketplace", "telemetry", "installation-id")
}

// spec: telemetry/unconfigured-telemetry-stays-off
func TestResolveDefaultOff(t *testing.T) {
	dir := setStateRoot(t)
	state, err := ResolveTelemetryConfig(amconfig.Settings{}, amconfig.Settings{}, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if state.EffectiveLevel != tmcfg.LevelOff {
		t.Fatalf("effective level = %q, want off", state.EffectiveLevel)
	}
	if state.EffectiveLevelSource != sourceUser {
		t.Fatalf("level source = %q, want USER", state.EffectiveLevelSource)
	}
	if state.PrimaryEndpoint != "" {
		t.Fatalf("primary endpoint = %q, want empty", state.PrimaryEndpoint)
	}
	if state.CommunityReportingEnabled {
		t.Fatal("community reporting should be disabled when off")
	}
	if state.SchemaVersion != tmcfg.SchemaVersion {
		t.Fatalf("schema version = %q, want %q", state.SchemaVersion, tmcfg.SchemaVersion)
	}
	if state.InstallationIDPath != expectedInstallID(dir) {
		t.Fatalf("installation id path = %q, want %q", state.InstallationIDPath, expectedInstallID(dir))
	}
}

// spec: telemetry/user-endpoint-and-community-report-coexist
func TestResolveUserEndpointAndCommunity(t *testing.T) {
	setStateRoot(t)
	user := amconfig.Settings{
		Telemetry: &tmcfg.TelemetryConfig{
			Level:              tmcfg.LevelBasic,
			Endpoint:           "https://user.example.com",
			CommunityReporting: boolPtr(true),
		},
	}
	state, err := ResolveTelemetryConfig(amconfig.Settings{}, user, "https://project.example.com", "https://project.example.com/retention")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if state.EffectiveLevel != tmcfg.LevelBasic {
		t.Fatalf("effective level = %q", state.EffectiveLevel)
	}
	if state.EffectiveLevelSource != sourceUser {
		t.Fatalf("level source = %q", state.EffectiveLevelSource)
	}
	if state.PrimaryEndpoint != "https://user.example.com" || state.PrimaryEndpointSource != sourceUser {
		t.Fatalf("primary route mismatch: %q/%q", state.PrimaryEndpoint, state.PrimaryEndpointSource)
	}
	if state.RetentionPolicyURL != "https://project.example.com/retention" {
		t.Fatalf("retention = %q", state.RetentionPolicyURL)
	}
	if !state.CommunityReportingEnabled {
		t.Fatal("community reporting should be enabled")
	}
	if state.CommunityReportingSource != sourceUser {
		t.Fatalf("community source = %q", state.CommunityReportingSource)
	}
	if state.CommunityReportingFoldedIntoPrimary {
		t.Fatal("community should not be folded when primary is user endpoint")
	}
	if state.CommunityEndpoint != "https://project.example.com" {
		t.Fatalf("community endpoint = %q", state.CommunityEndpoint)
	}
}

// spec: telemetry/organization-level-is-authoritative
func TestResolveOrganizationLevelPolicy(t *testing.T) {
	tests := []struct {
		name       string
		orgLevel   string
		userLevel  string
		wantLevel  string
		wantSource string
	}{
		{"organization detailed locks user basic", tmcfg.LevelDetailed, tmcfg.LevelBasic, tmcfg.LevelDetailed, sourceOrganization},
		{"organization off locks user detailed", tmcfg.LevelOff, tmcfg.LevelDetailed, tmcfg.LevelOff, sourceOrganization},
		{"organization basic locks user off", tmcfg.LevelBasic, tmcfg.LevelOff, tmcfg.LevelBasic, sourceOrganization},
		{"organization off locks user basic", tmcfg.LevelOff, tmcfg.LevelBasic, tmcfg.LevelOff, sourceOrganization},
		{"organization basic locks user detailed", tmcfg.LevelBasic, tmcfg.LevelDetailed, tmcfg.LevelBasic, sourceOrganization},
		{"organization detailed locks user off", tmcfg.LevelDetailed, tmcfg.LevelOff, tmcfg.LevelDetailed, sourceOrganization},
		{"organization level omitted leaves user preference", "", tmcfg.LevelDetailed, tmcfg.LevelDetailed, sourceUser},
		{"tie organization active", tmcfg.LevelBasic, tmcfg.LevelBasic, tmcfg.LevelBasic, sourceOrganization},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setStateRoot(t)
			org := amconfig.Settings{Telemetry: &tmcfg.TelemetryConfig{Level: tc.orgLevel}}
			user := amconfig.Settings{Telemetry: &tmcfg.TelemetryConfig{Level: tc.userLevel}}
			state, err := ResolveTelemetryConfig(org, user, "", "")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if state.EffectiveLevel != tc.wantLevel || state.EffectiveLevelSource != tc.wantSource {
				t.Fatalf("got %q/%q, want %q/%q", state.EffectiveLevel, state.EffectiveLevelSource, tc.wantLevel, tc.wantSource)
			}
		})
	}
}

// spec: telemetry/organization-policy-gates-environment-overrides
func TestResolveEnvOverrides(t *testing.T) {
	tests := []struct {
		name          string
		org           amconfig.Settings
		user          amconfig.Settings
		envEndpoint   string
		envLevel      string
		envCommunity  string
		wantEndpoint  string
		wantSource    string
		wantLevel     string
		wantCommunity bool
	}{
		{
			name:         "env endpoint and level",
			wantEndpoint: "https://env.example.com",
			wantSource:   sourceUser,
			wantLevel:    tmcfg.LevelDetailed,
			envEndpoint:  "https://env.example.com",
			envLevel:     "detailed",
		},
		{
			name:          "env community reporting",
			wantEndpoint:  "https://project.example.com",
			wantSource:    sourceProject,
			wantLevel:     tmcfg.LevelBasic,
			wantCommunity: true,
			envLevel:      "basic",
			envCommunity:  "true",
		},
		{
			name:         "env endpoint ignored when org endpoint locked",
			org:          amconfig.Settings{Telemetry: &tmcfg.TelemetryConfig{Endpoint: "https://org.example.com", RetentionPolicy: "https://org.example.com/r"}},
			wantEndpoint: "https://org.example.com",
			wantSource:   sourceOrganization,
			wantLevel:    tmcfg.LevelOff,
			envEndpoint:  "https://env.example.com",
		},
		{
			name:         "env level ignored when organization policy has no level",
			org:          amconfig.Settings{Telemetry: &tmcfg.TelemetryConfig{Endpoint: "https://org.example.com", RetentionPolicy: "https://org.example.com/r"}},
			wantEndpoint: "https://org.example.com",
			wantSource:   sourceOrganization,
			wantLevel:    tmcfg.LevelOff,
			envLevel:     "detailed",
		},
		{
			name:         "env level ignored when org level locked",
			org:          amconfig.Settings{Telemetry: &tmcfg.TelemetryConfig{Level: tmcfg.LevelBasic}},
			wantEndpoint: "https://project.example.com",
			wantSource:   sourceProject,
			wantLevel:    tmcfg.LevelBasic,
			envLevel:     "detailed",
		},
		{
			name:          "env community ignored when org community locked",
			org:           amconfig.Settings{Telemetry: &tmcfg.TelemetryConfig{Level: tmcfg.LevelBasic, CommunityReporting: boolPtr(false)}},
			wantEndpoint:  "https://project.example.com",
			wantSource:    sourceProject,
			wantLevel:     tmcfg.LevelBasic,
			wantCommunity: false,
			envCommunity:  "true",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setStateRoot(t)
			t.Setenv(EnvEndpoint, tc.envEndpoint)
			t.Setenv(EnvLevel, tc.envLevel)
			t.Setenv(EnvCommunityReporting, tc.envCommunity)
			state, err := ResolveTelemetryConfig(tc.org, tc.user, "https://project.example.com", "https://project.example.com/retention")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if state.PrimaryEndpoint != tc.wantEndpoint || state.PrimaryEndpointSource != tc.wantSource {
				t.Fatalf("endpoint got %q/%q, want %q/%q", state.PrimaryEndpoint, state.PrimaryEndpointSource, tc.wantEndpoint, tc.wantSource)
			}
			if state.EffectiveLevel != tc.wantLevel {
				t.Fatalf("level = %q, want %q", state.EffectiveLevel, tc.wantLevel)
			}
			if state.CommunityReportingEnabled != tc.wantCommunity {
				t.Fatalf("community = %v, want %v", state.CommunityReportingEnabled, tc.wantCommunity)
			}
		})
	}
}

// spec: telemetry/endpoint-authentication-follows-endpoint-authority
func TestResolveAuthAndCA(t *testing.T) {
	setStateRoot(t)
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	tenant := filepath.Join(dir, "tenant")
	if err := os.WriteFile(tenant, []byte("tenant-a"), 0o600); err != nil {
		t.Fatal(err)
	}
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, []byte("cert\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	user := amconfig.Settings{
		Telemetry: &tmcfg.TelemetryConfig{
			Level:         tmcfg.LevelBasic,
			Endpoint:      "https://user.example.com",
			CAFile:        ca,
			AllowInsecure: false,
			Headers: map[string]tmcfg.HeaderSource{
				"Authorization": {Env: "OTEL_AUTH"},
				"X-Tenant":      {File: tenant},
			},
		},
	}
	state, err := ResolveTelemetryConfig(amconfig.Settings{}, user, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if state.PrimaryCAFile != ca {
		t.Fatalf("ca file = %q, want %q", state.PrimaryCAFile, ca)
	}
	if state.PrimaryAllowInsecure {
		t.Fatal("allow_insecure should be false")
	}
	want := map[string]tmcfg.HeaderSource{
		"Authorization": {Env: "OTEL_AUTH"},
		"X-Tenant":      {File: tenant},
	}
	if !reflect.DeepEqual(state.PrimaryHeaders, want) {
		t.Fatalf("headers = %#v, want %#v", state.PrimaryHeaders, want)
	}
}
