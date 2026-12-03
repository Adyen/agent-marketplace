package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// spec: tui-rendering/toggle-between-summary-layouts
func TestStackedLayoutClampsUsingFullListWidth(t *testing.T) {
	var rows []row
	for _, suffix := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		rows = append(rows, mkRow(strings.Repeat("long-name-", 4)+suffix, withGlobal))
	}
	m := newViewModel(t, rows)
	m.width, m.height = 80, 24
	m.descriptionLayout = descriptionLayoutStacked
	m.cursor = len(m.flatItems) - 1
	m.clampListOffset()
	if m.listOffset != 0 {
		t.Fatalf("all nine full-width list rows fit, but clamping hid %d items", m.listOffset)
	}
	view := ansi.Strip(m.viewContent())
	for _, name := range []string{rows[0].Artifact.Name, rows[7].Artifact.Name} {
		if !strings.Contains(view, name) {
			t.Fatalf("stacked list lost fitting row %q:\n%s", name, view)
		}
	}
}

func detailLine(screen, text string) int {
	for i, line := range strings.Split(ansi.Strip(screen), "\n") {
		if strings.Contains(line, "Name:") && strings.Contains(line, text) {
			return i
		}
	}
	return -1
}

// spec: tui-rendering/stacked-summary-lists-only-kind-name-and-status
func TestStackedSummaryDescriptionAtMinimumSize(t *testing.T) {
	m := newViewModel(t, []row{mkRow("layout-demo", withGlobal)})
	m.width, m.height = 50, 12
	m.descriptionLayout = descriptionLayoutStacked
	m.rows[0].Artifact.Description = "Compact description"
	m.filteredRows = m.rows
	m.recomputeView()
	m.cursor = len(m.flatItems) - 1
	view := ansi.Strip(m.viewContent())
	for _, want := range []string{"Kind:", "Name:", "Status:", "Compact description", "Full View"} {
		if !strings.Contains(view, want) {
			t.Fatalf("minimum-size stacked summary lost %q:\n%s", want, view)
		}
	}
}

