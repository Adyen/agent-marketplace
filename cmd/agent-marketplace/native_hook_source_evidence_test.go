package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/materialize"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cliSharedHookCommand is the literal hook command both selected hook
// resources run.
const cliSharedHookCommand = "echo shared-proof"

// cliHookNames are the two resource names a hooks.json carrying two identical
// PreToolUse command rules generates (<event>-<type>, then -2).
var cliHookNames = []string{"PreToolUse-command", "PreToolUse-command-2"}

// cliNativeDoc is one (target, scope) native file shape for the CLI matrix:
// the target's documented file, its owning root, and the recorded event.
type cliNativeDoc struct {
	target       string
	machineScope bool
	// rootDir is the ownership/native root relative to the scope base.
	rootDir string
	rel     string
	event   string
	rule    string
	doc     string
}

func cliNativeDocs() []cliNativeDoc {
	claudeRule := `{"hooks":[{"command":"` + cliSharedHookCommand + `","type":"command"}],"matcher":"Bash"}`
	cursorRule := `{"command":"` + cliSharedHookCommand + `","matcher":"^Shell$","type":"command"}`
	factoryRule := `{"hooks":[{"command":"` + cliSharedHookCommand + `","type":"command"}],"matcher":"Execute"}`
	windsurfRule := `{"command":"` + cliSharedHookCommand + `"}`
	return []cliNativeDoc{
		{target: "claude", machineScope: false, rootDir: ".claude", rel: "settings.json", event: "PreToolUse", rule: claudeRule,
			doc: `{"hooks":{"PreToolUse":[` + claudeRule + `]}}` + "\n"},
		{target: "claude", machineScope: true, rootDir: ".claude", rel: "settings.json", event: "PreToolUse", rule: claudeRule,
			doc: `{"hooks":{"PreToolUse":[` + claudeRule + `]}}` + "\n"},
		{target: "cursor", machineScope: false, rootDir: ".cursor", rel: "hooks.json", event: "preToolUse", rule: cursorRule,
			doc: `{"version":1,"hooks":{"preToolUse":[` + cursorRule + `]}}` + "\n"},
		{target: "cursor", machineScope: true, rootDir: ".cursor", rel: "hooks.json", event: "preToolUse", rule: cursorRule,
			doc: `{"version":1,"hooks":{"preToolUse":[` + cursorRule + `]}}` + "\n"},
		{target: "factory", machineScope: false, rootDir: ".factory", rel: "hooks.json", event: "PreToolUse", rule: factoryRule,
			doc: `{"PreToolUse":[` + factoryRule + `]}` + "\n"},
		{target: "factory", machineScope: true, rootDir: ".factory", rel: "settings.local.json", event: "PreToolUse", rule: factoryRule,
			doc: `{"hooks":{"PreToolUse":[` + factoryRule + `]}}` + "\n"},
		{target: "windsurf", machineScope: false, rootDir: ".", rel: ".devin/hooks.json", event: "pre_run_command", rule: windsurfRule,
			doc: `{"hooks":{"pre_run_command":[` + windsurfRule + `]}}` + "\n"},
		// Windsurf machine scope is the shared file itself; keep a handwritten
		// sibling rule to prove it survives.
		{target: "windsurf", machineScope: true, rootDir: filepath.Join(".codeium", "windsurf"), rel: "hooks.json", event: "pre_run_command", rule: windsurfRule,
			doc: `{"hooks":{"post_cascade_response":[{"command":"./hand.sh","show_output":true}],"pre_run_command":[` + windsurfRule + `]}}` + "\n"},
	}
}

// cliLegacyHookPath is where legacy output for (target, scope) would be
// written; for Windsurf machine scope it is the shared file itself.
func cliLegacyHookPath(d cliNativeDoc, repoRoot, home string) string {
	if d.target == "windsurf" {
		if d.machineScope {
			return filepath.Join(home, ".codeium", "windsurf", "hooks.json")
		}
		return filepath.Join(repoRoot, ".windsurf", "hooks.json")
	}
	base := repoRoot
	if d.machineScope {
		base = home
	}
	return filepath.Join(base, "."+d.target, "hooks", "hooks.json")
}

