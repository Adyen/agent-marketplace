package materialize

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func geminiMarkedFlatEntry(command, matcher string) string {
	entry := `{ "_managed_by" : "agent-marketplace", "type" : "command", "command" : ` + nativeHookJSONJSONString(command)
	if matcher != "" {
		entry += `, "matcher" : ` + nativeHookJSONJSONString(matcher)
	}
	return entry + " }"
}

func geminiMarkedTransitionDocument(beforeToolEntry string) []byte {
	return []byte(`{
  /* keep handwritten settings and order */
  "unrelated" : { "keep" : "d75-setting" },
  "hooks" : {
    // handwritten native group stays first
    "AfterTool" : [
      { "matcher" : "^manual$", "hooks" : [ { "type" : "command", "command" : "echo d75-manual" } ] }
    ],
    "BeforeAgent" : [
      ` + geminiMarkedFlatEntry("echo d75-historical-prompt", "") + `
    ],
    "BeforeTool" : [
      ` + beforeToolEntry + `
    ]
  }
}
`)
}

func evalPath(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		t.Fatalf("resolve %s: %v", path, err)
	}
	return filepath.Join(resolved, filepath.Base(path))
}

func writeGeminiMarkedSettings(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
}

func geminiMarkedTransitionHookChanges(changes []HookChange, file string) (removals, additions []HookChange) {
	for _, change := range changes {
		if change.File != file || change.Target != hcc.TargetGemini {
			continue
		}
		if change.After == nil {
			removals = append(removals, change)
		} else {
			additions = append(additions, change)
		}
	}
	return removals, additions
}