// spec: tui-rendering/toggle-between-summary-layouts
func TestDescriptionLayoutToggleMovesSummaryAndPersists(t *testing.T) {
	m := newViewModel(t, []row{mkRow("layout-demo", withGlobal)})
	m.pane = paneList
	m.width, m.height = 80, 24
	m.recomputeView()
	for i, item := range m.flatItems {
		if item.Kind == flatArtifact && item.Row.Artifact.Name == "layout-demo" {
			m.cursor = i
			break
		}
	}
	m.clampListOffset()

	if m.descriptionLayout != descriptionLayoutSideBySide {
		t.Fatalf("initial layout = %q, want side-by-side", m.descriptionLayout)
	}
	if selected, ok := m.selectedRow(); !ok || selected.Artifact.Name != "layout-demo" {
		t.Fatalf("pre-toggle selection = %+v, %v; want layout-demo", selected, ok)
	}
	sideBySideY := detailLine(m.viewContent(), "layout-demo")
	if sideBySideY < 0 || sideBySideY >= m.height/2 {
		t.Fatalf("side-by-side summary row = %d, want it in the upper half:\n%s", sideBySideY, ansi.Strip(m.viewContent()))
	}

	next, cmd := m.Update(keyPress('d'))
	m = next.(Model)
	if cmd != nil {
		t.Fatal("layout toggle should not start an asynchronous command")
	}
	if m.descriptionLayout != descriptionLayoutStacked {
		t.Fatalf("layout after d = %q, want stacked", m.descriptionLayout)
	}
	if selected, ok := m.selectedRow(); !ok || selected.Artifact.Name != "layout-demo" {
		t.Fatalf("selection changed after layout toggle: %+v, %v", selected, ok)
	}
	if m.resourceListWidth() != m.width || m.listVisibleHeight() != 11 {
		t.Fatalf("stacked list geometry = %dx%d, want 80x11", m.resourceListWidth(), m.listVisibleHeight())
	}
	stackedY := detailLine(m.viewContent(), "layout-demo")
	if stackedY < m.height/2 {
		t.Fatalf("stacked summary row = %d, want it in the lower half", stackedY)
	}
	if lines := strings.Count(m.viewContent(), "\n") + 1; lines > m.height {
		t.Fatalf("stacked view exceeds terminal height: %d lines\n%s", lines, ansi.Strip(m.viewContent()))
	}
	separatorRow := m.screenLayout().listTop() + m.listVisibleHeight()
	stackedLines := strings.Split(ansi.Strip(m.viewContent()), "\n")
	if separator := strings.Trim(stackedLines[separatorRow], "│"); separator != strings.Repeat("─", len([]rune(separator))) || len([]rune(separator)) < m.width-2 {
		t.Fatalf("row %d between list and summary = %q, want a full-width separator", separatorRow, stackedLines[separatorRow])
	}
	if stackedY <= separatorRow {
		t.Fatalf("stacked summary row = %d, want it below the separator at row %d", stackedY, separatorRow)
	}
	x, y, width, height, ok := m.previewSelectionRegion()
	if !ok || x != 1 || y != separatorRow+1 || width != m.width-1 || height != 10 {
		t.Fatalf("stacked summary selection region = (%d,%d %dx%d, %v), want it below the separator", x, y, width, height, ok)
	}

	preferenceBytes, err := os.ReadFile(prefsFile(t))
	if err != nil {
		t.Fatalf("layout toggle did not save preferences: %v", err)
	}
	var preferences viewPreferencesFile
	if err := json.Unmarshal(preferenceBytes, &preferences); err != nil {
		t.Fatalf("saved preferences are invalid JSON: %v", err)
	}
	if preferences.DescriptionLayout != descriptionLayoutStacked {
		t.Fatalf("saved layout = %q, want stacked", preferences.DescriptionLayout)
	}
	info, err := os.Stat(prefsFile(t))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("preference file mode = %o, want 600", info.Mode().Perm())
	}

	// Existing grouping settings save through the same preference file and
	// must not reset the independently selected pane layout.
	next, _ = m.Update(keyPress('v'))
	m = next.(Model)
	next, _ = m.Update(keyNamed("right"))
	m = next.(Model)
	next, _ = m.Update(keyNamed("enter"))
	m = next.(Model)
	restarted := NewModel("/repo", m.homeDir)
	if restarted.descriptionLayout != descriptionLayoutStacked {
		t.Fatalf("grouping save reset the layout to %q", restarted.descriptionLayout)
	}
	if restarted.viewSettings.GroupBy != axisSource {
		t.Fatalf("grouping save did not persist Source: %+v", restarted.viewSettings)
	}

	next, _ = m.Update(keyPress('d'))
	m = next.(Model)
	if m.descriptionLayout != descriptionLayoutSideBySide {
		t.Fatalf("second d layout = %q, want side-by-side", m.descriptionLayout)
	}
	if y := detailLine(m.viewContent(), "layout-demo"); y < 0 || y >= m.height/2 {
		t.Fatalf("summary after toggling back is at row %d, want upper half", y)
	}
	if strings.Contains(ansi.Strip(m.viewContent()), strings.Repeat("─", 20)) {
		t.Fatalf("side-by-side layout should not draw the stacked separator:\n%s", ansi.Strip(m.viewContent()))
	}
}

// spec: tui-rendering/toggle-between-summary-layouts
func TestIndependentModelsSaveOnlyConfirmedPreference(t *testing.T) {
	first := newViewModel(t, []row{mkRow("layout-demo", withGlobal)})
	second := NewModel("/repo", first.homeDir)
	first.pane, second.pane = paneList, paneList
	next, _ := first.Update(keyPress('v'))
	next, _ = next.Update(keyNamed("right"))
	next, _ = next.Update(keyNamed("enter"))
	first = next.(Model)
	next, cmd := second.Update(keyPress('d'))
	if cmd != nil {
		t.Fatal("layout save failed")
	}
	second = next.(Model)
	restarted := NewModel("/repo", first.homeDir)
	if restarted.viewSettings.GroupBy != axisSource || restarted.descriptionLayout != descriptionLayoutStacked {
		t.Fatalf("layout save overwrote grouping: %+v, %s", restarted.viewSettings, restarted.descriptionLayout)
	}
	next, _ = first.Update(keyPress('v'))
	next, _ = next.Update(keyNamed("right"))
	_, cmd = next.Update(keyNamed("enter"))
	if cmd != nil {
		t.Fatal("grouping save failed")
	}
	restarted = NewModel("/repo", second.homeDir)
	if restarted.viewSettings.GroupBy != axisKind || restarted.descriptionLayout != descriptionLayoutStacked {
		t.Fatalf("grouping save overwrote layout: %+v, %s", restarted.viewSettings, restarted.descriptionLayout)
	}
	// A layout action invoked while grouping is previewed must not accept it.
	next, _ = restarted.Update(keyPress('v'))
	next, _ = next.Update(keyNamed("right"))
	preview := next.(Model)
	_, cmd = preview.toggleDescriptionLayout()
	if cmd != nil {
		t.Fatal("preview layout save failed")
	}
	restarted = NewModel("/repo", second.homeDir)
	if restarted.viewSettings.GroupBy != axisKind {
		t.Fatalf("layout save accepted grouping preview: %+v", restarted.viewSettings)
	}
}