// cliFingerprint computes the version-1 source fingerprint for one of the
// generated hook names under (target, scope).
func cliFingerprint(t *testing.T, origin, working, name, target string, machineScope bool) string {
	t.Helper()
	scope := materialize.HookScopeRepository
	if machineScope {
		scope = materialize.HookScopeMachine
	}
	fp, err := materialize.HookSourceFingerprint(materialize.HookSourceFingerprintInput{
		SourceIdentity: "git:" + config.NormalizeGitURL(origin) + "@main:",
		Name:           name,
		Target:         target,
		Scope:          scope,
		SourceRoot:     working,
		DefinitionRel:  "hooks/hooks.json",
	})
	if err != nil {
		t.Fatalf("source fingerprint %s: %v", name, err)
	}
	return fp
}

// seedSourceEvidenceWire injects one raw {"resource","source_digest"} tuple
// into an existing valid scalar ownership record via plain encoding/json on
// the decoded document, so this file never references the typed evidence API.
func seedSourceEvidenceWire(t *testing.T, statePath, resource, digest string) {
	t.Helper()
	data, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var rec map[string]any
	if err := json.Unmarshal(data, &rec); err != nil {
		t.Fatal(err)
	}
	files, _ := rec["files"].(map[string]any)
	if len(files) != 1 {
		t.Fatalf("record has %d files, want 1", len(files))
	}
	for _, fs := range files {
		entries, _ := fs.(map[string]any)["entries"].([]any)
		if len(entries) != 1 {
			t.Fatalf("record has %d entries, want 1", len(entries))
		}
		entry, _ := entries[0].(map[string]any)
		entry["source_evidence"] = []any{map[string]any{"resource": resource, "source_digest": digest}}
	}
	out, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, out, 0o600); err != nil {
		t.Fatal(err)
	}
}

func statSnapshot(t *testing.T, path string) (data []byte, info os.FileInfo) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return b, fi
}

func assertStatUnchanged(t *testing.T, phase, path string, before []byte, info os.FileInfo) {
	t.Helper()
	data, after := statSnapshot(t, path)
	if !bytes.Equal(data, before) || after.Mode() != info.Mode() || !after.ModTime().Equal(info.ModTime()) || !os.SameFile(after, info) {
		t.Fatalf("%s changed %s (bytes, mode, mtime, or file identity)", phase, path)
	}
}

// Two selected hook resources that share one canonical native handler are
// both satisfied when ownership records valid evidence for each — under sync,
// sync --locked, and sync --check, for every tolerance target in both scopes.
// No legacy output appears; native, state, config, and lock files keep their
// bytes, mode, and mtime.
// spec: hook-native-location-tolerance/several-selected-sources-share-one-clean-native-entry
// spec: hook-native-location-tolerance/read-only-shared-proof-checks-leave-state-untouched
func TestSyncToleratesSharedNativeHookSources(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	for _, d := range cliNativeDocs() {
		t.Run(fmt.Sprintf("%s_machine=%v", d.target, d.machineScope), func(t *testing.T) {
			homeDir := t.TempDir()
			t.Setenv("HOME", homeDir)
			t.Setenv("XDG_STATE_HOME", filepath.Join(homeDir, "state"))
			t.Setenv("XDG_CACHE_HOME", filepath.Join(homeDir, "cache"))

			repoRoot := filepath.Join(t.TempDir(), "repo")
			if err := os.MkdirAll(repoRoot, 0o755); err != nil {
				t.Fatal(err)
			}
			fps := cliSharedHookFingerprints(t, repoRoot, homeDir, d)

			base := repoRoot
			if d.machineScope {
				base = homeDir
			}
			nativeRoot := filepath.Join(base, d.rootDir)
			entry := nativeHookProofEntry(t, d.event, d.rule, cliHookNames[0], fps[cliHookNames[0]])
			seedNativeHookProof(t, nativeRoot, d.rel, d.doc, entry)
			store, err := ownership.Open(nativeRoot)
			if err != nil {
				t.Fatal(err)
			}
			statePath := store.StateFile()
			seedSourceEvidenceWire(t, statePath, cliHookNames[1], fps[cliHookNames[1]])

			nativePath := filepath.Join(nativeRoot, filepath.FromSlash(d.rel))
			legacyPath := cliLegacyHookPath(d, repoRoot, homeDir)
			configPath := filepath.Join(repoRoot, ".agents", "config.yaml")
			lockPath := filepath.Join(repoRoot, ".agents", "lock.yaml")
			if d.machineScope {
				configPath = filepath.Join(homeDir, ".agents", "config.yaml")
				lockPath = filepath.Join(homeDir, ".agents", "lock.yaml")
			}

			nativeBefore, nativeInfo := statSnapshot(t, nativePath)
			stateBefore, stateInfo := statSnapshot(t, statePath)
			lockBefore, lockInfo := statSnapshot(t, lockPath)
			configBefore, configInfo := statSnapshot(t, configPath)

			checkAll := func(phase string) {
				t.Helper()
				if d.target == "windsurf" && d.machineScope {
					// The shared file must keep its seeded bytes exactly.
					assertStatUnchanged(t, phase+" shared file", nativePath, nativeBefore, nativeInfo)
				} else if data, readErr := os.ReadFile(legacyPath); readErr == nil {
					t.Fatalf("%s recreated legacy hook output: %s", phase, data)
				}
				assertStatUnchanged(t, phase+" native", nativePath, nativeBefore, nativeInfo)
				assertStatUnchanged(t, phase+" state", statePath, stateBefore, stateInfo)
				assertStatUnchanged(t, phase+" lock", lockPath, lockBefore, lockInfo)
				assertStatUnchanged(t, phase+" config", configPath, configBefore, configInfo)
			}

			out, err := executeCommand("sync")
			if err != nil {
				t.Fatalf("sync: %v\n%s", err, out)
			}
			t.Logf("sync output:\n%s", out)
			if strings.Contains(out, "out of sync") || strings.Contains(out, "error") {
				t.Fatalf("sync output indicates pending or error work:\n%s", out)
			}
			checkAll("sync")

			out, err = executeCommand("sync", "--locked")
			if err != nil {
				t.Fatalf("sync --locked: %v\n%s", err, out)
			}
			t.Logf("sync --locked output:\n%s", out)
			if strings.Contains(out, "error") {
				t.Fatalf("sync --locked output indicates an error:\n%s", out)
			}
			checkAll("sync --locked")

			out, err = executeCommand("sync", "--check")
			if err != nil {
				t.Fatalf("sync --check: %v\n%s", err, out)
			}
			t.Logf("sync --check output:\n%s", out)
			if strings.Contains(out, "out of sync") || strings.Contains(out, "error") {
				t.Fatalf("sync --check reports pending writes:\n%s", out)
			}
			checkAll("sync --check")
		})
	}
}

