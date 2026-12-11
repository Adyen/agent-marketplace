package tui

import (
	"context"
	"fmt"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/internal/session"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"github.com/charmbracelet/x/ansi"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func requiringResource(name string, requires ...any) ir.Resource {
	return ir.NewSkill(name, name+" description", "", nil,
		map[string]any{"metadata": map[string]any{"requires": requires}}, ir.SourceRef{})
}

func requiringRow(name string, requires ...any) row {
	r := mkRow(name)
	r.Artifact.Resource = requiringResource(name, requires...)
	return r
}

func detailText(t *testing.T, r row) string {
	t.Helper()
	m := modelWithSelectedRow(t, r)
	m.width = 80
	out := renderDetail(m)
	if out == "" {
		t.Fatal("renderDetail produced no output")
	}
	return ansi.Strip(out)
}

func requireLine(t *testing.T, out, want string) {
	t.Helper()
	if !strings.Contains(out, want) {
		t.Fatalf("detail pane missing %q:\n%s", want, out)
	}
}

// spec: tui-rendering/requires-section-marks-each-prerequisite-state
func TestAdvisorySnapshotShowsPreviewPrerequisite(t *testing.T) {
	f := newRequiresFixture(t, false, "{include: [skill/parent]}")
	parent := findV4ToggleRow(t, f.snap.rows, "parent")
	requireLine(t, detailText(t, parent), `preview skill "child"`)
}

// spec: tui-rendering/required-by-section-uses-prerequisite-provenance
func TestImpliedRowShowsRequiredBySection(t *testing.T) {
	implied := mkRow("implied-dep")
	implied.Artifact.Implied = true
	implied.Artifact.RequiredBy = []resolver.ResourceRef{{Kind: ir.KindSkill, Name: "parent"}}

	out := detailText(t, implied)
	requireLine(t, out, "Required by:")
	requireLine(t, out, `skill "parent"`)
}

// spec: tui-rendering/resources-without-relationships-show-no-prerequisite-sections
func TestResourcesWithoutRelationshipsShowNoPrerequisiteSections(t *testing.T) {
	plain := mkRow("plain")
	rows := []row{plain}
	annotatePrerequisiteRows(rows, []resolver.ResolvedArtifact{plain.Artifact}, nil, nil, false)
	out := detailText(t, rows[0])
	if strings.Contains(out, "Requires:") || strings.Contains(out, "Required by:") {
		t.Fatalf("unrelated resource must not render prerequisite sections:\n%s", out)
	}

	// Malformed declarations are dropped by the catalog parser, keep their
	// existing diagnostic elsewhere, and produce no Requires section.
	bad := requiringRow("bad", 123, map[string]any{"kind": "bogus", "name": "x"})
	rows = []row{bad}
	annotatePrerequisiteRows(rows, []resolver.ResolvedArtifact{bad.Artifact}, nil, nil, false)
	out = detailText(t, rows[0])
	if strings.Contains(out, "Requires:") || strings.Contains(out, "Required by:") {
		t.Fatalf("malformed declarations must not render prerequisite sections:\n%s", out)
	}
}

// spec: tui-rendering/prerequisite-text-is-escaped-and-redacted
func TestRequirementHintShowsRegistryAndPath(t *testing.T) {
	hint := requirementHint(catalog.Requirement{
		Kind:     ir.KindSkill,
		Name:     "dep",
		Registry: "https://user:secret@example.com/r.git",
		Path:     "libs/dep",
	})
	if !strings.Contains(hint, "***@example.com/r.git") {
		t.Fatalf("redacted registry hint expected, got %q", hint)
	}
	if !strings.Contains(hint, "libs/dep") {
		t.Fatalf("path hint expected alongside the registry hint, got %q", hint)
	}
}

func flatRowText(r row) string {
	return formatFlatItem(flatItem{Kind: flatArtifact, Row: r, Depth: 1}, 80, false)
}

// spec: tui-rendering/implied-and-unmet-rows-are-marked
func TestImpliedAndUnmetRowsAreMarked(t *testing.T) {
	implied := mkRow("implied-dep")
	implied.Artifact.Implied = true
	if out := flatRowText(implied); !strings.Contains(out, "req") {
		t.Fatalf("implied row must carry a req badge:\n%s", out)
	}

	requirer := requiringRow("requirer", "skill:missing-dep")
	rows := []row{requirer}
	annotatePrerequisiteRows(rows, []resolver.ResolvedArtifact{requirer.Artifact}, nil, []error{
		&resolver.UnmetRequirementWarning{ResourceKind: ir.KindSkill, ResourceName: "requirer",
			Requirement: catalog.Requirement{Kind: ir.KindSkill, Name: "missing-dep"}, Reason: resolver.UnmetReasonNotFound},
	}, false)
	if out := flatRowText(rows[0]); !strings.Contains(out, "⚠") {
		t.Fatalf("requiring row must carry a warning marker:\n%s", out)
	}
}

