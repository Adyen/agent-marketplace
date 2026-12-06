package materialize

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

const rejectedSatisfactionSentinel = "/tmp/rejected-hook --token=not-a-real-secret"

const preservedLegacySentinel = "echo preserved-handwritten-sentinel"

func nativeHookSatisfaction(t *testing.T, event, rule string, sources []ownership.HookSourceEvidence) ownership.HookSatisfaction {
	t.Helper()
	entry := nativeHookProofEntry(t, event, rule, sources[0].Resource, sources[0].SourceDigest)
	return ownership.HookSatisfaction{
		Container:      entry.Container,
		IdentityDigest: entry.IdentityDigest,
		ValueDigest:    entry.ValueDigest,
		Sources:        append([]ownership.HookSourceEvidence(nil), sources...),
	}
}

func assertNativeHookSatisfactionRecord(t *testing.T, proof ownership.Proof, id ownership.EntryID, valueDigest, resource, sourceDigest string) {
	t.Helper()
	satisfactions := proof.HookSatisfactions()
	if len(satisfactions) != 1 {
		t.Fatalf("native hook satisfactions = %+v, want one record", satisfactions)
	}
	got := satisfactions[0]
	wantSources := []ownership.HookSourceEvidence{{Resource: resource, SourceDigest: sourceDigest}}
	if got.ID() != id || got.ValueDigest != valueDigest || !reflect.DeepEqual(got.Sources, wantSources) {
		t.Fatalf("native hook satisfaction = %+v, want id=%+v value=%q sources=%+v", got, id, valueDigest, wantSources)
	}
}

func writeNativeSatisfactionState(t *testing.T, nativeRoot string, layout nativeHookLayout, recordedNative []byte, entries []ownership.Entry, satisfactions []ownership.HookSatisfaction) *ownership.Store {
	t.Helper()
	store, err := ownership.Open(nativeRoot)
	if err != nil {
		t.Fatalf("open native ownership store: %v", err)
	}
	if entries == nil {
		entries = []ownership.Entry{}
	}
	if satisfactions == nil {
		satisfactions = []ownership.HookSatisfaction{}
	}
	record := ownership.Record{
		Version:       1,
		CanonicalRoot: store.CanonicalRoot(),
		RootKey:       store.RootKey(),
		Generation:    1,
		UpdatedAt:     "2026-10-03T00:00:00Z",
		Files: map[string]ownership.FileState{
			layout.rel: {
				ContentDigest:     ownership.Digest(recordedNative),
				Entries:           entries,
				HookSatisfactions: satisfactions,
			},
		},
	}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		t.Fatalf("marshal native state fixture: %v", err)
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(store.StateFile()), 0o700); err != nil {
		t.Fatalf("create state directory: %v", err)
	}
	if err := os.WriteFile(store.StateFile(), data, 0o600); err != nil {
		t.Fatalf("write native state fixture: %v", err)
	}
	return store
}

func namedHookPairFixture(t *testing.T, source config.Source, target hcc.Target, name string) ([]resolver.ResolvedArtifact, string) {
	t.Helper()
	definition := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"` + sharedSourceCommand + `"}]}],"PostToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"` + sharedSourceCommand + `"}]}]}}`
	resolved, sourceRoot := namedHookFixtures(t, source, target, name, definition)
	var pre, post resolver.ResolvedArtifact
	for _, candidate := range resolved {
		hook, ok := candidate.Resource.(*ir.Hook)
		if !ok {
			t.Fatal("Claude catalog entry is not a hook")
		}
		switch hook.Event {
		case "PreToolUse":
			pre = candidate
		case "PostToolUse":
			post = candidate
		}
	}
	if pre.Resource == nil || post.Resource == nil {
		t.Fatalf("Claude catalog ingest returned incomplete pair: %#v", resolved)
	}

	return []resolver.ResolvedArtifact{pre, post}, sourceRoot
}

