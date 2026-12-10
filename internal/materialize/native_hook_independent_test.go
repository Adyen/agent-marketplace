package materialize

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"golang.org/x/sys/unix"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func isolateIndependentHookRun(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	stateHome := filepath.Join(home, "state")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	stateRoot, err := ownership.StateRoot()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(stateRoot); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ownership state root pre-exists: %s %v", stateRoot, err)
	}
	return stateRoot
}

// spec: hook-native-independent-satisfaction/independent-clients-recognize-complete-repository-projection
// spec: hook-native-independent-satisfaction/complete-portable-support-establishes-satisfaction
// spec: hook-native-independent-satisfaction/reconstruction-grants-no-ownership-or-pruning
// spec: hook-native-independent-satisfaction/read-only-reconstruction-leaves-absent-state-absent
func TestRunIndependentNativeHookSatisfaction(t *testing.T) {
	fixture := newIndependentFactoryFixture(t)
	fixture.writeNative(t, fixture.nativeBody)
	fixture.writeSupport(t, fixture.supportBytes, 0o755)
	extraSupportPath := filepath.Join(filepath.Dir(filepath.Dir(fixture.supportPath)), "unrelated.json")
	extraSupportBytes := []byte(`{"PreToolUse":[{"_managed_by":"agent-marketplace","matcher":"Manual","hooks":[{"type":"command","command":"echo handwritten support"}]}]}`)
	if err := os.WriteFile(extraSupportPath, extraSupportBytes, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(extraSupportPath, 0o640); err != nil {
		t.Fatal(err)
	}
	nativeBefore := snapshotIndependentFile(t, fixture.nativePath)
	supportBefore := snapshotIndependentFile(t, fixture.supportPath)
	extraSupportBefore := snapshotIndependentFile(t, extraSupportPath)

	fixture.run(t)
	assertIndependentFileUnchanged(t, fixture.nativePath, nativeBefore)
	assertIndependentFileUnchanged(t, fixture.supportPath, supportBefore)
	assertIndependentFileAbsent(t, fixture.legacyPath)
	assertIndependentFileUnchanged(t, extraSupportPath, extraSupportBefore)
	store, err := ownership.Open(fixture.nativeRoot)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := InspectNativeHooks(store, fixture.nativeRoot, hcc.TargetFactory, false)
	if err != nil {
		t.Fatalf("InspectNativeHooks: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("native entries = %#v, want selected plus unrelated unmanaged entry", entries)
	}
	for _, entry := range entries {
		if entry.Status != ownership.StatusUnmanaged {
			t.Fatalf("reconstruction changed native ownership status: %#v", entry)
		}
	}
	proof, _ := store.Proof("hooks.json")
	if proof.OwnedCount() != 0 || len(proof.OwnedIDs()) != 0 || len(proof.HookSatisfactions()) != 0 {
		t.Fatalf("independent reconstruction published private proof: %+v", proof)
	}
	assertIndependentStateAbsent(t, fixture.stateRoot)
	dryReport, err := runIndependentLegacyToleranceFixture(context.Background(), fixture.repoRoot, []resolver.ResolvedArtifact{fixture.resolved}, WithDryRun())
	if err != nil || dryReport == nil {
		t.Fatalf("dry Run: %v", err)
	}
	for _, root := range dryReport.PerRoot {
		for _, written := range root.Written {
			if strings.Contains(written, "hooks.json") || strings.Contains(written, "hook-support") {
				t.Fatalf("dry Run reports a pending native/support hook write: %s", written)
			}
		}
	}
	assertIndependentStateAbsent(t, fixture.stateRoot)
	if _, err := Run(context.Background(), fixture.repoRoot, nil); err != nil {
		t.Fatalf("Run after deselection: %v", err)
	}
	assertIndependentFileAbsent(t, fixture.legacyPath)
	assertIndependentFileUnchanged(t, fixture.nativePath, nativeBefore)
	assertIndependentFileUnchanged(t, fixture.supportPath, supportBefore)
	assertIndependentFileUnchanged(t, extraSupportPath, extraSupportBefore)
	assertIndependentStateAbsent(t, fixture.stateRoot)
}

// spec: hook-native-independent-satisfaction/unproven-hooks-retain-ordinary-legacy-emission
func TestRunIndependentHookWithoutNativeProjectionRetainsLegacyOutput(t *testing.T) {
	stateRoot := isolateIndependentHookRun(t)
	fixture := writeProjectionSource(t, "echo legacy-control")
	repoRoot := t.TempDir()
	report, err := runIndependentLegacyToleranceFixture(context.Background(), repoRoot, []resolver.ResolvedArtifact{fixture.resolved})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if report == nil {
		t.Fatal("Run returned a nil report")
	}
	legacyPath := filepath.Join(repoRoot, ".factory", "hooks", "hooks.json")
	legacy, err := os.ReadFile(legacyPath)
	if err != nil || !bytes.Contains(legacy, []byte("echo legacy-control")) {
		t.Fatalf("ordinary unproven hook legacy output = %q, %v", legacy, err)
	}
	assertIndependentStateAbsent(t, stateRoot)
}

type independentFactoryFixture struct {
	resolved         resolver.ResolvedArtifact
	sourceRoot       string
	sourceDefinition string
	repoRoot         string
	stateRoot        string
	sourceKey        string
	name             string
	nativeRoot       string
	nativePath       string
	legacyPath       string
	supportPath      string
	nativeBody       []byte
	supportBytes     []byte
}

func newIndependentFactoryFixture(t *testing.T) independentFactoryFixture {
	t.Helper()
	stateRoot := isolateIndependentHookRun(t)
	source := writeFactoryProjectionDefinition(t, []byte(`{"PreToolUse":[{"matcher":"Execute","commandRegex":"^make.*$","hooks":[{"type":"command","command":"${DROID_PLUGIN_ROOT}/scripts/run.sh"}]}]}`))
	if source.resolved.Name != "PreToolUse-command" {
		t.Fatalf("catalog hook name = %q, want PreToolUse-command", source.resolved.Name)
	}
	name := source.resolved.InstalledName
	if name == "" {
		name = source.resolved.Name
	}
	repoRoot := t.TempDir()
	sourceKey := oracleSourceKey(t, source.root)
	nativeRoot := filepath.Join(repoRoot, ".factory")
	return independentFactoryFixture{
		resolved:         source.resolved,
		sourceRoot:       source.root,
		sourceDefinition: source.definition,
		repoRoot:         repoRoot,
		stateRoot:        stateRoot,
		sourceKey:        sourceKey,
		name:             name,
		nativeRoot:       nativeRoot,
		nativePath:       filepath.Join(nativeRoot, "hooks.json"),
		legacyPath:       filepath.Join(nativeRoot, "hooks", "hooks.json"),
		supportPath:      filepath.Join(nativeRoot, "hook-support", sourceKey, name, "hooks", "scripts", "run.sh"),
		nativeBody:       independentFactoryNativeBody(sourceKey, name),
		supportBytes:     []byte("#!/bin/sh\necho witness\n"),
	}
}

func independentFactoryNativeBody(sourceKey, name string) []byte {
	handler := `{"type":"command","command":"\"$FACTORY_PROJECT_DIR\"/.factory/hook-support/` + sourceKey + "/" + name + `/hooks/scripts/run.sh"}`
	group := `{"hooks":[` + handler + `],"matcher":"Execute","commandRegex":"^make.*$"}`
	return []byte(`{"PostToolUse":[{"matcher":"Edit","hooks":[{"type":"command","command":"echo handwritten"}]}],"PreToolUse":[` + group + `]}` + "\n")
}

func (f independentFactoryFixture) selectedHandler() string {
	return `{"type":"command","command":"\"$FACTORY_PROJECT_DIR\"/.factory/hook-support/` + f.sourceKey + "/" + f.name + `/hooks/scripts/run.sh"}`
}

func (f independentFactoryFixture) selectedGroup() string {
	return `{"hooks":[` + f.selectedHandler() + `],"matcher":"Execute","commandRegex":"^make.*$"}`
}

func (f independentFactoryFixture) writeNative(t *testing.T, data []byte) {
	t.Helper()
	if err := os.MkdirAll(f.nativeRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.nativePath, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func (f independentFactoryFixture) writeSupport(t *testing.T, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(f.supportPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.supportPath, data, mode); err != nil {
		t.Fatal(err)
	}
}

func (f independentFactoryFixture) run(t *testing.T) *Report {
	t.Helper()
	return runIndependentLegacyReader(t, f.repoRoot, []resolver.ResolvedArtifact{f.resolved})
}

type independentFileSnapshot struct {
	data []byte
	info os.FileInfo
}

func snapshotIndependentFile(t *testing.T, path string) independentFileSnapshot {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return independentFileSnapshot{data: data, info: info}
}

func assertIndependentFileUnchanged(t *testing.T, path string, before independentFileSnapshot) {
	t.Helper()
	after := snapshotIndependentFile(t, path)
	if !bytes.Equal(before.data, after.data) || !os.SameFile(before.info, after.info) || before.info.Mode().Perm() != after.info.Mode().Perm() || !before.info.ModTime().Equal(after.info.ModTime()) {
		t.Fatalf("read-only hook satisfaction changed %s", path)
	}
}

func assertIndependentFileAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected %s to remain absent, got %v", path, err)
	}
}

func assertIndependentStateAbsent(t *testing.T, stateRoot string) {
	t.Helper()
	if _, err := os.Lstat(stateRoot); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read-only satisfaction created ownership state: %s %v", stateRoot, err)
	}
}

func runIndependentLegacyReader(t *testing.T, repoRoot string, resolved []resolver.ResolvedArtifact) *Report {
	t.Helper()
	report, err := runIndependentLegacyToleranceFixture(context.Background(), repoRoot, resolved)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if report == nil {
		t.Fatal("Run returned a nil report")
	}
	for _, diagnostic := range report.Diags {
		if diagnostic.Severity == diag.SeverityError {
			t.Fatalf("Run reported an error diagnostic: %#v", diagnostic)
		}
	}
	return report
}

func writeIndependentClaudeHooks(t *testing.T, target hcc.Target, definition []byte) []resolver.ResolvedArtifact {
	t.Helper()
	root := t.TempDir()
	hooksPath := filepath.Join(root, "hooks", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(hooksPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hooksPath, definition, 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := catalog.Load(root, "claude")
	if err != nil {
		t.Fatalf("catalog.Load: %v", err)
	}
	if loaded.SourceHarness != "claude" {
		t.Fatalf("catalog source harness = %q, want claude", loaded.SourceHarness)
	}
	var resolved []resolver.ResolvedArtifact
	for _, entry := range loaded.Entries {
		if entry.Kind != ir.KindHook {
			continue
		}
		resolved = append(resolved, resolver.ResolvedArtifact{
			Entry:       entry,
			RegistryURL: root,
			CatalogKey:  root,
			Source:      config.RepoCommitted,
			V4Kind:      config.V4SourceDirectory,
			Harnesses:   []hcc.Target{target},
		})
	}
	if len(resolved) == 0 {
		t.Fatalf("catalog.Load returned no hooks: %#v", loaded.Entries)
	}
	return resolved
}

func replaceIndependentText(t *testing.T, body []byte, old, new string) []byte {
	t.Helper()
	if strings.Count(string(body), old) != 1 {
		t.Fatalf("expected one occurrence of %q in native fixture", old)
	}
	return []byte(strings.Replace(string(body), old, new, 1))
}

// spec: hook-native-independent-satisfaction/changed-execution-fields-do-not-establish-satisfaction
// spec: hook-native-independent-satisfaction/partial-handler-coverage-suppresses-nothing
// spec: hook-native-independent-satisfaction/reconstruction-grants-no-ownership-or-pruning
// spec: hook-native-independent-satisfaction/target-scope-and-resource-derivations-remain-isolated
func TestRunIndependentNativeHookFactoryNativeMismatchesRetainLegacy(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*testing.T, independentFactoryFixture) []byte
	}{
		{
			name: "event",
			mutate: func(t *testing.T, f independentFactoryFixture) []byte {
				return replaceIndependentText(t, f.nativeBody, `"PreToolUse":[`, `"PermissionRequest":[`)
			},
		},
		{
			name: "matcher",
			mutate: func(t *testing.T, f independentFactoryFixture) []byte {
				return replaceIndependentText(t, f.nativeBody, `"matcher":"Execute"`, `"matcher":"Read"`)
			},
		},
		{
			name: "handler_type",
			mutate: func(t *testing.T, f independentFactoryFixture) []byte {
				handler := f.selectedHandler()
				changed := strings.Replace(handler, `"type":"command"`, `"type":"prompt"`, 1)
				return replaceIndependentText(t, f.nativeBody, handler, changed)
			},
		},
		{
			name: "command",
			mutate: func(t *testing.T, f independentFactoryFixture) []byte {
				handler := f.selectedHandler()
				changed := strings.Replace(handler, "scripts/run.sh", "scripts/other.sh", 1)
				return replaceIndependentText(t, f.nativeBody, handler, changed)
			},
		},
		{
			name: "prompt",
			mutate: func(t *testing.T, f independentFactoryFixture) []byte {
				handler := f.selectedHandler()
				changed := strings.TrimSuffix(handler, "}") + `,"prompt":"different"}`
				return replaceIndependentText(t, f.nativeBody, handler, changed)
			},
		},
		{
			name: "timeout",
			mutate: func(t *testing.T, f independentFactoryFixture) []byte {
				handler := f.selectedHandler()
				changed := strings.TrimSuffix(handler, "}") + `,"timeout":19}`
				return replaceIndependentText(t, f.nativeBody, handler, changed)
			},
		},
		{
			name: "environment_reference",
			mutate: func(t *testing.T, f independentFactoryFixture) []byte {
				handler := f.selectedHandler()
				changed := strings.Replace(handler, `\"$FACTORY_PROJECT_DIR\"`, `\"$HOME\"`, 1)
				return replaceIndependentText(t, f.nativeBody, handler, changed)
			},
		},
		{
			name: "meaningful_execution_extra",
			mutate: func(t *testing.T, f independentFactoryFixture) []byte {
				handler := f.selectedHandler()
				changed := strings.TrimSuffix(handler, "}") + `,"working_directory":"/tmp"}`
				return replaceIndependentText(t, f.nativeBody, handler, changed)
			},
		},
		{
			name: "ownership_marker_is_part_of_canonical_value",
			mutate: func(t *testing.T, f independentFactoryFixture) []byte {
				group := f.selectedGroup()
				changed := strings.TrimSuffix(group, "}") + `,"_managed_by":"agent-marketplace"}`
				return replaceIndependentText(t, f.nativeBody, group, changed)
			},
		},
		{
			name: "group_command_regex",
			mutate: func(t *testing.T, f independentFactoryFixture) []byte {
				return replaceIndependentText(t, f.nativeBody, `"commandRegex":"^make.*$"`, `"commandRegex":"^other.*$"`)
			},
		},
		{
			name: "partial_handler_group",
			mutate: func(t *testing.T, f independentFactoryFixture) []byte {
				return replaceIndependentText(t, f.nativeBody, f.selectedGroup(), `{"hooks":[],"matcher":"Execute","commandRegex":"^make.*$"}`)
			},
		},
		{
			name: "missing_selected_group",
			mutate: func(t *testing.T, f independentFactoryFixture) []byte {
				return replaceIndependentText(t, f.nativeBody, `"PreToolUse":[`+f.selectedGroup()+`]`, `"PreToolUse":[]`)
			},
		},
		{
			name: "duplicate_selected_group_cardinality",
			mutate: func(t *testing.T, f independentFactoryFixture) []byte {
				group := f.selectedGroup()
				return replaceIndependentText(t, f.nativeBody, `"PreToolUse":[`+group+`]`, `"PreToolUse":[`+group+`,`+group+`]`)
			},
		},
		{
			name: "wrong_resource_support_namespace",
			mutate: func(t *testing.T, f independentFactoryFixture) []byte {
				handler := f.selectedHandler()
				changed := strings.Replace(handler, "/"+f.name+"/hooks/scripts/", "/other-resource/hooks/scripts/", 1)
				return replaceIndependentText(t, f.nativeBody, handler, changed)
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newIndependentFactoryFixture(t)
			body := tc.mutate(t, f)
			f.writeNative(t, body)
			f.writeSupport(t, f.supportBytes, 0o755)
			nativeBefore := snapshotIndependentFile(t, f.nativePath)
			supportBefore := snapshotIndependentFile(t, f.supportPath)
			f.run(t)
			legacy, err := os.ReadFile(f.legacyPath)
			if err != nil || !bytes.Contains(legacy, []byte("run.sh")) {
				t.Fatalf("incomplete native value did not retain legacy output: %v %q", err, legacy)
			}
			assertIndependentFileUnchanged(t, f.nativePath, nativeBefore)
			assertIndependentFileUnchanged(t, f.supportPath, supportBefore)
			assertIndependentStateAbsent(t, f.stateRoot)
		})
	}
}

// spec: hook-native-independent-satisfaction/support-bytes-and-permissions-participate-in-the-match
func TestRunIndependentNativeHookFactorySupportMismatchRetainsLegacy(t *testing.T) {
	tests := []struct {
		name    string
		present bool
		bytes   []byte
		mode    os.FileMode
	}{
		{name: "missing"},
		{name: "bytes", present: true, bytes: []byte("#!/bin/sh\necho different\n"), mode: 0o755},
		{name: "mode", present: true, mode: 0o644},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newIndependentFactoryFixture(t)
			f.writeNative(t, f.nativeBody)
			if tc.present {
				data := tc.bytes
				if data == nil {
					data = f.supportBytes
				}
				f.writeSupport(t, data, tc.mode)
			}
			nativeBefore := snapshotIndependentFile(t, f.nativePath)
			var supportBefore independentFileSnapshot
			if tc.present {
				supportBefore = snapshotIndependentFile(t, f.supportPath)
			}
			f.run(t)
			legacy, err := os.ReadFile(f.legacyPath)
			if err != nil || !bytes.Contains(legacy, []byte("run.sh")) {
				t.Fatalf("incomplete support did not retain legacy output: %v %q", err, legacy)
			}
			assertIndependentFileUnchanged(t, f.nativePath, nativeBefore)
			if tc.present {
				assertIndependentFileUnchanged(t, f.supportPath, supportBefore)
			} else {
				assertIndependentFileAbsent(t, f.supportPath)
			}
			assertIndependentStateAbsent(t, f.stateRoot)
		})
	}
}

