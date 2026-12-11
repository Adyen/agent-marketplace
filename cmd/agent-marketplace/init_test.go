package main

import (
	"github.com/Adyen/agent-marketplace/internal/config"
	"os"
	"strings"
	"testing"
)

func TestInitCreatesV4UserPersonalConfig(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	home := t.TempDir()
	t.Setenv("HOME", home)

	output, err := executeCommand("init", "--harnesses", "factory,claude")
	if err != nil {
		t.Fatalf("init failed: %v\n%s", err, output)
	}
	if !strings.Contains(output, "Initialized user personal config") {
		t.Fatalf("unexpected output: %s", output)
	}

	cfgPath, err := config.UserPersonalConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	if !strings.Contains(content, "apiVersion: agent-marketplace/v4") {
		t.Errorf("expected v4 apiVersion, got:\n%s", content)
	}
	if !strings.Contains(content, "harnesses:") {
		t.Errorf("expected harnesses list, got:\n%s", content)
	}
	if strings.Contains(content, "registries:") || strings.Contains(content, "logging:") {
		t.Errorf("config contains implicit registry or logging:\n%s", content)
	}
}

// spec: telemetry/initialization-does-not-imply-consent
func TestInitNonInteractiveLeavesTelemetryUnset(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	home := t.TempDir()
	t.Setenv("HOME", home)

	output, err := executeCommand("init", "--harnesses", "factory")
	if err != nil {
		t.Fatalf("init failed: %v\n%s", err, output)
	}

	cfgPath, _ := config.UserPersonalConfigPath()
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "telemetry:") {
		t.Fatalf("expected no telemetry block for non-interactive init, got:\n%s", string(data))
	}
}
