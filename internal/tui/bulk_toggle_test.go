package tui

import (
	tea "charm.land/bubbletea/v2"
	"context"
	"fmt"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	"github.com/Adyen/agent-marketplace/internal/session"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"github.com/charmbracelet/x/ansi"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// helperFlatCursorOnSection returns a model with the cursor on the named
// top-level section header.
func helperFlatCursorOnSection(t *testing.T, rows []row, pathPrefix string) Model {
	t.Helper()
	m := newViewModel(t, rows)
	for i, it := range m.flatItems {
		if it.Kind == flatSection && strings.HasPrefix(it.SectionPath, pathPrefix) {
			m.cursor = i
			return m
		}
	}
	t.Fatalf("no section %q in %v", pathPrefix, sectionPaths(m.flatItems))
	return m
}

// spec: tui-interactions/changed-eligibility-busy-operation-and-stale-completion
func TestBulkSubmitRefusesWhileOperationBusy(t *testing.T) {
	m := helperFlatCursorOnSection(t, groupingTestRows(), "status:enabled")
	mutations := 0
	m.dependencyLifecycle.Mutate = func(context.Context, pipeline.Workspace, func(pipeline.ConfigPathMapper) error) error {
		mutations++
		return nil
	}
	mi, _ := m.Update(keyNamed("space"))
	m = mi.(Model)
	mi, _ = m.Update(keyPress('p'))
	m = mi.(Model)
	mi, _ = m.Update(keyPress('-'))
	m = mi.(Model)
	// Simulate another in-flight operation.
	op, ok := m.beginOperation(operationMutation)
	if !ok {
		t.Fatalf("could not start a blocking operation")
	}
	mi, cmd := m.Update(keyNamed("enter"))
	m = mi.(Model)
	if m.operations.Active == nil || m.operations.Active.ID != op {
		t.Fatalf("busy submit replaced the active operation")
	}
	if mutations != 0 {
		t.Fatalf("busy submit started a second mutation")
	}
	if cmd == nil {
		t.Fatalf("busy submit should surface blocked-operation feedback")
	} else if msg := cmd(); func() bool { _, ok := msg.(configWrittenMsg); return ok }() {
		t.Fatalf("busy submit must not produce a config write result")
	}
	m.finishOperation(op)
}

// bulkFixture wires a real workspace with a v4 project config and counters
// on the serialized mutation and reconcile seams.
type bulkFixture struct {
	repo         string
	home         string
	stateDir     string
	projectPath  string
	workspace    pipeline.Workspace
	snap         snapshotLoadedMsg
	mutations    int
	reconciles   int
	commitOpts   []dependencytxn.Option // forwarded to dependencytxn.Commit
	beforeCommit func()                 // runs inside the reconciler, racing Commit
}

func newBulkFixture(t *testing.T) *bulkFixture {
	t.Helper()
	home := t.TempDir()
	repo := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".state"))
	t.Setenv("TMPDIR", t.TempDir())
	source := filepath.Join(t.TempDir(), "registry.git")
	for _, name := range []string{"alpha", "beta"} {
		path := filepath.Join(source, "skills", name, "SKILL.md")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("# "+name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	projectPath := filepath.Join(repo, ".agents", "config.yaml")
	project := "apiVersion: agent-marketplace/v4\nharnesses: [devin]\nsources:\n  local:\n    directory: " + source + "\n"
	if err := os.MkdirAll(filepath.Dir(projectPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(projectPath, []byte(project), 0o640); err != nil {
		t.Fatal(err)
	}
	originalOrg, originalGlobal := session.LoadOrgConfig, session.LoadGlobalConfig
	originalRepo, originalLocal := session.LoadRepoConfig, session.LoadLocalConfig
	t.Cleanup(func() {
		session.LoadOrgConfig, session.LoadGlobalConfig = originalOrg, originalGlobal
		session.LoadRepoConfig, session.LoadLocalConfig = originalRepo, originalLocal
	})
	session.LoadOrgConfig = func() (*config.Config, error) { return nil, nil }
	session.LoadGlobalConfig = func() (*config.Config, error) { return nil, nil }
	session.LoadRepoConfig = func() (*config.Config, error) { return config.LoadConfigFromPath(projectPath) }
	session.LoadLocalConfig = func(string) (*config.LocalConfig, error) { return nil, nil }

	workspace, err := pipeline.NewWorkspace(repo, "")
	if err != nil {
		t.Fatal(err)
	}
	snap := readSnapshot(context.Background(), repo, home, catalogLoadRefresh)
	if len(snap.errs) > 0 {
		t.Fatalf("snapshot errors: %v", snap.errs)
	}
	stateBase, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &bulkFixture{repo: repo, home: home, stateDir: filepath.Join(stateBase, "txn-state"), projectPath: projectPath, workspace: workspace, snap: snap}
}

func (f *bulkFixture) projectEnableActions(t *testing.T) []toggleAction {
	t.Helper()
	var acts []toggleAction
	for _, r := range f.snap.rows {
		if r.IsAvailable && r.Artifact.Kind == ir.KindSkill {
			a := scopedToggleAction(r, scopeProject)
			a.enable = true
			acts = append(acts, a)
		}
	}
	if len(acts) != 2 {
		t.Fatalf("expected 2 eligible project actions, got %d", len(acts))
	}
	return acts
}

// mutate routes staged edits through the real dependencytxn.Commit seam.
func (f *bulkFixture) mutate() DependencyMutationFunc {
	return func(ctx context.Context, ws pipeline.Workspace, mutation func(pipeline.ConfigPathMapper) error) error {
		f.mutations++
		return pipeline.MutateConfigWithDependencies(ctx, ws.RepoRoot(), ws.LocalConfigDir(), mutation,
			func(_ context.Context, _ string, _ string, _ bool, edits []pipeline.StagedConfigEdit) (pipeline.DependencyLockView, error) {
				f.reconciles++
				if f.beforeCommit != nil {
					f.beforeCommit()
				}
				desired := make([]dependencytxn.DesiredFile, 0, len(edits))
				for _, edit := range edits {
					file := dependencytxn.DesiredFile{
						Path:     edit.Path,
						Expected: edit.Expected,
						Bytes:    edit.Bytes,
						Mode:     edit.Mode,
					}
					if edit.Expected.Exists {
						file.ExpectedMode = edit.Mode
					}
					desired = append(desired, file)
				}
				_, err := dependencytxn.Commit(ctx, f.stateDir, desired, f.commitOpts...)
				return pipeline.DependencyLockView{}, err
			})
	}
}

// spec: tui-interactions/atomic-batch-success-and-failure
func TestBulkToggleAtomicAcrossResources(t *testing.T) {
	f := newBulkFixture(t)
	acts := f.projectEnableActions(t)
	msg, ok := runBulkDependencyToggle(context.Background(), f.workspace, acts, f.mutate())().(configWrittenMsg)
	if !ok || msg.err != nil {
		t.Fatalf("bulk toggle message = %#v", msg)
	}
	if f.mutations != 1 || f.reconciles != 1 {
		t.Fatalf("bulk batch must run one mutation and one reconcile, got %d/%d", f.mutations, f.reconciles)
	}
	updated := string(mustReadFile(t, f.projectPath))
	if !strings.Contains(updated, "skill/alpha") || !strings.Contains(updated, "skill/beta") {
		t.Fatalf("bulk enable should write both selections in one layer:\n%s", updated)
	}
	assertNoConfigStaging(t)
}

// spec: tui-feedback/bulk-action-emits-one-bounded-span
func TestBulkToggleEmitsOnePrivacySafeSpan(t *testing.T) {
	e := newTestSpanExporter(t)
	ctx, tel := setupTuiTelemetry(t, e)
	defer func() { _ = tel.Shutdown(context.Background()) }()

	m := helperFlatCursorOnSection(t, groupingTestRows(), "status:enabled")
	m.ctx = ctx
	mi, _ := m.Update(keyNamed("space"))
	m = mi.(Model)
	mi, _ = m.Update(keyPress('p'))
	m = mi.(Model)
	mi, _ = m.Update(keyPress('-'))
	m = mi.(Model)
	// The confirm stage holds the evaluated batch the span must report.
	wantTargeted := strconv.Itoa(len(m.bulkModal.confirmed))
	wantSkipped := strconv.Itoa(m.bulkModal.confirmedSkipped)
	mi, _ = m.Update(keyNamed("enter"))
	m = mi.(Model)

	s := e.waitForSpan("agent_marketplace.tui.action", 5*time.Second)
	if s == nil {
		t.Fatalf("expected one bulk toggle action span")
	}
	if got := attrValue(s.Attributes, "action"); got != "bulk-toggle" {
		t.Fatalf("action attribute = %q", got)
	}
	bulkSpans := 0
	for _, sp := range e.spansNamed("agent_marketplace.tui.action") {
		if attrValue(sp.Attributes, "action") == "bulk-toggle" {
			bulkSpans++
		}
	}
	if bulkSpans != 1 {
		t.Fatalf("expected exactly one bulk-toggle span, got %d", bulkSpans)
	}
	for key, want := range map[string]string{
		"grouping.primary":   "status",
		"grouping.secondary": "none",
		"scope":              "project",
		"direction":          "disable",
		"count.targeted":     wantTargeted,
		"count.skipped":      wantSkipped,
	} {
		if got := attrValue(s.Attributes, key); got != want {
			t.Fatalf("span %s = %q, want %q", key, got, want)
		}
	}
	for _, a := range s.Attributes {
		if a.Value == nil {
			continue
		}
		v := a.Value.GetStringValue()
		for _, forbidden := range []string{"sec.git", "security", "alpha-skill", "repo.git", "frontend", "t.git"} {
			if strings.Contains(v, forbidden) || strings.Contains(a.Key, "name") || strings.Contains(a.Key, "tab") {
				t.Fatalf("span leaks identifying data %q=%q", a.Key, v)
			}
		}
	}
}

// spec: tui-rendering/groupings-and-modals-remain-safe-at-supported-sizes
func TestModalsRenderBoundedAcrossSupportedSizes(t *testing.T) {
	assertBounded := func(t *testing.T, label, frame string, w, h int, controls ...string) {
		t.Helper()
		lines := strings.Split(frame, "\n")
		if len(lines) > h {
			t.Fatalf("%s at %dx%d: %d lines > height %d", label, w, h, len(lines), h)
		}
		for i, l := range lines {
			if n := ansi.StringWidth(l); n > w {
				t.Fatalf("%s at %dx%d: line %d overflows: %d > %d", label, w, h, i, n, w)
			}
		}
		plain := ansi.Strip(frame)
		for _, c := range controls {
			if !strings.Contains(plain, c) {
				t.Fatalf("%s at %dx%d: missing control %q in:\n%s", label, w, h, c, plain)
			}
		}
	}
	assertQuits := func(t *testing.T, label string, m Model) {
		t.Helper()
		_, cmd := m.Update(ctrlCKey())
		if cmd == nil {
			t.Fatalf("%s: ctrl+c must stay reachable", label)
		}
		if _, ok := cmd().(tea.QuitMsg); !ok {
			t.Fatalf("%s: ctrl+c must quit", label)
		}
	}
	for _, sz := range []struct{ w, h int }{{50, 12}, {80, 24}, {120, 34}} {
		label := fmt.Sprintf("%dx%d", sz.w, sz.h)
		// The esc hint fits the footer from 80 columns up; at 50 it is still
		// functionally reachable via the checks below.
		esc := []string{}
		if sz.w > 50 {
			esc = []string{"esc"}
		}
		rows := append(groupingTestRows(),
			mkRow("βeta—日本語", withProject, withRegistry("uni.example/r.git", "únïcode 路径")))
		m := helperFlatCursorOnSection(t, rows, "status:enabled")
		m.width, m.height = sz.w, sz.h
		// Hostile multi-line filter string; members stay populated.
		m.filter = "β\n hostile→\x1b[7m"

		// View settings modal.
		mi, _ := m.Update(keyPress('v'))
		m = mi.(Model)
		assertBounded(t, label+" view-settings", renderViewSettingsModal(m), sz.w, sz.h, append([]string{"tab", "enter", "Status", "Source", "Kind"}, esc...)...)
		assertBounded(t, label+" view-settings composed", m.View().Content, sz.w, sz.h)
		assertQuits(t, label+" view-settings", m)
		mi, _ = m.Update(keyNamed("esc"))
		m = mi.(Model)

		// Bulk modal at each stage.
		mi, _ = m.Update(keyNamed("space"))
		m = mi.(Model)
		if m.pane != paneBulkToggle {
			t.Fatalf("%s: space must open the bulk modal", label)
		}
		assertBounded(t, label+" bulk-scope", renderBulkToggleModal(m), sz.w, sz.h, append([]string{"[g]", "[p]", "[l]", "[e]"}, esc...)...)
		assertBounded(t, label+" bulk-scope composed", m.View().Content, sz.w, sz.h)
		assertQuits(t, label+" bulk-scope", m)
		mi, _ = m.Update(keyPress('p'))
		m = mi.(Model)
		assertBounded(t, label+" bulk-direction", renderBulkToggleModal(m), sz.w, sz.h, append([]string{"[+]", "[-]"}, esc...)...)
		assertQuits(t, label+" bulk-direction", m)
		mi, _ = m.Update(keyPress('-'))
		m = mi.(Model)
		frame := renderBulkToggleModal(m)
		assertBounded(t, label+" bulk-confirm", frame, sz.w, sz.h, append([]string{"enter"}, esc...)...)
		assertBounded(t, label+" bulk-confirm composed", m.View().Content, sz.w, sz.h)
		assertQuits(t, label+" bulk-confirm", m)
		// The confirmation Enter hint appears exactly once; stage accelerator
		// keys live in the body and are not duplicated in the footer.
		if n := strings.Count(ansi.Strip(frame), "enter"); n != 1 {
			t.Fatalf("%s bulk-confirm: %d enter hints, want 1", label, n)
		}
		mi, _ = m.Update(keyNamed("esc"))
		m = mi.(Model)
		if m.pane != paneList {
			t.Fatalf("%s: esc must cancel the bulk modal", label)
		}
	}
}
