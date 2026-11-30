package tui

import (
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/pipeline"
	"github.com/charmbracelet/x/ansi"
)

// spec: target-profile-place/tui-guides-herdr-target-selection-approval-status-and-collision-remediation
func TestPlaceTargetsPackagesAndDetails(t *testing.T) {
	m := Model{
		width: 80, height: 24,
		placeView: pipeline.DeployedPlaceView{
			Targets: []pipeline.PlaceTargetView{{
				TargetID: "herdr-app", Enabled: true, ApprovalStatus: "approved",
				CanonicalRoot: "/tmp/herdr-app", InstallationID: "install-1", ProfileRevision: "profile-1",
			}},
			Packages: []pipeline.PlaceStatusRow{
				{
					TargetID: "herdr-app", Kind: "herdr-app/mod", Name: "pane-switcher",
					Placement: "placed", ProfileRevision: "profile-1", PackageRevision: "package-1",
					CheckName: "initial-load", CheckScope: "eager-package-load", Verification: "passed",
					Verified: true, HostVersion: "1.2.3", HostVersionStatus: "verified",
					ManualSetup: []string{"Bind the pane-switcher shortcut"}, RuntimeEvidence: "not exercised",
				},
				{
					TargetID: "herdr-app", Kind: "herdr-app/layout", Name: "workspace-bundle",
					CanonicalRoot: "/tmp/herdr-app", Placement: "placed",
					ProfileRevision: "profile-1", PackageRevision: "package-2",
					Verification: "unknown", UnmetRequires: []string{"herdr-app/mod/link-opener"},
					RuntimeEvidence: "not exercised",
				},
				{
					TargetID: "herdr-app", Kind: "herdr-app/theme", Name: "midnight-theme",
					Placement: "placed", ProfileRevision: "profile-1", PackageRevision: "package-3",
					Verification: "not-configured", RuntimeEvidence: "not exercised",
				},
				{
					TargetID: "herdr-app", Kind: "herdr-app/mod", Name: "helper-preview",
					Placement: "placed", ProfileRevision: "profile-1", PackageRevision: "package-4",
					CheckName: "initial-load", CheckScope: "eager-package-load",
					Verification: "failed", RuntimeEvidence: "not exercised",
				},
			},
			Collisions: []pipeline.PlaceCollision{{
				TargetID: "herdr-app", PackageID: "package-2", Kind: "herdr-app/layout",
				Name: "workspace-bundle", DestinationPath: "layouts/workspace-bundle/layout.yaml",
				Guidance: "Move or remove the unmanaged file yourself, then retry. Agent Marketplace will not adopt or overwrite it.",
			}},
		},
	}
	m.rebuildFlatItems()
	list := strings.Join(strings.Fields(ansi.Strip(renderList(m, 24))), " ")
	for _, want := range []string{
		"Place targets", "herdr-app", "enabled", "approved", "pane-switcher",
		"passed", "manual setup pending", "workspace-bundle", "unmet prerequisite",
		"midnight-theme", "not-configured", "helper-preview", "verification failed", "unowned collision",
	} {
		if !strings.Contains(list, want) {
			t.Fatalf("place list is missing %q:\n%s", want, list)
		}
	}
	selectPlaceRow(t, &m, "helper-preview", false)
	failedRow := m.flatItems[m.cursor].Row
	if failedRow.StatusText() != "verification failed" || failedRow.Glyph() != "[x]" ||
		placeRowGlyph(failedRow) != "✗" ||
		!strings.Contains(placeListRowText(failedRow), "verification failed") {
		t.Fatalf("failed Place status text/glyph/list = %q/%q/%q",
			failedRow.StatusText(), failedRow.Glyph(), placeListRowText(failedRow))
	}

	selectPlaceRow(t, &m, "herdr-app", true)
	m.enterDetailPane()
	targetDetail := strings.Join(strings.Fields(ansi.Strip(m.detailViewport.View())), " ")
	for _, want := range []string{
		"target: herdr-app", "approval: approved", "canonical root: /tmp/herdr-app",
		"installation: install-1", "profile revision: profile-1",
	} {
		if !strings.Contains(targetDetail, want) {
			t.Errorf("target detail is missing %q:\n%s", want, targetDetail)
		}
	}
	m.pane = paneList

	selectPlaceRow(t, &m, "pane-switcher", false)
	m.enterDetailPane()
	modDetail := strings.NewReplacer(" ", "", "\n", "").Replace(ansi.Strip(m.detailViewport.View()))
	for _, want := range []string{
		"check:initial-load(eager-package-load),passed",
		"pendingmanualsetup:Bindthepane-switchershortcut",
		"runtimeevidence:notexercised",
	} {
		if !strings.Contains(modDetail, want) {
			t.Errorf("mod detail is missing %q", want)
		}
	}
	m.pane = paneList

	selectPlaceRow(t, &m, "workspace-bundle", false)
	m.enterDetailPane()
	packageDetail := strings.Join(strings.Fields(ansi.Strip(m.detailViewport.View())), " ")
	for _, want := range []string{
		"verification: not-configured (unverified)",
		"unmet requires: herdr-app/mod/link-opener",
		"runtime evidence: not exercised",
	} {
		if !strings.Contains(packageDetail, want) {
			t.Errorf("package detail is missing %q:\n%s", want, packageDetail)
		}
	}
	unbroken := strings.NewReplacer(" ", "", "\n", "").Replace(ansi.Strip(m.detailViewport.View()))
	if !strings.Contains(unbroken, "/tmp/herdr-app/layouts/workspace-bundle/layout.yaml") {
		t.Errorf("package detail is missing the collision path:\n%s", packageDetail)
	}
	if !strings.Contains(unbroken, "willnotadoptoroverwriteit") {
		t.Errorf("package detail is missing non-destructive remediation:\n%s", packageDetail)
	}
}

func selectPlaceRow(t *testing.T, m *Model, name string, target bool) {
	t.Helper()
	for i, item := range m.flatItems {
		if item.Kind != flatArtifact || item.Row.Artifact.Name != name {
			continue
		}
		if target != (item.Row.PlaceTarget != nil) {
			continue
		}
		m.cursor = i
		return
	}
	t.Fatalf("place row %q was not rendered", name)
}
