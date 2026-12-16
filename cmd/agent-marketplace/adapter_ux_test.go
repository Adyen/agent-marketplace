package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// spec: target-profile-inspection/adapter-list-shows-selected-resource-counts
// spec: target-profile-place/adapter-trust-prints-human-readable-summary-and-supports-enable
func TestAdapterListCountsAndTrustSummaryWithEnable(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	fixture := newTargetApprovalFixture(t)
	warmTargetApprovalProfileCache(t, fixture)

	// Start with adapter disabled so we can verify both `adapter list` counts
	// and `adapter trust --enable` enabling it in one step.
	disabledCfg := strings.Replace(
		string(fixture.userConfigBytes),
		"targets: ["+fixture.identity.TargetID+"]",
		"targets: []",
		1,
	)
	if err := os.WriteFile(fixture.userConfig, []byte(disabledCfg), 0o600); err != nil {
		t.Fatal(err)
	}

	// `adapter list` should show selected resource counts and pending-trust status.
	listOut, err := executeCommand("adapter", "list")
	if err != nil {
		t.Fatalf("adapter list: %v\n%s", err, listOut)
	}
	for _, want := range []string{"ADAPTER", "RESOURCES", "STATUS", fixture.identity.TargetID, "pending-trust"} {
		if !strings.Contains(listOut, want) {
			t.Errorf("adapter list output missing %q:\n%s", want, listOut)
		}
	}

	// `adapter trust --enable` should print a human-readable summary on stderr
	// (May write / May run / Selected) and both trust and enable the adapter.
	stdout, stderr, err := executeTargetApprovalAtTerminal(
		t, "yes\n", nil, "adapter", "trust", fixture.identity.TargetID, "--enable",
	)
	if err != nil {
		t.Fatalf("adapter trust --enable: %v\nstdout=%s\nstderr=%s", err, stdout, stderr)
	}
	for _, want := range []string{
		"Trust adapter:",
		fixture.identity.TargetID,
		"Target dir:",
		fixture.targetRoot,
		"May write:",
		"May run:",
		"Selected:",
		"Type yes to trust:",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("adapter trust stderr missing %q:\n%s", want, stderr)
		}
	}
	for _, want := range []string{
		"Trusted and enabled " + fixture.identity.TargetID,
		"agent-marketplace sync",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("adapter trust stdout missing %q:\n%s", want, stdout)
		}
	}

	// Confirm user config now enables the adapter and `adapter list` shows trusted.
	updatedCfg, err := os.ReadFile(fixture.userConfig)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(updatedCfg), fixture.identity.TargetID) {
		t.Errorf("adapter trust --enable did not add %q to user config:\n%s", fixture.identity.TargetID, updatedCfg)
	}
	afterList, err := executeCommand("adapter", "list")
	if err != nil {
		t.Fatalf("adapter list after trust: %v\n%s", err, afterList)
	}
	if !strings.Contains(afterList, "trusted") {
		t.Errorf("adapter list after trust missing trusted status:\n%s", afterList)
	}
}

// spec: target-profile-place/resource-verify-infers-active-installation-id
// spec: target-profile-place/adapter-retire-accepts-unambiguous-adapter-id
func TestResourceVerifyInfersInstallationAndRetireAcceptsAdapterID(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	fixture, _, marker, _, _, _ := newInstalledTargetVerificationFixtureWithProfile(
		t, []byte(targetVerifyProfileYAML), false, 0, true,
	)

	// `resource verify` without `--installation` infers the active installation ID.
	verifyOut, err := executeCommand("resource", "verify", "invented-app.mod/sample")
	if err != nil {
		t.Fatalf("resource verify without --installation: %v\n%s", err, verifyOut)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("inferred resource verify did not run check marker: %v", err)
	}

	// `adapter retire <adapter-id>` resolves the single active installation and retires it cleanly.
	stdout, stderr, err := executeTargetApprovalAtTerminal(
		t, "yes\n", nil, "adapter", "retire", fixture.identity.TargetID,
	)
	if err != nil {
		t.Fatalf("adapter retire %s: %v\nstdout=%s\nstderr=%s", fixture.identity.TargetID, err, stdout, stderr)
	}
	if !strings.Contains(stderr, "Type yes to retire:") {
		t.Errorf("adapter retire stderr missing confirmation prompt:\n%s", stderr)
	}
	if _, err := os.Stat(filepath.Join(fixture.targetRoot, "mods", "sample", "guide.md")); !os.IsNotExist(err) {
		t.Errorf("adapter retire left owned file behind: err=%v", err)
	}
}
