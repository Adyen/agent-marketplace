package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func detailLine(screen, text string) int {
	for i, line := range strings.Split(ansi.Strip(screen), "\n") {
		if strings.Contains(line, "Name:") && strings.Contains(line, text) {
			return i
		}
	}
	return -1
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