func seedGeminiMarkedBaseline(t *testing.T, repo, home string) {
	t.Helper()
	seedNativeHookJSONLock(t, filepath.Join(repo, ".gemini"))
	seedNativeHookJSONLock(t, filepath.Join(home, ".gemini"))
	sentinel := filepath.Join(home, "state", "agent-marketplace", "d75-unrelated-sentinel")
	if err := os.WriteFile(sentinel, []byte("d75-sentinel"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func geminiMarkedSelectedGroup(command string) string {
	return `{"hooks":[{"command":` + nativeHookJSONJSONString(command) + `,"type":"command"}],"matcher":"^run_shell_command$"}`
}

// spec: hook-resources/marked-gemini-flat-hooks-transition-at-both-scopes
func TestGeminiLegacyMarkedFlatHooksTransitionRecognizesFullLegacyShape(t *testing.T) {
	repo, _, _ := nativeHookJSONTestEnvironment(t)
	entries := []string{
		`{ "_managed_by" : "agent-marketplace", "type" : "command", "command" : "echo d75-empty-matcher", "matcher" : "" }`,
		`{ "_managed_by" : "agent-marketplace", "type" : "command", "command" : "echo d75-escaped", "matcher" : "^a\"b$" }`,
		`{ "_managed_by" : "agent-marketplace", "type" : "command", "command" : "echo d75-zero-timeout", "timeout" : 0 }`,
		`{ "_managed_by" : "agent-marketplace", "type" : "command", "command" : "echo d75-timeout", "timeout" : 600, "matcher" : "Bash" }`,
	}
	nativeFile := filepath.Join(repo, ".gemini", "settings.json")
	writeGeminiMarkedSettings(t, nativeFile, geminiMarkedTransitionDocument(strings.Join(entries, ",\n      ")))
	hook := additiveSafetyProvider(t, hcc.TargetGemini, false, "echo d75-selected", "")
	report, err := Run(context.Background(), repo, []resolver.ResolvedArtifact{hook}, WithMaterializationModes(config.MaterializationModes{Project: config.MaterializationModeFile}))
	if err != nil || diag.HasErrors(report.Diags) {
		t.Fatalf("transition Run: %v / %v", err, report.Diags)
	}
	data, err := os.ReadFile(nativeFile)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("_managed_by")) || bytes.Contains(data, []byte("d75-empty-matcher")) || bytes.Contains(data, []byte("d75-escaped")) || bytes.Contains(data, []byte("d75-timeout")) || bytes.Contains(data, []byte(`"BeforeAgent"`)) {
		t.Fatalf("recognized legacy shapes were not all transitioned: %s", data)
	}
	if bytes.Count(data, []byte("echo d75-selected")) != 1 {
		t.Fatalf("selected command count = %d: %s", bytes.Count(data, []byte("echo d75-selected")), data)
	}
	removals, _ := geminiMarkedTransitionHookChanges(report.HookChanges, evalPath(t, nativeFile))
	if len(removals) != 5 {
		t.Fatalf("review removals = %+v, want the four BeforeTool entries plus the BeforeAgent entry", removals)
	}
}

// spec: hook-resources/unmarked-gemini-flat-hooks-are-refused-without-adoption
func TestGeminiMarkedNativeGroupKeepsHandwrittenSemantics(t *testing.T) {
	repo, home, _ := nativeHookJSONTestEnvironment(t)
	markedGroup := `{ "_managed_by" : "agent-marketplace", "matcher" : "^manual$", "hooks" : [ { "type" : "command", "command" : "echo d75-grouped" } ] }`
	seed := geminiMarkedTransitionDocument(geminiMarkedFlatEntry("echo d75-historical-tool", "Bash"))
	seed = bytes.Replace(seed, []byte(`"AfterTool" : [
      { "matcher" : "^manual$", "hooks" : [ { "type" : "command", "command" : "echo d75-manual" } ] }
    ]`), []byte(`"AfterTool" : [
      `+markedGroup+`
    ]`), 1)
	nativeFile := filepath.Join(repo, ".gemini", "settings.json")
	writeGeminiMarkedSettings(t, nativeFile, seed)
	seedGeminiMarkedBaseline(t, repo, home)
	hook := additiveSafetyProvider(t, hcc.TargetGemini, false, "echo d75-selected", "")
	report, err := Run(context.Background(), repo, []resolver.ResolvedArtifact{hook}, WithMaterializationModes(config.MaterializationModes{Project: config.MaterializationModeFile}))
	if err != nil || diag.HasErrors(report.Diags) {
		t.Fatalf("Run: %v / %v", err, report.Diags)
	}
	data, err := os.ReadFile(nativeFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(markedGroup)) || !bytes.Contains(data, []byte("echo d75-selected")) || bytes.Count(data, []byte("_managed_by")) != 1 {
		t.Fatalf("marked handwritten native group was not preserved exactly once: %s", data)
	}
	store := nativeHookMetadataStore(t, filepath.Join(repo, ".gemini"))
	proof := nativeHookMetadataProof(t, store, "settings.json")
	for _, id := range proof.OwnedIDs() {
		if id.Kind == ownership.KindHook && id.Container == "AfterTool" {
			t.Fatalf("marked handwritten native group was adopted: %+v", id)
		}
	}
}

func geminiMarkedTransitionWork(t *testing.T, repo string, incomplete bool) (outputKey, *ownedJSONAggregateWork) {
	t.Helper()
	key := outputKey{target: hcc.TargetGemini}
	_, file, err := nativeHookJSONLayout(key, repo)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := ownedJSONHookEntries(file.rel, map[string][]json.RawMessage{
		"BeforeTool": {json.RawMessage(geminiMarkedSelectedGroup("echo d75-selected"))},
	}, "selected")
	if err != nil {
		t.Fatal(err)
	}
	for i := range entries {
		entries[i].sourceDigest = "sha256:" + strings.Repeat("b", 64)
	}
	work := &ownedJSONAggregateWork{}
	for _, entry := range entries {
		work.add(entry)
	}
	if incomplete {
		work.markIncomplete(file.rel)
	}
	return key, work
}

// spec: hook-resources/gemini-legacy-preview-and-failed-preparation-preserve-bytes
func TestGeminiLegacyMarkedFlatIncompletePreservesLegacy(t *testing.T) {
	repo, home, _ := nativeHookJSONTestEnvironment(t)
	seed := geminiMarkedTransitionDocument(geminiMarkedFlatEntry("echo d75-historical-tool", "Bash"))
	nativeFile := filepath.Join(repo, ".gemini", "settings.json")
	writeGeminiMarkedSettings(t, nativeFile, seed)
	seedGeminiMarkedBaseline(t, repo, home)
	before, mode, mtime := fileSnapshot(t, nativeFile)
	stateBefore := nativeSupportPersistentSnapshot(t, repo, home)
	key, work := geminiMarkedTransitionWork(t, repo, true)
	report := reconcileNativeHookJSON(context.Background(), nativeHookJSONReport(), key, repo, work, nativeHookReconcileOptionsFor(nil), false)
	if !diag.HasErrors(report.Diags) {
		t.Fatalf("incomplete reconciliation was not refused: %+v", report.Diags)
	}
	assertFileUnchanged(t, nativeFile, before, mode, mtime)
	assertNativeSupportSnapshot(t, stateBefore, nativeSupportPersistentSnapshot(t, repo, home))
	if len(report.HookChanges) != 0 {
		t.Fatalf("incomplete reconciliation reported hook changes: %+v", report.HookChanges)
	}
}
