package materialize

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/Adyen/agent-marketplace/internal/cache"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func additiveSafetyEnv(t *testing.T) (string, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	return t.TempDir(), home
}

func additiveSafetyWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func additiveSafetyProvider(t *testing.T, target hcc.Target, machine bool, command, script string) resolver.ResolvedArtifact {
	t.Helper()
	return additiveSafetyProviderInRegistry(t, t.TempDir(), "", target, machine, command, script)
}

func additiveSafetyProviderWithTimeout(t *testing.T, target hcc.Target, machine bool, command, script string, timeout int) resolver.ResolvedArtifact {
	t.Helper()
	return additiveSafetyProviderInRegistryWithTimeout(t, t.TempDir(), "", target, machine, command, script, &timeout)
}

func additiveSafetyProviderInRegistry(t *testing.T, registryRoot, sourceSubdir string, target hcc.Target, machine bool, command, script string) resolver.ResolvedArtifact {
	t.Helper()
	return additiveSafetyProviderInRegistryWithTimeout(t, registryRoot, sourceSubdir, target, machine, command, script, nil)
}

func additiveSafetyProviderInRegistryWithTimeout(t *testing.T, registryRoot, sourceSubdir string, target hcc.Target, machine bool, command, script string, timeout *int) resolver.ResolvedArtifact {
	t.Helper()
	sourceRoot := registryRoot
	if sourceSubdir != "" {
		sourceRoot = filepath.Join(registryRoot, filepath.FromSlash(sourceSubdir))
	}
	handler := map[string]any{"type": "command", "command": command}
	if timeout != nil {
		handler["timeout"] = *timeout
	}
	definition, err := json.Marshal(map[string]any{"PreToolUse": []any{map[string]any{
		"matcher": "Execute",
		"hooks":   []any{handler},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	additiveSafetyWrite(t, filepath.Join(sourceRoot, "hooks", "hooks.json"), string(definition))
	if script != "" {
		additiveSafetyWrite(t, filepath.Join(sourceRoot, "hooks", "shared.sh"), script)
	}
	cat, err := catalog.Load(sourceRoot, "factory")
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Entries) != 1 {
		t.Fatalf("expected one source hook, got %v", cat.Entries)
	}
	entry := cat.Entries[0]
	entry.Name = "guard"
	if _, ok := entry.Resource.(*ir.Hook); !ok {
		t.Fatal("source entry is not a hook")
	}
	source := config.RepoCommitted
	if machine {
		source = config.UserPersonal
	}
	return resolver.ResolvedArtifact{
		Entry:       entry,
		RegistryURL: registryRoot,
		CatalogKey:  registryRoot,
		Source:      source,
		Harnesses:   []hcc.Target{target},
	}
}

func additiveSafetyCommands(t *testing.T, file, container, event string) []string {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	if container != "" {
		var ok bool
		document, ok = document[container].(map[string]any)
		if !ok {
			t.Fatalf("missing container %q in %s", container, data)
		}
	}
	rules, ok := document[event].([]any)
	if !ok {
		t.Fatalf("missing event array %q in %s", event, data)
	}
	var commands []string
	for _, raw := range rules {
		rule, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("invalid rule: %#v", raw)
		}
		if command, ok := rule["command"].(string); ok {
			commands = append(commands, command)
		}
		if nested, ok := rule["hooks"].([]any); ok {
			for _, handler := range nested {
				value, ok := handler.(map[string]any)
				if !ok {
					t.Fatalf("invalid handler: %#v", handler)
				}
				command, ok := value["command"].(string)
				if !ok {
					t.Fatalf("missing command: %#v", value)
				}
				commands = append(commands, command)
			}
		}
	}
	return commands
}

// spec: hook-resources/blocked-windsurf-hooks-keep-their-installed-entries
func TestWindsurfIncompleteHooksRetainManagedSiblings(t *testing.T) {
	repo, _ := additiveSafetyEnv(t)
	legacyFile := filepath.Join(repo, ".windsurf", "hooks.json")
	nativeFile := filepath.Join(repo, ".devin", "hooks.json")
	initial := "{\n// keep this comment\n\"unrelated\":true,\"hooks\":{\"pre_run_command\":[{\"command\":\"echo handwritten\"}]}}"
	additiveSafetyWrite(t, legacyFile, initial)
	legacyBefore, legacyMode, legacyMtime := fileSnapshot(t, legacyFile)
	old := additiveSafetyProvider(t, hcc.TargetWindsurf, false, "echo old", "")
	if report, err := Run(context.Background(), repo, []resolver.ResolvedArtifact{old}); err != nil || hasErrorDiagnostics(report.Diags) {
		t.Fatalf("seed native hook: %v / %v", err, report)
	}
	invalid := additiveSafetyProviderWithTimeout(t, hcc.TargetWindsurf, false, "echo invalid", "", 30)
	valid := additiveSafetyProvider(t, hcc.TargetWindsurf, false, "echo new", "")
	report, err := Run(context.Background(), repo, []resolver.ResolvedArtifact{invalid, valid})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, diagnostic := range report.Diags {
		if diagnostic.Code == diag.CodeHookWindsurfTimeoutUnsupported && diagnostic.Severity == diag.SeverityError {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing timeout refusal: %v", report.Diags)
	}
	assertFileUnchanged(t, legacyFile, legacyBefore, legacyMode, legacyMtime)
	if got := additiveSafetyCommands(t, nativeFile, "hooks", "pre_run_command"); !reflect.DeepEqual(got, []string{"echo handwritten", "echo old", "echo new"}) {
		t.Fatalf("incomplete native output = %v", got)
	}
	if windsurfProofOwns(windsurfNativeProof(t, repo), windsurfHookIdentity(t, "pre_run_command", `{"command":"echo handwritten"}`)) {
		t.Fatal("imported handwritten fallback handler became owned")
	}
	if data, err := os.ReadFile(nativeFile); err != nil || bytes.Contains(data, []byte("_managed_by")) {
		t.Fatalf("native hook marker/output error: %v / %s", err, data)
	}
}

// spec: hook-resources/legacy-windsurf-cache-links-remain-preserved
func TestWindsurfLegacyCacheLinksArePreserved(t *testing.T) {
	for _, machine := range []bool{false, true} {
		for _, mode := range []config.MaterializationMode{config.MaterializationModeSymlink, config.MaterializationModeFile} {
			t.Run(fmt.Sprintf("machine=%t/%s", machine, mode), func(t *testing.T) {
				repo, home := additiveSafetyEnv(t)
				cacheTarget := filepath.Join(cache.CacheDir(), "registry", "pre_run_command.json")
				additiveSafetyWrite(t, cacheTarget, `{"command":"echo old-cached"}`)
				oldDir := filepath.Join(repo, ".windsurf", "hooks")
				staleDir := filepath.Join(repo, ".windsurf", "workflows")
				native := filepath.Join(repo, ".devin", "hooks.json")
				if machine {
					oldDir = filepath.Join(home, ".codeium", "windsurf", "hooks")
					staleDir = filepath.Join(home, ".codeium", "windsurf", "global_workflows")
					native = filepath.Join(home, ".codeium", "windsurf", "hooks.json")
				}
				for _, dir := range []string{oldDir, staleDir} {
					if err := os.MkdirAll(dir, 0o755); err != nil {
						t.Fatal(err)
					}
				}
				for _, event := range []string{"pre_run_command", "pre_user_prompt"} {
					if err := os.Symlink(cacheTarget, filepath.Join(oldDir, event+".json")); err != nil {
						t.Fatal(err)
					}
				}
				additiveSafetyWrite(t, filepath.Join(oldDir, "handwritten.txt"), "handwritten old hook notes")
				stale := filepath.Join(staleDir, "stale.json")
				if err := os.Symlink(cacheTarget, stale); err != nil {
					t.Fatal(err)
				}
				provider := additiveSafetyProvider(t, hcc.TargetWindsurf, machine, "echo wanted", "")
				opts := []RunOption{WithMaterializationModes(config.MaterializationModes{Project: mode, Machine: mode})}
				seedNativeHookJSONLock(t, filepath.Dir(native))
				before := nativeSupportSnapshot(t, oldDir)
				stateBefore := nativeSupportPersistentSnapshot(t, repo, home)
				preview, err := Run(context.Background(), repo, []resolver.ResolvedArtifact{provider}, append(opts, WithDryRun())...)
				if err != nil || hasErrorDiagnostics(preview.Diags) {
					t.Fatalf("dry run: %v / %v", err, preview)
				}
				if !diag.HasCode(preview.Diags, diag.CodeMaterializeHookReviewPending) {
					t.Fatalf("dry-run diagnostics = %v, want %s", preview.Diags, diag.CodeMaterializeHookReviewPending)
				}
				base := repo
				if machine {
					base = home
				}
				nativeRel, err := filepath.Rel(base, native)
				if err != nil {
					t.Fatal(err)
				}
				wantFile := filepath.Join(evalPath(t, base), nativeRel)
				additions := 0
				for _, change := range preview.HookChanges {
					if change.Target == hcc.TargetWindsurf && change.File == wantFile && change.After != nil &&
						bytes.Contains(change.After, []byte(`"command":"echo wanted"`)) {
						additions++
					}
				}
				if additions != 1 {
					t.Fatalf("dry-run pending native additions = %d, want 1: %+v", additions, preview.HookChanges)
				}
				assertNativeSupportSnapshot(t, before, nativeSupportSnapshot(t, oldDir))
				assertPathAbsent(t, native)
				if _, err := os.Lstat(stale); err != nil {
					t.Fatalf("dry run touched stale control: %v", err)
				}
				assertNativeSupportSnapshot(t, stateBefore, nativeSupportPersistentSnapshot(t, repo, home))
				report, err := Run(context.Background(), repo, []resolver.ResolvedArtifact{provider}, opts...)
				if err != nil || hasErrorDiagnostics(report.Diags) {
					t.Fatalf("sync: %v / %v", err, report)
				}
				assertNativeSupportSnapshot(t, before, nativeSupportSnapshot(t, oldDir))
				if _, err := os.Lstat(stale); !os.IsNotExist(err) {
					t.Fatalf("stale cache link outside preserved dirs survived: %v", err)
				}
				if got := additiveSafetyCommands(t, native, "hooks", "pre_run_command"); !reflect.DeepEqual(got, []string{"echo wanted"}) {
					t.Fatalf("native commands = %v", got)
				}
				if data, err := os.ReadFile(native); err != nil || bytes.Contains(data, []byte("_managed_by")) {
					t.Fatalf("native hook marker/output error: %v / %s", err, data)
				}
				nativeBefore, nativeMode, nativeMtime := fileSnapshot(t, native)
				report, err = Run(context.Background(), repo, []resolver.ResolvedArtifact{provider}, opts...)
				if err != nil || hasErrorDiagnostics(report.Diags) {
					t.Fatalf("repeat sync: %v / %v", err, report)
				}
				if len(report.HookChanges) != 0 {
					t.Fatalf("repeat sync reported hook changes: %+v", report.HookChanges)
				}
				assertFileUnchanged(t, native, nativeBefore, nativeMode, nativeMtime)
				assertNativeSupportSnapshot(t, before, nativeSupportSnapshot(t, oldDir))
				if report, err := Run(context.Background(), repo, nil, opts...); err != nil || hasErrorDiagnostics(report.Diags) {
					t.Fatalf("deselect sync: %v / %v", err, report)
				}
				assertNativeSupportSnapshot(t, before, nativeSupportSnapshot(t, oldDir))
			})
		}
	}
}
