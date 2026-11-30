package config

import (
	"strings"
	"testing"
)

// spec: target-profile-place/status-distinguishes-placement-manual-setup-prerequisites-and-drift
// spec: herdr-app-target/passing-initial-load-check-never-claims-runtime-readiness-or-completed-manual-setup
// spec: herdr-app-target/theme-without-a-host-check-reports-not-configured-and-unverified
// spec: resource-prerequisites/sidecar-host-prerequisite-is-accepted-and-reported-when-unmet
func TestPlacementSetupRequirementAndRuntimeEvidenceAreDistinct(t *testing.T) {
	mod := PlacePackageEvidence{
		TargetID: "herdr-app", ApprovalStatus: "approved", CanonicalRoot: "/tmp/herdr-app",
		InstallationID: "installation-1", ProfileRevision: "profile-1", PackageRevision: "package-1",
		Placement: "placed", CheckName: "initial-load", CheckScope: "eager-package-load",
		Verification: "passed", Verified: true, HostVersionStatus: "verified",
		ManualSetup:     []string{"Bind the pane-switcher key"},
		UnmetRequires:   []string{"herdr-app/mod/pane-switcher"},
		Drift:           []string{"mods/pane-switcher/main.js"},
		RuntimeEvidence: "not exercised",
	}
	rendered := strings.Join(FormatPlacePackageEvidence(mod), "\n")
	for _, want := range []string{
		"placement: placed",
		"check: initial-load (eager-package-load), passed",
		"host version: verified",
		"pending manual setup: Bind the pane-switcher key",
		"unmet requires: herdr-app/mod/pane-switcher",
		"file drift: mods/pane-switcher/main.js",
		"runtime evidence: not exercised",
	} {
		if !strings.Contains(rendered, want) {
			t.Errorf("mod evidence missing %q:\n%s", want, rendered)
		}
	}
	if strings.Contains(strings.ToLower(rendered), "ready to run") ||
		strings.Contains(strings.ToLower(rendered), "functional readiness") {
		t.Fatalf("placement and initial-load evidence claimed readiness:\n%s", rendered)
	}

	theme := PlacePackageEvidence{
		TargetID: "herdr-app", ApprovalStatus: "approved", Placement: "placed",
		Verification: "not-configured", RuntimeEvidence: "not exercised",
	}
	rendered = strings.Join(FormatPlacePackageEvidence(theme), "\n")
	if !strings.Contains(rendered, "verification: not-configured (unverified)") ||
		!strings.Contains(rendered, "runtime evidence: not exercised") {
		t.Fatalf("theme evidence collapsed placement into verification or runtime status:\n%s", rendered)
	}
}
