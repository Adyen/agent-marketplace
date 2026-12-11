package e2e_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitCreatesV4UserPersonalConfig(t *testing.T) {
	env := newEnv(t)

	// Ensure no user personal config exists; newEnv does not write one.
	cfgPath := filepath.Join(env.home, ".agents", "config.yaml")
	if _, err := os.Stat(cfgPath); err == nil {
		t.Fatalf("precondition failed: user personal config already exists at %s", cfgPath)
	}

	r := env.RunAM("init", "--harnesses", "factory")
	if r.ExitCode != 0 {
		t.Fatalf("init failed (exit %d): %s", r.ExitCode, r.Combined)
	}
	if !strings.Contains(r.Combined, "Initialized user personal config") {
		t.Fatalf("expected init success message, got: %s", r.Combined)
	}

	if !env.CheckFileExists("/root/.agents/config.yaml") {
		t.Fatal("user personal config was not created")
	}
	if !env.CheckFileContains("/root/.agents/config.yaml", "apiVersion: agent-marketplace/v4") {
		t.Fatalf("config does not declare v4 apiVersion:\n%s", env.ReadFile("/root/.agents/config.yaml"))
	}
	if !env.CheckFileContains("/root/.agents/config.yaml", "harnesses:") {
		t.Fatalf("config does not contain harnesses:\n%s", env.ReadFile("/root/.agents/config.yaml"))
	}
	if !env.CheckFileContains("/root/.agents/config.yaml", "- factory") {
		t.Fatalf("config does not contain factory harness:\n%s", env.ReadFile("/root/.agents/config.yaml"))
	}
	if env.CheckFileContains("/root/.agents/config.yaml", "registries:") {
		t.Fatalf("config should not contain registries:\n%s", env.ReadFile("/root/.agents/config.yaml"))
	}
	if env.CheckFileContains("/root/.agents/config.yaml", "logging:") {
		t.Fatalf("config should not contain logging:\n%s", env.ReadFile("/root/.agents/config.yaml"))
	}
}