// spec: tui-rendering/preview-only-and-unrelated-rows-are-not-marked
func TestPreviewOnlyAndUnrelatedRowsAreNotMarked(t *testing.T) {
	preview := mkRow("preview-dep")
	preview.Artifact.Implied = true
	preview.Artifact.PreviewOnly = true
	if out := flatRowText(preview); strings.Contains(out, "req") {
		t.Fatalf("preview-only row must not carry a req badge:\n%s", out)
	}

	plain := mkRow("plain")
	rows := []row{plain}
	annotatePrerequisiteRows(rows, []resolver.ResolvedArtifact{plain.Artifact}, nil, nil, false)
	got := flatRowText(rows[0])
	want := flatRowText(plain)
	if got != want {
		t.Fatalf("unrelated row must render unchanged:\n got %q\nwant %q", got, want)
	}
}

// requiresFixture builds a directory-source registry whose "parent" skill
// requires "child", plus a v4 project config. expand controls requires.expand;
// resources is the v4 resources block for the source (e.g. "{include: [skill/parent]}").
// extra maps additional or replacement skill names to their required skill
// names (nil for none), written after the defaults.
func newRequiresFixture(t *testing.T, expand bool, resources string, extra ...map[string][]string) *bulkFixture {
	t.Helper()
	home := t.TempDir()
	repo := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".state"))
	t.Setenv("TMPDIR", t.TempDir())
	source := filepath.Join(t.TempDir(), "source")
	write := func(rel, content string) {
		path := filepath.Join(source, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeSkill := func(name string, requires []string) {
		body := fmt.Sprintf("---\nname: %s\ndescription: %s skill\n", name, name)
		if len(requires) > 0 {
			body += "metadata:\n  requires:\n"
			for _, req := range requires {
				body += "    - skill:" + req + "\n"
			}
		}
		body += "---\n\n# " + name + "\n"
		write(filepath.Join("skills", name, "SKILL.md"), body)
	}
	writeSkill("parent", []string{"child"})
	writeSkill("child", nil)
	writeSkill("other", nil)
	for _, skills := range extra {
		for name, requires := range skills {
			writeSkill(name, requires)
		}
	}

	projectPath := filepath.Join(repo, ".agents", "config.yaml")
	project := fmt.Sprintf("apiVersion: agent-marketplace/v4\nharnesses: [devin]\nrequires: {expand: %v}\nsources:\n  local:\n    directory: %s\nresources:\n  local: %s\n", expand, source, resources)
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

func runToggle(t *testing.T, f *bulkFixture, act toggleAction) configWrittenMsg {
	t.Helper()
	msg, ok := runDependencyScopedToggle(context.Background(), f.workspace, act, f.mutate())().(configWrittenMsg)
	if !ok {
		t.Fatalf("expected configWrittenMsg")
	}
	if msg.err != nil {
		t.Fatalf("toggle failed: %v", msg.err)
	}
	return msg
}

// spec: tui-interactions/enabled-toggle-off-excludes-a-still-required-resource
func TestEnabledToggleOffDirectlySelectedRequiredWritesExclusion(t *testing.T) {
	f := newRequiresFixture(t, true, "{include: [skill/parent, skill/child]}")

	child := findV4ToggleRow(t, f.snap.rows, "child")
	if child.Artifact.Implied || len(child.Artifact.RequiredBy) == 0 {
		t.Fatalf("directly selected child must carry prerequisite provenance, got %+v", child.Artifact)
	}
	act := scopedToggleAction(child, scopeProject)
	runToggle(t, f, act)

	updated := string(mustReadFile(t, f.projectPath))
	if !strings.Contains(updated, "exclude") || !strings.Contains(updated, "skill/child") {
		t.Fatalf("toggle off must remove the direct selection and write the exclusion:\n%s", updated)
	}
	reloaded := readSnapshot(context.Background(), f.repo, f.home, catalogLoadRefresh)
	notes := prerequisiteToggleNotes(&act, reloaded, nil)
	if len(notes) == 0 {
		t.Fatalf("footer must show the dependent's resulting unmet warning")
	}
	assertNoConfigStaging(t)
}

// spec: tui-interactions/advisory-toggle-off-writes-no-prerequisite-exclusion
func TestAdvisoryToggleOffWritesNoPrerequisiteExclusion(t *testing.T) {
	f := newRequiresFixture(t, false, "{include: [skill/parent, skill/child]}")

	child := findV4ToggleRow(t, f.snap.rows, "child")
	act := scopedToggleAction(child, scopeProject)
	runToggle(t, f, act)
	childDiff := string(mustReadFile(t, f.projectPath))

	// Reload before the control fixture rebinds the global config loaders.
	reloaded := readSnapshot(context.Background(), f.repo, f.home, catalogLoadRefresh)
	notes := prerequisiteToggleNotes(&act, reloaded, nil)

	// A control disabling an unrelated resource proves the written bytes are
	// the ordinary toggle-off exclusion, not a prerequisite-specific one.
	control := newRequiresFixture(t, false, "{include: [skill/other, skill/child]}")
	controlAct := scopedToggleAction(findV4ToggleRow(t, control.snap.rows, "other"), scopeProject)
	runToggle(t, control, controlAct)
	controlDiff := string(mustReadFile(t, control.projectPath))

	if !strings.Contains(childDiff, "exclude") || !strings.Contains(controlDiff, "exclude") {
		t.Fatalf("ordinary toggle-off exclusion expected:\n%s\n---\n%s", childDiff, controlDiff)
	}
	if exclude := childDiff[strings.Index(childDiff, "exclude"):]; strings.Contains(exclude, "parent") {
		t.Fatalf("must not exclude the requiring resource:\n%s", childDiff)
	}
	if !strings.Contains(childDiff, "skill/parent") {
		t.Fatalf("the requiring resource must remain selected:\n%s", childDiff)
	}
	if _, err := os.Stat(filepath.Join(f.repo, ".agents", "config.local.yaml")); !os.IsNotExist(err) {
		t.Fatalf("advisory toggle-off must not write another scope's file")
	}
	if len(notes) == 0 {
		t.Fatalf("footer still shows the dependent's resulting unmet warning")
	}
	assertNoConfigStaging(t)
}

// spec: tui-interactions/toggle-off-keeps-policy-and-scope-authorization
func TestToggleOffKeepsPolicyAndScopeAuthorization(t *testing.T) {
	f := newRequiresFixture(t, true, "{include: [skill/parent, skill/child], required: true}")

	child := findV4ToggleRow(t, f.snap.rows, "child")
	if !child.Artifact.Required {
		t.Fatalf("required fixture must resolve child as required")
	}
	m := newViewModel(t, f.snap.rows)
	if denial := m.rowToggleEligibility(child); denial != toggleRequired {
		t.Fatalf("required-selection policy must not be bypassed, denial=%v", denial)
	}
	before := mustReadFile(t, f.projectPath)
	next, cmd := m.applyRowSpaceEligibility(child)
	if next.(Model).pane == paneToggleModal {
		t.Fatalf("a required prerequisite must not open the toggle modal")
	}
	if cmd != nil {
		if _, wrote := cmd().(configWrittenMsg); wrote {
			t.Fatalf("a denied toggle must not dispatch a config write")
		}
	}
	if after := mustReadFile(t, f.projectPath); string(after) != string(before) {
		t.Fatalf("a denied toggle must not write")
	}

	// An exclusion written for the project scope leaves the user layer alone.
	userPath := filepath.Join(f.home, ".agents", "config.yaml")
	_, statErr := os.Stat(userPath)
	scoped := newRequiresFixture(t, true, "{include: [skill/parent]}")
	runToggle(t, scoped, scopedToggleAction(findV4ToggleRow(t, scoped.snap.rows, "child"), scopeProject))
	if _, err := os.Stat(filepath.Join(scoped.home, ".agents", "config.yaml")); !os.IsNotExist(err) && os.IsNotExist(statErr) {
		t.Fatalf("a project-scope prerequisite exclusion must not write the user layer")
	}
	if _, err := os.Stat(filepath.Join(scoped.repo, ".agents", "config.local.yaml")); !os.IsNotExist(err) {
		t.Fatalf("a project-scope prerequisite exclusion must not write the local layer")
	}
}

// spec: tui-interactions/enabled-toggle-on-reports-also-selected-prerequisites
func TestEnabledToggleOnReportsAlsoSelectedPrerequisites(t *testing.T) {
	f := newRequiresFixture(t, true, "{include: [skill/parent]}")
	act := toggleAction{kind: ir.KindSkill, skillName: "parent", scope: scopeProject, enable: true}
	notes := prerequisiteToggleNotes(&act, f.snap, nil)
	if len(notes) != 1 {
		t.Fatalf("expected one also-selected note, got %v", notes)
	}
	want := `also selected skill "child" (required by skill "parent")`
	if notes[0] != want {
		t.Fatalf("note = %q, want %q", notes[0], want)
	}
}

// spec: tui-interactions/advisory-toggle-on-reports-would-also-select-prerequisites
func TestAdvisoryToggleOnReportsWouldAlsoSelectPrerequisites(t *testing.T) {
	f := newRequiresFixture(t, false, "{include: [skill/parent]}")
	act := toggleAction{kind: ir.KindSkill, skillName: "parent", scope: scopeProject, enable: true}
	notes := prerequisiteToggleNotes(&act, f.snap, nil)
	if len(notes) != 1 {
		t.Fatalf("expected one would-also-select note, got %v", notes)
	}
	want := `would also select skill "child" (required by skill "parent")`
	if notes[0] != want {
		t.Fatalf("note = %q, want %q", notes[0], want)
	}
}

// spec: tui-interactions/toggle-on-without-prerequisites-adds-no-note
func TestToggleOnWithoutPrerequisitesAddsNoNote(t *testing.T) {
	f := newRequiresFixture(t, true, "{include: [skill/parent]}")
	act := toggleAction{kind: ir.KindSkill, skillName: "other", scope: scopeProject, enable: true}
	if notes := prerequisiteToggleNotes(&act, f.snap, nil); len(notes) != 0 {
		t.Fatalf("no prerequisite came along, notes=%v", notes)
	}
}
