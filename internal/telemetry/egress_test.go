package telemetry

import (
	"context"
	amconfig "github.com/Adyen/agent-marketplace/internal/config"
	tmcfg "github.com/Adyen/agent-marketplace/internal/telemetry/config"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// spec: telemetry/endpoint-override-does-not-forward-authentication
func TestTelemetryEndpointOverrideCredentials(t *testing.T) {
	for _, mode := range []string{"changed", "same", "organization-locked"} {
		t.Run(mode, func(t *testing.T) {
			setStateRoot(t)
			t.Setenv("TELEMETRY_FIXTURE_SECRET", "synthetic-env-key")
			secretDir := t.TempDir()
			if err := os.Chmod(secretDir, 0o700); err != nil {
				t.Fatal(err)
			}
			secretFile := filepath.Join(secretDir, "secret")
			if err := os.WriteFile(secretFile, []byte("synthetic-file-key"), 0o600); err != nil {
				t.Fatal(err)
			}
			headers := make(chan http.Header, 8)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				select {
				case headers <- r.Header.Clone():
				default:
				}
				w.WriteHeader(http.StatusOK)
			}))
			defer server.Close()
			user := amconfig.Settings{Telemetry: &tmcfg.TelemetryConfig{
				Level: tmcfg.LevelBasic, Endpoint: server.URL,
				Headers: map[string]tmcfg.HeaderSource{"X-API-Key": {Env: "TELEMETRY_FIXTURE_SECRET"}, "X-Tenant": {File: secretFile}},
			}}
			var org amconfig.Settings
			t.Setenv(EnvEndpoint, server.URL)
			if mode == "changed" {
				user.Telemetry.Endpoint = "https://configured.example.invalid"
			}
			if mode == "organization-locked" {
				org = amconfig.Settings{Telemetry: cloneTelemetryConfig(user.Telemetry)}
				t.Setenv(EnvEndpoint, "https://ignored.example.invalid")
			}
			state, err := ResolveTelemetryConfig(org, user, "", "")
			if err != nil {
				t.Fatal(err)
			}
			if len(user.Telemetry.Headers) != 2 {
				t.Fatal("resolution changed authored headers")
			}
			if mode == "changed" && len(state.PrimaryHeaders) != 0 {
				t.Error("endpoint override retained configured header sources")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			tel, err := New(ctx, state, nil)
			if err != nil {
				t.Fatal(err)
			}
			tel.CommandCounter().Add(ctx, 1, nil)
			if err := tel.Shutdown(ctx); err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-headers:
				if mode == "changed" {
					if got.Get("X-API-Key") != "" || got.Get("X-Tenant") != "" {
						t.Error("override recipient received configured credentials")
					}
				} else if got.Get("X-API-Key") != "synthetic-env-key" || got.Get("X-Tenant") != "synthetic-file-key" {
					t.Error("unchanged/managed collector lost its authentication")
				}
			case <-ctx.Done():
				t.Fatal("collector did not receive the positive-control export")
			}
		})
	}
}