// spec: tui-rendering/stacked-summary-lists-only-kind-name-and-status
func TestNarrowStackedLongNameKeepsHintVisible(t *testing.T) {
	m := newViewModel(t, []row{mkRow("zz-release-long-fixture-skill", withGlobal)})
	m.width, m.height = 50, 12
	m.descriptionLayout = descriptionLayoutStacked
	m.cursor = len(m.flatItems) - 1
	m.rows[0].Artifact.Description = "Compact description"
	m.filteredRows = m.rows
	m.recomputeView()
	view := ansi.Strip(m.viewContent())
	for _, want := range []string{"Name:", "Status:", "Compact description", "enter = full view"} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %q:\n%s", want, view)
		}
	}
}

// spec: tui-mouse-navigation/terminal-gestures-deliver-only-the-selected-text
func TestStackedSelectionOmitsHintGutter(t *testing.T) {
	m := newViewModel(t, []row{mkRow("layout-demo", withGlobal)})
	m.width, m.height = 80, 24
	m.descriptionLayout = descriptionLayoutStacked
	m.cursor = len(m.flatItems) - 1
	snap := m.previewSelectionSnapshot(m.viewContent())
	got := snap.extract(selectionCell{snap.x0, snap.y0}, selectionCell{snap.x0 + snap.w - 1, snap.y0 + 2})
	want := "Kind:   skill\nName:   layout-demo space - Toggle\nStatus: enabled enter - Full View"
	if got != want {
		t.Fatalf("copied text = %q, want %q", got, want)
	}
}

// spec: tui-rendering/live-notifications-do-not-cover-detail-pane-content
func TestStackedNotificationsPreserveFittingDescription(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {120, 34}} {
		m := newViewModel(t, []row{mkRow("notification-detail", withGlobal)})
		m.width, m.height = size[0], size[1]
		m.descriptionLayout = descriptionLayoutStacked
		m.cursor = len(m.flatItems) - 1
		// Seven wrapped description rows fill the 80x24 summary exactly.
		m.rows[0].Artifact.Description = strings.Repeat("description ", 37) + "FINAL-DESCRIPTION"
		m.filteredRows = m.rows
		m.recomputeView()
		if !strings.Contains(ansi.Strip(m.viewContent()), "FINAL-DESCRIPTION") {
			t.Fatal("fixture description did not fit")
		}
		for _, note := range []string{"alpha-note", "beta-note", "gamma-note"} {
			next, _ := m.Update(toastMsg{text: note, duration: time.Minute})
			m = next.(Model)
			view := ansi.Strip(m.viewContent())
			for _, want := range []string{note, "FINAL-DESCRIPTION", "quit"} {
				if !strings.Contains(view, want) {
					t.Fatalf("%v missing %q:\n%s", size, want, view)
				}
			}
		}
	}
}

// spec: tui-rendering/toggle-between-summary-layouts
func TestDescriptionLayoutIsAvailableInCommandPalette(t *testing.T) {
	m := newViewModel(t, []row{mkRow("layout-demo", withGlobal)})
	m.pane = paneList
	m.openPalette()
	found := false
	for _, match := range m.palette.matches {
		if match.action.id == actionToggleDescriptionLayout &&
			match.action.label == "Toggle description layout" &&
			match.action.shortcut == "d" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("command palette does not offer the description layout toggle")
	}

	next, _ := m.dispatchAction(actionToggleDescriptionLayout)
	if got := next.(Model).descriptionLayout; got != descriptionLayoutStacked {
		t.Fatalf("palette action set layout to %q, want stacked", got)
	}
}