func assertNoMaterializeErrors(t *testing.T, report *Report) {
	t.Helper()
	if report == nil || diag.HasErrors(report.Diags) {
		t.Fatalf("unexpected materialization errors: %+v", report)
	}
}

func assertNoMaterializeChanges(t *testing.T, report *Report) {
	t.Helper()
	for _, root := range report.PerRoot {
		if len(root.Written) != 0 || len(root.Removed) != 0 {
			t.Fatalf("unexpected materialization changes: %+v", root)
		}
	}
}

func assertFactoryLegacyHooks(t *testing.T, path, command string, expected map[string]int) {
	t.Helper()
	rules := legacyHookRules(t, path)
	for event, count := range expected {
		if len(rules[event]) != count {
			t.Fatalf("legacy event %s has %d handlers, want %d: %+v", event, len(rules[event]), count, rules)
		}
	}
	for event, handlers := range rules {
		if len(handlers) == 0 {
			continue
		}
		if _, ok := expected[event]; !ok {
			t.Fatalf("unexpected legacy event %s: %+v", event, rules)
		}
		for _, handler := range handlers {
			if handler[managedByField] != "agent-marketplace" || handler["matcher"] != "Execute" {
				t.Fatalf("legacy handler = %+v, want marked Execute handler", handler)
			}
			hooks, ok := handler["hooks"].([]any)
			if !ok || len(hooks) != 1 {
				t.Fatalf("legacy handler hooks = %#v", handler["hooks"])
			}
			hook, ok := hooks[0].(map[string]any)
			if !ok || hook["type"] != "command" || hook["command"] != command {
				t.Fatalf("legacy command hook = %#v, want %q", hooks[0], command)
			}
		}
	}
}

func satisfactionPathTree(t *testing.T, root string) []string {
	t.Helper()
	if _, err := os.Lstat(root); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		t.Fatalf("stat tree %s: %v", root, err)
	}
	var paths []string
	if err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		paths = append(paths, rel)
		return nil
	}); err != nil {
		t.Fatalf("walk tree %s: %v", root, err)
	}
	sort.Strings(paths)
	return paths
}

func assertPathAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); err == nil || !os.IsNotExist(err) {
		t.Fatalf("unexpected path %s (err=%v)", path, err)
	}
}

func captureNativeSatisfactionLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	previous := slog.Default()
	var logs bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &logs
}