func assertIndependentRefusal(t *testing.T, report *Report, target hcc.Target, forbidden ...string) {
	t.Helper()
	if report == nil {
		t.Fatal("Run returned a nil report")
	}
	for _, diagnostic := range report.Diags {
		if diagnostic.Code != diag.CodeHookNativeToleranceRefused || diagnostic.Target != string(target) {
			continue
		}
		for _, value := range forbidden {
			if value != "" && strings.Contains(diagnostic.Message, value) {
				t.Fatalf("refusal diagnostic exposed a rejected value: %#v", diagnostic)
			}
		}
		return
	}
	t.Fatalf("Run diagnostics = %#v, want %s refusal for %s", report.Diags, diag.CodeHookNativeToleranceRefused, target)
}

func writeIndependentOwnershipRecord(t *testing.T, nativeRoot, rel string, nativeBytes []byte, fileState ownership.FileState) string {
	t.Helper()
	store, err := ownership.Open(nativeRoot)
	if err != nil {
		t.Fatal(err)
	}
	fileState.ContentDigest = ownership.Digest(nativeBytes)
	record := ownership.Record{
		Version:       1,
		CanonicalRoot: store.CanonicalRoot(),
		RootKey:       store.RootKey(),
		Generation:    1,
		UpdatedAt:     time.Now().UTC().Format(time.RFC3339Nano),
		Files:         map[string]ownership.FileState{rel: fileState},
	}
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	statePath := store.StateFile()
	if err := os.MkdirAll(filepath.Dir(statePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return statePath
}

// spec: hook-native-independent-satisfaction/existing-private-proof-cannot-be-bypassed
func TestRunIndependentNativeHookSharedPrivateSatisfactionCannotBeBypassed(t *testing.T) {
	f := newIndependentFactoryFixture(t)
	f.writeNative(t, f.nativeBody)
	f.writeSupport(t, f.supportBytes, 0o755)
	layout, ok := nativeHookLayoutFor(hcc.TargetFactory, false)
	if !ok {
		t.Fatal("Factory repository hook layout is unavailable")
	}
	sourceDigest := "sha256:" + strings.Repeat("e", 64)
	entry := nativeHookProofEntry(t, "PreToolUse", f.selectedGroup(), "other-resource", sourceDigest)
	satisfaction := ownership.HookSatisfaction{
		Container:      entry.Container,
		IdentityDigest: entry.IdentityDigest,
		ValueDigest:    entry.ValueDigest,
		Sources:        []ownership.HookSourceEvidence{{Resource: "other-resource", SourceDigest: sourceDigest}},
	}
	statePath := writeIndependentOwnershipRecord(t, f.nativeRoot, layout.rel, f.nativeBody, ownership.FileState{
		HookSatisfactions: []ownership.HookSatisfaction{satisfaction},
	})
	assertIndependentFileAbsent(t, f.legacyPath)
	nativeBefore := snapshotIndependentFile(t, f.nativePath)
	supportBefore := snapshotIndependentFile(t, f.supportPath)
	stateBefore := snapshotIndependentFile(t, statePath)

	f.run(t)

	legacy, err := os.ReadFile(f.legacyPath)
	if err != nil || !bytes.Contains(legacy, []byte("run.sh")) {
		t.Fatalf("public Run suppressed the legacy hook for a native identity with another resource's private satisfaction: %v %q", err, legacy)
	}
	assertIndependentFileUnchanged(t, f.nativePath, nativeBefore)
	assertIndependentFileUnchanged(t, f.supportPath, supportBefore)
	assertIndependentFileUnchanged(t, statePath, stateBefore)
}

// spec: hook-native-independent-satisfaction/stale-unavailable-or-unverified-source-establishes-no-satisfaction
// spec: hook-native-independent-satisfaction/unproven-hooks-retain-ordinary-legacy-emission
func TestRunIndependentNativeHookStaleOrUnavailableSourceRetainsLegacy(t *testing.T) {
	for _, removeDefinition := range []bool{false, true} {
		name := "stale_definition"
		if removeDefinition {
			name = "unavailable_definition"
		}
		t.Run(name, func(t *testing.T) {
			f := newIndependentFactoryFixture(t)
			f.writeNative(t, f.nativeBody)
			f.writeSupport(t, f.supportBytes, 0o755)
			nativeBefore := snapshotIndependentFile(t, f.nativePath)
			supportBefore := snapshotIndependentFile(t, f.supportPath)
			var sourceBefore independentFileSnapshot
			if removeDefinition {
				if err := os.Remove(f.sourceDefinition); err != nil {
					t.Fatal(err)
				}
			} else {
				before, err := os.ReadFile(f.sourceDefinition)
				if err != nil {
					t.Fatal(err)
				}
				changed := bytes.Replace(before, []byte("${DROID_PLUGIN_ROOT}/scripts/run.sh"), []byte("${DROID_PLUGIN_ROOT}/scripts/changed.sh"), 1)
				if bytes.Equal(before, changed) {
					t.Fatal("Factory source fixture did not contain the expected command")
				}
				if err := os.WriteFile(f.sourceDefinition, changed, 0o644); err != nil {
					t.Fatal(err)
				}
				sourceBefore = snapshotIndependentFile(t, f.sourceDefinition)
			}
			f.run(t)
			legacy, err := os.ReadFile(f.legacyPath)
			if err != nil || !bytes.Contains(legacy, []byte("run.sh")) {
				t.Fatalf("stale or unavailable source did not retain ordinary legacy output: %v %q", err, legacy)
			}
			assertIndependentFileUnchanged(t, f.nativePath, nativeBefore)
			assertIndependentFileUnchanged(t, f.supportPath, supportBefore)
			if removeDefinition {
				assertIndependentFileAbsent(t, f.sourceDefinition)
			} else {
				assertIndependentFileUnchanged(t, f.sourceDefinition, sourceBefore)
			}
			assertIndependentStateAbsent(t, f.stateRoot)
		})
	}
}

// spec: hook-native-independent-satisfaction/marked-legacy-twins-remain-byte-identical
func TestRunIndependentNativeHookPreservesMarkedLegacyTwin(t *testing.T) {
	f := newIndependentFactoryFixture(t)
	f.run(t)
	if _, err := os.Stat(f.legacyPath); err != nil {
		t.Fatalf("baseline legacy hook was not created: %v", err)
	}
	if err := os.Chmod(f.legacyPath, 0o640); err != nil {
		t.Fatal(err)
	}
	legacyBefore := snapshotIndependentFile(t, f.legacyPath)
	if !bytes.Contains(legacyBefore.data, []byte("agent-marketplace")) {
		t.Fatalf("baseline legacy output lacks its marker: %q", legacyBefore.data)
	}
	f.writeNative(t, f.nativeBody)
	f.writeSupport(t, f.supportBytes, 0o755)
	nativeBefore := snapshotIndependentFile(t, f.nativePath)
	supportBefore := snapshotIndependentFile(t, f.supportPath)
	f.run(t)
	assertIndependentFileUnchanged(t, f.legacyPath, legacyBefore)
	assertIndependentFileUnchanged(t, f.nativePath, nativeBefore)
	assertIndependentFileUnchanged(t, f.supportPath, supportBefore)
	assertIndependentStateAbsent(t, f.stateRoot)
}

// spec: hook-native-independent-satisfaction/unsafe-support-refuses-the-affected-target-without-mutation
// spec: hook-native-independent-satisfaction/target-scope-and-resource-derivations-remain-isolated
func TestRunIndependentNativeHookFactorySupportRefusalDoesNotBlockClaude(t *testing.T) {
	f := newIndependentFactoryFixture(t)
	f.writeNative(t, f.nativeBody)
	externalRoot := t.TempDir()
	externalSupport := filepath.Join(externalRoot, f.sourceKey, f.name, "hooks", "scripts", "run.sh")
	if err := os.MkdirAll(filepath.Dir(externalSupport), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(externalSupport, f.supportBytes, 0o755); err != nil {
		t.Fatal(err)
	}
	externalBefore := snapshotIndependentFile(t, externalSupport)
	if err := os.Symlink(externalRoot, filepath.Join(f.nativeRoot, "hook-support")); err != nil {
		t.Fatal(err)
	}
	claudeResolved := writeIndependentClaudeHooks(t, hcc.TargetClaude, []byte(`{"hooks":{"PostToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"echo sibling-target"}]}]}}`))
	repoRoot := f.repoRoot
	claudePath := filepath.Join(repoRoot, ".claude", "settings.json")
	claudeBody := []byte(`{"hooks":{"PostToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"echo sibling-target"}]}]}}` + "\n")
	if err := os.MkdirAll(filepath.Dir(claudePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(claudePath, claudeBody, 0o644); err != nil {
		t.Fatal(err)
	}
	factoryBefore := snapshotIndependentFile(t, f.nativePath)
	claudeBefore := snapshotIndependentFile(t, claudePath)
	resolved := append([]resolver.ResolvedArtifact{f.resolved}, claudeResolved...)
	report, err := runIndependentLegacyToleranceFixture(context.Background(), repoRoot, resolved)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	assertIndependentRefusal(t, report, hcc.TargetFactory, string(f.supportBytes), "${DROID_PLUGIN_ROOT}")
	for _, diagnostic := range report.Diags {
		if diagnostic.Severity == diag.SeverityError && diagnostic.Target == string(hcc.TargetClaude) {
			t.Fatalf("independent Claude target was blocked: %#v", diagnostic)
		}
	}
	if len(report.BlockedResources) != 1 || report.BlockedResources[0].Target != hcc.TargetFactory {
		t.Fatalf("blocked resources = %#v, want only the Factory hook", report.BlockedResources)
	}
	assertIndependentFileAbsent(t, f.legacyPath)
	assertIndependentFileAbsent(t, filepath.Join(repoRoot, ".claude", "hooks", "hooks.json"))
	assertIndependentFileUnchanged(t, f.nativePath, factoryBefore)
	assertIndependentFileUnchanged(t, claudePath, claudeBefore)
	assertIndependentFileUnchanged(t, externalSupport, externalBefore)
	assertIndependentStateAbsent(t, f.stateRoot)
}

// spec: hook-native-independent-satisfaction/changed-execution-fields-do-not-establish-satisfaction
func TestRunIndependentNativeHookDoesNotReadForeignCommandPath(t *testing.T) {
	const childEnv = "AGENT_MARKETPLACE_NATIVE_HOOK_COMMAND_PATH_CHILD"
	if os.Getenv(childEnv) == "1" {
		f := newIndependentFactoryFixture(t)
		foreignHome := t.TempDir()
		commandPath := filepath.Join(foreignHome, "scripts", "command.sh")
		if err := os.MkdirAll(filepath.Dir(commandPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := unix.Mkfifo(commandPath, 0o755); err != nil {
			t.Fatal(err)
		}
		nativeBody := replaceIndependentText(t, f.nativeBody, f.selectedHandler(), `{"type":"command","command":"`+filepath.ToSlash(commandPath)+`"}`)
		f.writeNative(t, nativeBody)
		nativeBefore := snapshotIndependentFile(t, f.nativePath)
		report := f.run(t)
		legacy, err := os.ReadFile(f.legacyPath)
		if err != nil || !bytes.Contains(legacy, []byte("run.sh")) {
			t.Fatalf("unmatched native command did not retain legacy output: %v %q", err, legacy)
		}
		assertIndependentFileUnchanged(t, f.nativePath, nativeBefore)
		if info, err := os.Lstat(commandPath); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
			t.Fatalf("foreign command path changed: %v %v", info, err)
		}
		assertIndependentStateAbsent(t, f.stateRoot)
		if len(report.Diags) != 0 {
			t.Fatalf("command path was treated as support input: %#v", report.Diags)
		}
		t.Log("COMMAND_PATH_NOT_READ")
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.v", "-test.run=^TestRunIndependentNativeHookDoesNotReadForeignCommandPath$")
	cmd.Env = append(os.Environ(), childEnv+"=1")
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("bounded command-path child timed out: %s", output)
	}
	if err != nil {
		t.Fatalf("command-path child exited %v: %s", err, output)
	}
	if !bytes.Contains(output, []byte("COMMAND_PATH_NOT_READ")) {
		t.Fatalf("command-path child did not complete its public Run control: %s", output)
	}
}