// spec: tui-rendering/stacked-summary-lists-only-kind-name-and-status
func TestStackedSummaryListsOnlyKindNameAndStatus(t *testing.T) {
	describe := func(r *row) { r.Artifact.Description = "Compact layout description" }
	m := newViewModel(t, []row{mkRow("layout-demo", withGlobal, withHarnesses("factory"), describe)})
	m.pane = paneList
	for i, item := range m.flatItems {
		if item.Kind == flatArtifact && item.Row.Artifact.Name == "layout-demo" {
			m.cursor = i
			break
		}
	}
	m.clampListOffset()

	full := ansi.Strip(renderDetail(m))
	for _, want := range []string{"Kind:", "Name:", "Status:", "Targets:", "Source:", "Compact layout description", "enter = full view"} {
		if !strings.Contains(full, want) {
			t.Fatalf("side-by-side summary lacks %q:\n%s", want, full)
		}
	}

	m.descriptionLayout = descriptionLayoutStacked
	compact := ansi.Strip(renderDetail(m))
	var labels []string
	for _, line := range strings.Split(compact, "\n") {
		if label, _, ok := strings.Cut(strings.TrimSpace(line), ":"); ok && label != "" && !strings.Contains(label, " = ") {
			labels = append(labels, label)
		}
	}
	if strings.Join(labels, ",") != "Kind,Name,Status" {
		t.Fatalf("stacked summary fields = %v, want Kind, Name, Status:\n%s", labels, compact)
	}
	if !strings.Contains(compact, "Compact layout description") {
		t.Fatalf("stacked summary lost the description:\n%s", compact)
	}
	lines := strings.Split(compact, "\n")
	for _, want := range []struct{ field, hint string }{{"Name:", "space - Toggle"}, {"Status:", "enter - Full View"}} {
		found := false
		for _, line := range lines {
			if strings.HasPrefix(strings.TrimSpace(line), want.field) {
				found = strings.HasSuffix(strings.TrimRight(line, " "), want.hint)
				break
			}
		}
		if !found {
			t.Fatalf("stacked summary should end the %s row with %q:\n%s", want.field, want.hint, compact)
		}
	}
	if strings.Contains(compact, "full view") || strings.Count(compact, "Full View") != 1 {
		t.Fatalf("stacked summary should show the hint only beside the fields:\n%s", compact)
	}
	for _, line := range lines {
		if width := ansi.StringWidth(line); width > m.descriptionWidth()-1 {
			t.Fatalf("stacked summary line is %d cells, wider than the %d-cell pane: %q", width, m.descriptionWidth()-1, line)
		}
	}

	narrow := m
	narrow.rows[0].Artifact.Name = strings.Repeat("n", 70)
	narrow.filteredRows = narrow.rows
	narrow.recomputeView()
	fallback := ansi.Strip(renderDetail(narrow))
	if !strings.HasSuffix(strings.TrimSpace(fallback), "space = toggle · enter = full view") || strings.Contains(fallback, "Full View") {
		t.Fatalf("a summary too wide for the hint column should keep the hint line below:\n%s", fallback)
	}
}

// spec: tui-startup/missing-invalid-unreadable-and-failed-save-preference-files
func TestDescriptionLayoutSaveFailureKeepsLayoutAndPreservesFile(t *testing.T) {
	m := newViewModel(t, []row{mkRow("layout-demo", withGlobal)})
	m.pane = paneList
	path := prefsFile(t)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	original := []byte(`{"version":1,"view":{"groupBy":"kind","thenBy":"none"}}`)
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	next, cmd := m.Update(keyPress('d'))
	m = next.(Model)
	if m.descriptionLayout != descriptionLayoutStacked {
		t.Fatalf("layout after failed save = %q, want stacked for this session", m.descriptionLayout)
	}
	if cmd == nil {
		t.Fatal("failed save must report a notification")
	}
	toast, ok := cmd().(toastMsg)
	if !ok || !strings.HasPrefix(toast.text, "view preferences not saved:") || toast.historyText != "View preferences could not be saved" {
		t.Fatalf("failed save notification = %#v", toast)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != string(original) {
		t.Fatalf("failed save must preserve existing bytes, got %q err %v", data, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != filepath.Base(path) {
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		t.Fatalf("failed save left residue in %s: %v", dir, names)
	}
}