// spec: hook-native-location-tolerance/partial-mixed-evidence-suppresses-nothing
func TestNativeSatisfactionPartialMixedEvidenceSuppressesNothing(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	home := t.TempDir()
	t.Setenv("HOME", home)
	resolved, sourceRoot := namedHookPairFixture(t, config.RepoCommitted, hcc.TargetFactory, "beta")
	fingerprint := namedFingerprint(t, sourceRoot, "beta", string(hcc.TargetFactory), HookScopeRepository)
	seed := sharedNativeSeed(t, hcc.TargetFactory, false)
	layout, _ := nativeHookLayoutFor(hcc.TargetFactory, false)
	fullNative := []byte(`{"PreToolUse":[` + seed.rule + `],"PostToolUse":[` + seed.rule + `]}` + "\n")
	preOnly := []byte(`{"PreToolUse":[` + seed.rule + `]}` + "\n")
	postDrift := `{"hooks":[{"command":"echo drifted","type":"command"}],"matcher":"Execute"}`
	preAndDriftedPost := []byte(`{"PreToolUse":[` + seed.rule + `],"PostToolUse":[` + postDrift + `]}` + "\n")
	preEntry := nativeHookProofEntry(t, seed.event, seed.rule, "beta", fingerprint)
	postEntry := nativeHookProofEntry(t, "PostToolUse", seed.rule, "beta", fingerprint)
	preSatisfaction := nativeHookSatisfaction(t, seed.event, seed.rule, []ownership.HookSourceEvidence{{Resource: "beta", SourceDigest: fingerprint}})
	postSatisfaction := nativeHookSatisfaction(t, "PostToolUse", seed.rule, []ownership.HookSourceEvidence{{Resource: "beta", SourceDigest: fingerprint}})

	t.Run("complete_control", func(t *testing.T) {
		repoRoot := t.TempDir()
		nativeRoot := filepath.Join(repoRoot, ".factory")
		nativePath := writeNativeFile(t, nativeRoot, layout, fullNative)
		store := writeNativeSatisfactionState(t, nativeRoot, layout, fullNative, []ownership.Entry{}, []ownership.HookSatisfaction{preSatisfaction, postSatisfaction})
		nativeBefore, nativeMode, nativeMtime := fileSnapshot(t, nativePath)
		stateBefore, stateMode, stateMtime := fileSnapshot(t, store.StateFile())
		report, err := runLegacyToleranceFixture(context.Background(), repoRoot, resolved)
		if err != nil {
			t.Fatalf("sync complete proof control: %v", err)
		}
		assertNoMaterializeErrors(t, report)
		assertPathAbsent(t, legacyHookFileFor(hcc.TargetFactory, false, repoRoot, home))
		assertNoMaterializeChanges(t, report)
		assertFileUnchanged(t, nativePath, nativeBefore, nativeMode, nativeMtime)
		assertFileUnchanged(t, store.StateFile(), stateBefore, stateMode, stateMtime)
	})

	cases := []struct {
		name          string
		current       []byte
		entries       []ownership.Entry
		satisfactions []ownership.HookSatisfaction
	}{
		{name: "all_satisfaction_partial", current: preOnly, entries: []ownership.Entry{}, satisfactions: []ownership.HookSatisfaction{preSatisfaction, postSatisfaction}},
		{name: "mixed_owned_satisfaction_changed_value", current: preAndDriftedPost, entries: []ownership.Entry{preEntry}, satisfactions: []ownership.HookSatisfaction{postSatisfaction}},
		{name: "matching_owned_entry_missing_sat_clean", current: preOnly, entries: []ownership.Entry{postEntry}, satisfactions: []ownership.HookSatisfaction{preSatisfaction}},
		{name: "matching_satisfaction_missing_owned_clean", current: preOnly, entries: []ownership.Entry{preEntry}, satisfactions: []ownership.HookSatisfaction{postSatisfaction}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repoRoot := t.TempDir()
			nativeRoot := filepath.Join(repoRoot, ".factory")
			nativePath := writeNativeFile(t, nativeRoot, layout, tc.current)
			store := writeNativeSatisfactionState(t, nativeRoot, layout, fullNative, tc.entries, tc.satisfactions)
			nativeBefore, nativeMode, nativeMtime := fileSnapshot(t, nativePath)
			stateBefore, stateMode, stateMtime := fileSnapshot(t, store.StateFile())
			report, err := runLegacyToleranceFixture(context.Background(), repoRoot, resolved)
			if err != nil {
				t.Fatalf("sync partial proof: %v", err)
			}
			assertNoMaterializeErrors(t, report)
			assertFactoryLegacyHooks(t, legacyHookFileFor(hcc.TargetFactory, false, repoRoot, home), sharedSourceCommand,
				map[string]int{"PreToolUse": 1, "PostToolUse": 1})
			assertFileUnchanged(t, nativePath, nativeBefore, nativeMode, nativeMtime)
			assertFileUnchanged(t, store.StateFile(), stateBefore, stateMode, stateMtime)
		})
	}
}

