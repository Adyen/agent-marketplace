package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/materialize"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	"github.com/charmbracelet/x/ansi"
)

// spec: target-profile-place/tui-guides-herdr-target-selection-approval-status-and-collision-remediation
func TestPlaceTargetsPackagesAndDetails(t *testing.T) {
	m := Model{
		width: 80, height: 24,
		placeView: pipeline.DeployedPlaceView{
			Targets: []pipeline.PlaceTargetView{{
				TargetID: "herdr-app", Enabled: true, ApprovalStatus: "trusted",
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
		"Adapters", "herdr-app", "enabled", "trusted", "pane-switcher",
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
		"adapter: herdr-app", "trust: trusted", "canonical root: /tmp/herdr-app",
		"installation: install-1", "adapter revision: profile-1",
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

// spec: tui-navigation/adapters-subgroup-resources-per-adapter-with-independent-folding-and-search
func TestPlaceAdapterSubgroupsFoldAndSearch(t *testing.T) {
	m := Model{
		width: 80, height: 24,
		placeView: pipeline.DeployedPlaceView{
			Targets: []pipeline.PlaceTargetView{
				{
					TargetID: "herdr-app", Enabled: true, ApprovalStatus: "trusted",
					CanonicalRoot: "/tmp/herdr-app", InstallationID: "install-1", ProfileRevision: "profile-1",
				},
				{
					TargetID: "pending-app", Enabled: true, ApprovalStatus: "pending-trust",
					CanonicalRoot: "/tmp/pending-app", ProfileRevision: "profile-2",
				},
			},
			Packages: []pipeline.PlaceStatusRow{
				{
					TargetID: "herdr-app", Kind: "herdr-app/mod", Name: "pane-switcher",
					Placement: "placed", ProfileRevision: "profile-1", PackageRevision: "package-1",
					Verification: "passed", Verified: true, RuntimeEvidence: "not exercised",
				},
				{
					TargetID: "herdr-app", Kind: "herdr-app/theme", Name: "midnight-theme",
					Placement: "placed", ProfileRevision: "profile-1", PackageRevision: "package-2",
					Verification: "not-configured", RuntimeEvidence: "not exercised",
				},
			},
		},
	}
	m.rebuildFlatItems()

	// Expect: Adapters (4) -> herdr-app (3) -> 3 rows at Depth 2 -> pending-app (1) -> 1 row at Depth 2.
	if len(m.flatItems) != 7 {
		t.Fatalf("len(flatItems) = %d, want 7: %#v", len(m.flatItems), m.flatItems)
	}
	if m.flatItems[0].Kind != flatSection || m.flatItems[0].SectionPath != "place:targets" ||
		m.flatItems[0].SectionTitle != "Adapters" || m.flatItems[0].SectionCount != 4 || m.flatItems[0].SectionDepth != 0 {
		t.Fatalf("top Adapters section = %+v", m.flatItems[0])
	}
	if m.flatItems[1].Kind != flatSection || m.flatItems[1].SectionPath != "place:target:herdr-app" ||
		m.flatItems[1].SectionTitle != "herdr-app" || m.flatItems[1].SectionCount != 3 || m.flatItems[1].SectionDepth != 1 {
		t.Fatalf("herdr-app subgroup = %+v", m.flatItems[1])
	}
	for _, idx := range []int{2, 3, 4} {
		if m.flatItems[idx].Kind != flatArtifact || m.flatItems[idx].Depth != 2 {
			t.Fatalf("herdr-app child[%d] = %+v, want flatArtifact at Depth 2", idx, m.flatItems[idx])
		}
	}
	if m.flatItems[5].Kind != flatSection || m.flatItems[5].SectionPath != "place:target:pending-app" ||
		m.flatItems[5].SectionTitle != "pending-app" || m.flatItems[5].SectionCount != 1 || m.flatItems[5].SectionDepth != 1 {
		t.Fatalf("pending-app subgroup = %+v", m.flatItems[5])
	}
	if m.flatItems[6].Kind != flatArtifact || m.flatItems[6].Depth != 2 || m.flatItems[6].Row.PlaceTarget == nil || m.flatItems[6].Row.PlaceTarget.TargetID != "pending-app" {
		t.Fatalf("pending-app child = %+v, want pending-app target row at Depth 2", m.flatItems[6])
	}

	// Folding a resource inside herdr-app with setFoldAtCursor(true) collapses only herdr-app
	// and leaves pending-app expanded.
	selectPlaceRow(t, &m, "pane-switcher", false)
	m.setFoldAtCursor(true)
	m.rebuildFlatItems()
	if m.cursor != 1 || m.flatItems[m.cursor].SectionPath != "place:target:herdr-app" || !m.flatItems[m.cursor].Collapsed {
		t.Fatalf("after collapsing herdr-app: cursor=%d item=%+v", m.cursor, m.flatItems[m.cursor])
	}
	if len(m.flatItems) != 4 {
		t.Fatalf("len(flatItems) with herdr-app folded = %d, want 4 (Adapters, folded herdr-app, pending-app, pending-app row)", len(m.flatItems))
	}
	if m.flatItems[2].SectionPath != "place:target:pending-app" || m.flatItems[2].Collapsed {
		t.Fatalf("sibling pending-app subgroup unexpectedly changed: %+v", m.flatItems[2])
	}

	// Search filters per-adapter subgroups and keeps pre-search fold state untouched when cleared.
	m.filter = "pane-switcher"
	m.recomputeView()
	if len(m.flatItems) != 3 {
		t.Fatalf("filtered flatItems = %d, want 3 (Adapters, herdr-app, pane-switcher)", len(m.flatItems))
	}
	if m.flatItems[0].SectionCount != 1 || m.flatItems[1].SectionPath != "place:target:herdr-app" || m.flatItems[1].SectionCount != 1 {
		t.Fatalf("filtered section counts = top:%+v sub:%+v", m.flatItems[0], m.flatItems[1])
	}
	if m.flatItems[2].Row.Artifact.Name != "pane-switcher" {
		t.Fatalf("filtered row = %+v, want pane-switcher", m.flatItems[2])
	}

	// Clearing search restores the user's pre-search fold state (herdr-app still folded).
	m.filter = ""
	m.recomputeView()
	if len(m.flatItems) != 4 || !m.flatItems[1].Collapsed {
		t.Fatalf("clearing search did not restore pre-search fold state: len=%d item1=%+v", len(m.flatItems), m.flatItems[1])
	}

	// Collapsing top-level Adapters hides all adapter subgroups and rows.
	m.cursor = 0
	m.toggleFoldAtCursor()
	m.rebuildFlatItems()
	if len(m.flatItems) != 1 || !m.flatItems[0].Collapsed {
		t.Fatalf("collapsing Adapters left %d items: %+v", len(m.flatItems), m.flatItems)
	}
}

// spec: tui-navigation/harness-modal-preserves-adapters-and-adapter-rows-report-accurate-kind-drift-search-and-toggle-guards
func TestPlaceAdapterUXKindDriftSearchToggleAndWrap(t *testing.T) {
	m := Model{
		width: 80, height: 24,
		placeView: pipeline.DeployedPlaceView{
			Targets: []pipeline.PlaceTargetView{
				{
					TargetID: "herdr-app", Enabled: true, ApprovalStatus: "trusted",
					CanonicalRoot: "/tmp/herdr-app", InstallationID: "install-1", ProfileRevision: "profile-1",
				},
				{
					TargetID: "quiet-app", Enabled: false, ApprovalStatus: "trusted",
					CanonicalRoot: "/tmp/quiet-app", InstallationID: "install-2", ProfileRevision: "profile-2",
				},
			},
			Packages: []pipeline.PlaceStatusRow{
				{
					TargetID: "herdr-app", Kind: "herdr-app/mod", Name: "pane-switcher",
					Placement: "placed", ProfileRevision: "profile-1", PackageRevision: "package-1",
					Verification: "passed", Verified: true,
					Drift: []string{"mods/pane-switcher/jsconfig.json"},
				},
			},
		},
	}
	m.rebuildFlatItems()

	// Preview pane reports accurate Kind (never "skill"), Drift, and omits "space = toggle".
	selectPlaceRow(t, &m, "herdr-app", true)
	adapterPreview := ansi.Strip(renderDetail(m))
	if !strings.Contains(adapterPreview, "adapter") || strings.Contains(adapterPreview, "Kind:   skill") {
		t.Fatalf("adapter preview should show Kind adapter, not skill:\n%s", adapterPreview)
	}
	if strings.Contains(adapterPreview, "space = toggle") {
		t.Fatalf("adapter preview should not advertise space = toggle:\n%s", adapterPreview)
	}

	selectPlaceRow(t, &m, "pane-switcher", false)
	modRow := m.flatItems[m.cursor].Row
	if placeRowGlyph(modRow) != "!" || !strings.Contains(placePackageListStatus(modRow.PlacePackage, nil), "drifted") {
		t.Fatalf("drifted mod should show ! glyph and drifted status, got %q / %q",
			placeRowGlyph(modRow), placePackageListStatus(modRow.PlacePackage, nil))
	}
	modPreview := ansi.Strip(renderDetail(m))
	for _, want := range []string{"herdr-app/mod", "drifted", "mods/pane-switcher/jsconfig.json"} {
		if !strings.Contains(modPreview, want) {
			t.Fatalf("drifted mod preview missing %q:\n%s", want, modPreview)
		}
	}
	if strings.Contains(modPreview, "space = toggle") {
		t.Fatalf("mod preview should not advertise space = toggle:\n%s", modPreview)
	}

	// Space on adapter row, mod row, and Adapters section header must not open toggle/bulk modals.
	nextModel, cmd := m.dispatchAction(actionToggle)
	next := nextModel.(Model)
	if next.pane != paneList || cmd == nil {
		t.Fatalf("Space on mod row should stay on paneList with toast, got pane=%v cmd=%v", next.pane, cmd)
	}
	m.cursor = 0 // Adapters section header
	nextModel, cmd = m.dispatchAction(actionToggle)
	next = nextModel.(Model)
	if next.pane != paneList || cmd == nil {
		t.Fatalf("Space on Adapters section should stay on paneList with toast, got pane=%v cmd=%v", next.pane, cmd)
	}

	// Search text matches "disabled" only for disabled adapters, "adapter", and "drift",
	// and renderSearchRow counts matched adapter rows.
	m.filter = "disabled"
	m.recomputeView()
	if got := ansi.Strip(renderSearchRow(m)); !strings.Contains(got, "1 match") {
		t.Fatalf("search 'disabled' should report 1 match, got %q", got)
	}
	if len(m.filteredPlaceRows()) != 1 || m.filteredPlaceRows()[0].PlaceTarget.TargetID != "quiet-app" {
		t.Fatalf("search 'disabled' matched %+v, want only quiet-app", m.filteredPlaceRows())
	}

	m.filter = "drift"
	m.recomputeView()
	if got := ansi.Strip(renderSearchRow(m)); !strings.Contains(got, "1 match") {
		t.Fatalf("search 'drift' should report 1 match, got %q", got)
	}

	m.filter = "adapter herdr-app"
	m.recomputeView()
	if len(m.filteredPlaceRows()) != 1 || m.filteredPlaceRows()[0].PlaceTarget.TargetID != "herdr-app" {
		t.Fatalf("search 'adapter herdr-app' matched %+v, want herdr-app", m.filteredPlaceRows())
	}

	// Wrapped continuation lines preserve leading indentation.
	wrapped := wrapFlatItemLine("    ! Adapter pending-app · enabled · pending-trust", 34)
	lines := strings.Split(wrapped, "\n")
	if len(lines) < 2 || !strings.HasPrefix(lines[1], "    ") {
		t.Fatalf("wrapped continuation line should preserve 4-space indent:\n%q", wrapped)
	}
}

// spec: tui-navigation/full-width-adapter-detail-drift-triggered-sync-and-trust-remediation-in-tui
func TestPlaceAdapterDetailFullWidthWordWrapAndFooter(t *testing.T) {
	m := Model{
		width: 80, height: 24,
		placeView: pipeline.DeployedPlaceView{
			Targets: []pipeline.PlaceTargetView{{
				TargetID: "herdr-app", Enabled: true, ApprovalStatus: "trusted",
				CanonicalRoot: "/tmp/herdr-app", InstallationID: "install-1", ProfileRevision: "profile-1",
			}},
			Packages: []pipeline.PlaceStatusRow{{
				TargetID: "herdr-app", Kind: "herdr-app/mod", Name: "pane-switcher",
				Placement: "placed", ProfileRevision: "profile-1", PackageRevision: "package-1",
				Verification: "passed", Verified: true, RuntimeEvidence: "not exercised",
			}},
		},
	}
	m.rebuildFlatItems()

	selectPlaceRow(t, &m, "herdr-app", true)
	m.enterDetailPane()
	frame := ansi.Strip(m.viewContent())
	if strings.Contains(frame, "No bundle tree available") {
		t.Fatalf("adapter detail rendered the empty bundle tree split:\n%s", frame)
	}
	for _, want := range []string{"esc/q back", "Ctrl+C quit", "adapter: herdr-app", "canonical root:"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("adapter detail frame is missing %q:\n%s", want, frame)
		}
	}
	if m.bundle != nil {
		t.Fatal("adapter detail opened a filesystem bundle")
	}
	if x0, _, w, _, ok := m.previewSelectionRegion(); !ok || x0 != 0 || w != m.width {
		t.Fatalf("adapter detail preview selection bounds = (%d,%d,%t), want full pane width %d", x0, w, ok, m.width)
	}

	// Word wrapping breaks at word boundaries and only splits overlong tokens.
	if got := fitPlaceDetail("adapter: aaa bbbb cc", 10); got != "adapter:\naaa bbbb\ncc" {
		t.Fatalf("fitPlaceDetail word wrap = %q", got)
	}
	if got := fitPlaceDetail("aaaaaaaaaaaaaaaaaaaa", 10); got != "aaaaaaaaaa\naaaaaaaaaa" {
		t.Fatalf("fitPlaceDetail overlong token wrap = %q", got)
	}
}

// spec: tui-navigation/full-width-adapter-detail-drift-triggered-sync-and-trust-remediation-in-tui
func TestPlaceAdapterChildRowsTrimScopedKind(t *testing.T) {
	pkg := pipeline.PlaceStatusRow{
		TargetID: "herdr-app", Kind: "herdr-app/mod", Name: "pane-switcher",
		Verification: "passed", RuntimeEvidence: "not exercised",
	}
	r := row{PlacePackage: &pkg}
	if got := placeListRowText(r); !strings.HasPrefix(got, "mod pane-switcher") || strings.Contains(got, "herdr-app/mod") {
		t.Fatalf("subgroup child row kept the adapter prefix: %q", got)
	}
	if got := placeRowSearchText(r); !strings.Contains(got, "herdr-app/mod") {
		t.Fatalf("search text lost the scoped kind: %q", got)
	}
	if got := renderPlaceDetail(r); strings.Contains(got, "mod pane-switcher") {
		t.Fatalf("detail labels changed: %q", got)
	}
}

// spec: tui-navigation/full-width-adapter-detail-drift-triggered-sync-and-trust-remediation-in-tui
func TestPlaceAdapterDriftKeepsSyncActionable(t *testing.T) {
	m := NewModel(t.TempDir(), t.TempDir(), WithDependencyLifecycle(DependencyLifecycle{
		Sync: func(context.Context, pipeline.Workspace) (pipeline.SyncResult, error) {
			return pipeline.SyncResult{}, nil
		},
	}))
	m.loading = false
	m.driftAssessment = driftReady
	m.driftReport = materialize.DriftReport{
		Missing: []materialize.DriftItem{{Name: "place:herdr-app", Reason: materialize.DriftMissing}},
		Broken:  []materialize.DriftItem{{Name: "place:pending-app", Reason: materialize.DriftBroken}},
	}
	if got := m.driftStatusSegment(); !strings.Contains(ansi.Strip(got), "out of sync") {
		t.Fatalf("adapter drift did not surface in the status segment: %q", got)
	}
	next, cmd := m.dispatchAction(actionSync)
	if cmd == nil || !next.(Model).syncing {
		t.Fatal("adapter drift fell through to the already-in-sync toast instead of syncing")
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