// cliSharedHookFingerprints runs the registry/lock/list half of the fixture
// and returns each generated hook name's fingerprint for (target, scope).
func cliSharedHookFingerprints(t *testing.T, repoRoot, home string, d cliNativeDoc) map[string]string {
	t.Helper()
	origin, working := createBareRepoWithWorkingClone(t, "hooks.git")
	writeFile(t, filepath.Join(working, ".claude-plugin", "plugin.json"), `{"name":"container","version":"1.0.0"}`)
	rule := `{"matcher":"Bash","hooks":[{"type":"command","command":"` + cliSharedHookCommand + `"}]}`
	writeFile(t, filepath.Join(working, "hooks", "hooks.json"),
		`{"hooks":{"PreToolUse":[`+rule+`,`+rule+`]}}`)
	commitAndPushAll(t, working, "Add shared hooks")

	configPath := filepath.Join(repoRoot, ".agents", "config.yaml")
	lockArgs := []string{"lock"}
	if d.machineScope {
		configPath = filepath.Join(home, ".agents", "config.yaml")
		lockArgs = []string{"lock", "--scope", "user"}
	}
	writeConfig(t, configPath, "apiVersion: agent-marketplace/v4\nharnesses: ["+d.target+"]\nsources:\n  hooks:\n    git: file://"+origin+"\n    ref: main\n    source_harness: claude\nresources:\n  hooks: {all: true}\n")
	withWorkingDir(t, repoRoot)

	if output, err := executeCommand(lockArgs...); err != nil {
		t.Fatalf("lock: %v\n%s", err, output)
	}
	output, err := executeCommand("list", "--kind", "hook")
	if err != nil {
		t.Fatalf("list hooks: %v\n%s", err, output)
	}
	_, rows := parseTable(t, output)
	found := map[string]bool{}
	for _, row := range rows {
		fields := strings.Split(row, "|")
		if len(fields) > 2 && fields[1] == "hook" {
			found[strings.TrimSpace(fields[2])] = true
		}
	}
	fps := map[string]string{}
	for _, name := range cliHookNames {
		if !found[name] {
			t.Fatalf("expected generated hook names %v, got:\n%s", cliHookNames, output)
		}
		fps[name] = cliFingerprint(t, origin, working, name, d.target, d.machineScope)
	}
	if fps[cliHookNames[0]] == fps[cliHookNames[1]] {
		t.Fatalf("installed names must differ, so the fingerprints must differ: %q", fps[cliHookNames[0]])
	}
	return fps
}