// spec: hook-native-location-tolerance/invalid-satisfaction-evidence-refuses-without-mutation
func TestNativeSatisfactionInvalidEvidenceRefusesWithoutMutation(t *testing.T) {
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)
	home := t.TempDir()
	t.Setenv("HOME", home)
	repoRoot := t.TempDir()
	resolved, sourceRoot := namedHookFixture(t, config.RepoCommitted, hcc.TargetFactory, "alpha")
	resolved.Harnesses = []hcc.Target{hcc.TargetFactory, hcc.TargetCursor}
	factoryRoot := filepath.Join(repoRoot, ".factory")
	factoryLayout, _ := nativeHookLayoutFor(hcc.TargetFactory, false)
	factorySeed := sharedNativeSeed(t, hcc.TargetFactory, false)
	factoryNative := []byte(factorySeed.doc)
	factoryNativePath := writeNativeFile(t, factoryRoot, factoryLayout, factoryNative)
	factoryLegacy := legacyHookFileFor(hcc.TargetFactory, false, repoRoot, home)
	if err := os.MkdirAll(filepath.Dir(factoryLegacy), 0o755); err != nil {
		t.Fatal(err)
	}
	legacySeed := []byte(`{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"` + sharedSourceCommand + `"}],"_managed_by":"agent-marketplace"}],"PostToolUse":[{"matcher":"Write","hooks":[{"type":"command","command":"` + preservedLegacySentinel + `"}]}]}` + "\n")
	if err := os.WriteFile(factoryLegacy, legacySeed, 0o644); err != nil {
		t.Fatal(err)
	}
	legacyBefore, legacyMode, legacyMtime := fileSnapshot(t, factoryLegacy)
	if !strings.Contains(string(legacyBefore), sharedSourceCommand) || !strings.Contains(string(legacyBefore), preservedLegacySentinel) {
		t.Fatal("invalid-state fixture is missing its marked twin or handwritten sentinel")
	}
	fingerprint := namedFingerprint(t, sourceRoot, "alpha", string(hcc.TargetFactory), HookScopeRepository)
	invalid := nativeHookSatisfaction(t, factorySeed.event, factorySeed.rule, []ownership.HookSourceEvidence{{Resource: "alpha", SourceDigest: fingerprint}})
	invalid.Sources[0] = ownership.HookSourceEvidence{Resource: rejectedSatisfactionSentinel, SourceDigest: "sha256:zz"}
	factoryStore := writeNativeSatisfactionState(t, factoryRoot, factoryLayout, factoryNative, []ownership.Entry{}, []ownership.HookSatisfaction{invalid})
	factoryNativeBefore, factoryNativeMode, factoryNativeMtime := fileSnapshot(t, factoryNativePath)
	factoryStateBefore, factoryStateMode, factoryStateMtime := fileSnapshot(t, factoryStore.StateFile())
	stateTreeBefore := satisfactionPathTree(t, stateHome)
	repoTreeBefore := satisfactionPathTree(t, repoRoot)
	cursorRoot, _ := nativeHookRootFor(hcc.TargetCursor, false, repoRoot, home)
	cursorStore, err := ownership.Open(cursorRoot)
	if err != nil {
		t.Fatal(err)
	}
	cursorLegacy := legacyHookFileFor(hcc.TargetCursor, false, repoRoot, home)
	assertPathAbsent(t, cursorStore.StateFile())
	assertPathAbsent(t, cursorLegacy)
	logs := captureNativeSatisfactionLogs(t)

	dryReport, err := runLegacyToleranceFixture(context.Background(), repoRoot, []resolver.ResolvedArtifact{resolved}, WithDryRun())
	if err != nil {
		t.Fatalf("sync --check with invalid satisfaction: %v", err)
	}
	if !diag.HasCode(dryReport.Diags, diag.CodeHookNativeToleranceRefused) {
		t.Fatalf("missing native tolerance refusal: %+v", dryReport.Diags)
	}
	if strings.Contains(fmt.Sprint(dryReport.Diags), rejectedSatisfactionSentinel) || strings.Contains(logs.String(), rejectedSatisfactionSentinel) {
		t.Fatal("invalid satisfaction value leaked into diagnostics or logs")
	}
	assertFileUnchanged(t, factoryNativePath, factoryNativeBefore, factoryNativeMode, factoryNativeMtime)
	assertFileUnchanged(t, factoryStore.StateFile(), factoryStateBefore, factoryStateMode, factoryStateMtime)
	assertPathAbsent(t, cursorStore.StateFile())
	assertPathAbsent(t, cursorLegacy)
	assertFileUnchanged(t, factoryLegacy, legacyBefore, legacyMode, legacyMtime)
	if fmt.Sprint(stateTreeBefore) != fmt.Sprint(satisfactionPathTree(t, stateHome)) ||
		fmt.Sprint(repoTreeBefore) != fmt.Sprint(satisfactionPathTree(t, repoRoot)) {
		t.Fatal("dry run created filesystem or state-root residue")
	}

	report, err := runLegacyToleranceFixture(context.Background(), repoRoot, []resolver.ResolvedArtifact{resolved})
	if err != nil {
		t.Fatalf("sync with invalid satisfaction: %v", err)
	}
	if !diag.HasCode(report.Diags, diag.CodeHookNativeToleranceRefused) {
		t.Fatalf("missing native tolerance refusal: %+v", report.Diags)
	}
	if strings.Contains(fmt.Sprint(report.Diags), rejectedSatisfactionSentinel) || strings.Contains(logs.String(), rejectedSatisfactionSentinel) {
		t.Fatal("invalid satisfaction value leaked into diagnostics or logs")
	}
	assertFileUnchanged(t, factoryLegacy, legacyBefore, legacyMode, legacyMtime)
	cursorData, cursorErr := os.ReadFile(cursorLegacy)
	var cursorDocument map[string]json.RawMessage
	if cursorErr != nil || json.Unmarshal(cursorData, &cursorDocument) != nil || cursorDocument["hooks"] == nil || !strings.Contains(string(cursorData), sharedSourceCommand) {
		t.Fatalf("independent Cursor did not reconcile its hook: %v", cursorErr)
	}
	assertFileUnchanged(t, factoryNativePath, factoryNativeBefore, factoryNativeMode, factoryNativeMtime)
	assertFileUnchanged(t, factoryStore.StateFile(), factoryStateBefore, factoryStateMode, factoryStateMtime)

	t.Run("dry_run_without_state_root", func(t *testing.T) {
		emptyStateHome := t.TempDir()
		t.Setenv("XDG_STATE_HOME", emptyStateHome)
		root := t.TempDir()
		selection, _ := namedHookFixture(t, config.RepoCommitted, hcc.TargetFactory, "alpha")
		layout, _ := nativeHookLayoutFor(hcc.TargetFactory, false)
		nativeRoot := filepath.Join(root, ".factory")
		seed := sharedNativeSeed(t, hcc.TargetFactory, false)
		nativeBytes := []byte(seed.doc)
		nativePath := writeNativeFile(t, nativeRoot, layout, nativeBytes)
		store, err := ownership.Open(nativeRoot)
		if err != nil {
			t.Fatal(err)
		}
		stateTree := satisfactionPathTree(t, emptyStateHome)
		rootTree := satisfactionPathTree(t, root)
		nativeBefore, nativeMode, nativeMtime := fileSnapshot(t, nativePath)
		legacyPath := legacyHookFileFor(hcc.TargetFactory, false, root, home)
		assertPathAbsent(t, store.StateFile())
		dry, err := runLegacyToleranceFixture(context.Background(), root, []resolver.ResolvedArtifact{selection}, WithDryRun())
		if err != nil {
			t.Fatalf("sync --check without prior state: %v", err)
		}
		if dry.InSync() {
			t.Fatal("dry run without proof did not report the legacy write it would perform")
		}
		assertPathAbsent(t, store.StateFile())
		assertPathAbsent(t, legacyPath)
		assertFileUnchanged(t, nativePath, nativeBefore, nativeMode, nativeMtime)
		if fmt.Sprint(stateTree) != fmt.Sprint(satisfactionPathTree(t, emptyStateHome)) ||
			fmt.Sprint(rootTree) != fmt.Sprint(satisfactionPathTree(t, root)) {
			t.Fatal("dry run created files, state directories, locks, or temporary residue")
		}
	})
}
