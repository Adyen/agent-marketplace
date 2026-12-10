package materialize

import (
	"bytes"
	"context"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func writeToleranceHookSource(t testing.TB) (string, string) {
	t.Helper()
	src := t.TempDir()
	hooksDir := filepath.Join(src, "hooks")
	definitionPath := filepath.Join(hooksDir, "hooks.json")
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(definitionPath, []byte(`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"./run.sh"}]}]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hooksDir, "run.sh"), []byte("#!/bin/sh\necho deploy\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return src, definitionPath
}

// toleranceHookFixture creates a source layout carrying one command hook
// (hooks/hooks.json plus its run.sh support script) and returns the resolved
// artifact selecting it for the given source layer and target. The source
// stands in for a local-directory registry, whose configured source identity
// is local:<path>.
func toleranceHookFixture(t *testing.T, source config.Source, target hcc.Target) (resolver.ResolvedArtifact, string) {
	t.Helper()
	src, definitionPath := writeToleranceHookSource(t)
	loaded, err := catalog.Load(src, "claude")
	if err != nil {
		t.Fatalf("Claude hook catalog: %v", err)
	}
	var entry catalog.Entry
	var hooks int
	for _, candidate := range loaded.Entries {
		if candidate.Kind == ir.KindHook {
			entry = candidate
			hooks++
		}
	}
	if hooks != 1 {
		t.Fatalf("Claude source hooks = %d, want one: %+v", hooks, loaded.Entries)
	}
	hook, ok := entry.Resource.(*ir.Hook)
	if !ok || hook.SourceDefinitionDigest() == "" || hook.Source.File != "hooks/hooks.json" {
		t.Fatalf("Claude source hook is not bound to its definition: %#v", entry.Resource)
	}
	entry.Name = "deploy"
	entry.Path = definitionPath
	return resolver.ResolvedArtifact{
		Entry:       entry,
		Source:      source,
		RegistryURL: src,
		CatalogKey:  src,
		V4Kind:      config.V4SourceDirectory,
		Harnesses:   []hcc.Target{target},
	}, src
}

// toleranceFingerprint computes the version-1 source-hook fingerprint the
// future native writer records: the pinned local-directory source identity,
// the installed name, target, scope, and the real source bytes on disk.
func toleranceFingerprint(t *testing.T, src, target, scope string) string {
	t.Helper()
	digest, err := HookSourceFingerprint(HookSourceFingerprintInput{
		SourceIdentity: "local:" + filepath.Clean(src),
		Name:           "deploy",
		Target:         target,
		Scope:          scope,
		SourceRoot:     src,
		DefinitionRel:  "hooks/hooks.json",
	})
	if err != nil {
		t.Fatalf("source fingerprint: %v", err)
	}
	return digest
}

// marketplaceHookFixture stages the source tree the index-only reconstructed
// resource seam leaves for a selected Marketplace hook (a copy of the exact
// resource directory holding hooks.json beside its support script) and
// returns the resolved artifact the Marketplace resolver hands materialize.
// The pin's original bundle path deliberately does not resolve under the
// staged root: only the staged layout may be fingerprinted.
func marketplaceHookFixture(t *testing.T, target hcc.Target, digest string) (resolver.ResolvedArtifact, string) {
	t.Helper()
	staged := t.TempDir()
	def := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"./run.sh"}]}]}}`
	bundle, err := hcc.IngestBundle(fstest.MapFS{
		"hooks/hooks.json": &fstest.MapFile{Data: []byte(def)},
	}, hcc.HarnessClaude)
	if err != nil {
		t.Fatalf("Claude hook ingest: %v", err)
	}
	if diag.HasErrors(bundle.Diagnostics) {
		t.Fatalf("Claude hook ingest diagnostics: %#v", bundle.Diagnostics)
	}
	var sourceHook *ir.Hook
	var hookCount int
	for _, resource := range bundle.Resources {
		if hook, ok := resource.(*ir.Hook); ok {
			sourceHook = hook
			hookCount++
		}
	}
	if hookCount != 1 || sourceHook == nil {
		t.Fatalf("Claude hook resources = %d, want one: %#v", hookCount, bundle.Resources)
	}
	if sourceHook.Name() != "PreToolUse-command" || sourceHook.Source.File != "hooks/hooks.json" || sourceHook.HookSource != "" || sourceHook.Event != "PreToolUse" || sourceHook.Matcher != "Bash" || sourceHook.Type != "command" || sourceHook.Command != "./run.sh" {
		t.Fatalf("Claude source hook = %#v", sourceHook)
	}
	canonical, err := artifact.FromIR(sourceHook)
	if err != nil {
		t.Fatalf("FromIR: %v", err)
	}
	archive, _, err := artifact.Encode(canonical)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	decodedArchive, _, err := artifact.Decode(bytes.NewReader(archive))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	resource, err := artifact.DecodeResource(decodedArchive.Manifest.Kind, decodedArchive.Payload)
	if err != nil {
		t.Fatalf("DecodeResource: %v", err)
	}
	hook, ok := resource.(*ir.Hook)
	if !ok || hook.SourceDefinitionDigest() != "" || hook.Name() != "PreToolUse-command" || hook.Source.File != "hooks/hooks.json" {
		t.Fatalf("decoded Marketplace hook = %#v", resource)
	}
	if err := os.WriteFile(filepath.Join(staged, "hooks.json"), []byte(def), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staged, "run.sh"), []byte("#!/bin/sh\necho deploy\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return resolver.ResolvedArtifact{
		Entry:                   catalog.Entry{Kind: ir.KindHook, Name: "deploy", Resource: hook, Path: filepath.Join(staged, "hooks.json")},
		Source:                  config.RepoCommitted,
		RegistryURL:             "https://marketplace.example",
		Harnesses:               []hcc.Target{target},
		IsMarketplace:           true,
		MarketplaceInstanceID:   "mp",
		MarketplaceRegistryID:   "src",
		MarketplaceResourceName: hook.Name(),
		MarketplaceDigest:       digest,
		MarketplaceAcquisition:  config.MarketplaceAcquisitionIndexOnly,
		InstalledName:           "deploy",
		StagedSourceDir:         staged,
	}, staged
}

// nativeSeed describes one target's documented PR #403-native hook output for
// the fixture hook. The shapes are hand-authored to what the catalog-driven
// native writer emits: target-native event names (Cursor's camelCase
// preToolUse, Windsurf's pre_run_command), translated matchers, and rewritten
// per-hook support command paths — every one byte-distinct from the old
// plugin fragment rule {"matcher":"Bash","hooks":[{"command":"./run.sh",...}]}.
type nativeSeed struct {
	event string
	rule  string
	doc   string
}

// nativeSeedFor returns the native document and seeded entry identity for
// (target, machineScope). Windsurf machine scope is exercised by the shared
// file test instead and is not listed here.
func nativeSeedFor(t *testing.T, target hcc.Target, machine bool) nativeSeed {
	t.Helper()
	switch target {
	case hcc.TargetClaude:
		rule := `{"hooks":[{"command":"$CLAUDE_PROJECT_DIR/.claude/am-hooks/deploy/run.sh","type":"command"}],"matcher":"Bash"}`
		return nativeSeed{event: "PreToolUse", rule: rule,
			doc: `{"hooks":{"PreToolUse":[` + rule + `]}}` + "\n"}
	case hcc.TargetCursor:
		rule := `{"command":".cursor/am-hooks/deploy/run.sh","event":"preToolUse","matcher":"Bash|Shell","type":"command"}`
		return nativeSeed{event: "preToolUse", rule: rule,
			doc: `{"version":1,"hooks":{"preToolUse":[` + rule + `]}}` + "\n"}
	case hcc.TargetFactory:
		rule := `{"hooks":[{"command":".factory/am-hooks/deploy/run.sh","type":"command"}],"matcher":"Bash"}`
		if machine {
			return nativeSeed{event: "PreToolUse", rule: rule,
				doc: `{"hooks":{"PreToolUse":[` + rule + `]}}` + "\n"}
		}
		return nativeSeed{event: "PreToolUse", rule: rule,
			doc: `{"PreToolUse":[` + rule + `]}` + "\n"}
	case hcc.TargetWindsurf:
		if machine {
			t.Fatal("windsurf machine scope is the shared-file case")
		}
		rule := `{"command":".devin/am-hooks/deploy/run.sh"}`
		return nativeSeed{event: "pre_run_command", rule: rule,
			doc: `{"hooks":{"pre_run_command":[` + rule + `]}}` + "\n"}
	}
	t.Fatalf("no native seed for %s", target)
	return nativeSeed{}
}

// seedNativeOwnedHook writes the target's documented native hook file and
// records clean ownership proof carrying the hook's source fingerprint and
// ownership resource identity — the exact evidence PR #403's writer leaves.
func seedNativeOwnedHook(t *testing.T, nativeRoot string, layout nativeHookLayout, seed nativeSeed, sourceDigest string) string {
	t.Helper()
	seedNativeProof(t, nativeRoot, layout, []byte(seed.doc),
		nativeHookProofEntry(t, seed.event, seed.rule, "deploy", sourceDigest))
	return seed.doc
}

// legacyHookFileFor returns the file legacy output would (re)create for the
// hook: hooks/hooks.json under the install root for Claude, Cursor, and
// Factory, and the marker-merged .windsurf/hooks.json for Windsurf's
// repository scope.
func legacyHookFileFor(target hcc.Target, machine bool, repoRoot, home string) string {
	if target == hcc.TargetWindsurf {
		if machine {
			return filepath.Join(home, ".codeium", "windsurf", "hooks.json")
		}
		return filepath.Join(repoRoot, ".windsurf", "hooks.json")
	}
	base := repoRoot
	if machine {
		base = home
	}
	return filepath.Join(base, "."+string(target), "hooks", "hooks.json")
}

// Semantically equal JSON with reordered keys classifies owned-clean on the
// canonical value, so a key-order rewrite of the proven native file changes
// nothing: the client recognizes the hook without rewriting either file.
// spec: hook-native-location-tolerance/native-entry-with-reordered-json-keys-still-satisfies
func TestNativeOwnedHookReorderedKeysStillSatisfies(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	home := t.TempDir()
	t.Setenv("HOME", home)
	repoRoot := t.TempDir()
	resolved, src := toleranceHookFixture(t, config.RepoCommitted, hcc.TargetCursor)

	nativeRoot, ok := nativeHookRootFor(hcc.TargetCursor, false, repoRoot, home)
	if !ok {
		t.Fatal("cursor native root missing")
	}
	layout, _ := nativeHookLayoutFor(hcc.TargetCursor, false)
	seed := nativeSeedFor(t, hcc.TargetCursor, false)
	seedNativeOwnedHook(t, nativeRoot, layout, seed,
		toleranceFingerprint(t, src, "cursor", HookScopeRepository))

	// Rewrite the native file with every key order flipped; bytes differ,
	// canonical values do not.
	reordered := `{"hooks":{"preToolUse":[{"type":"command","matcher":"Bash|Shell","event":"preToolUse","command":".cursor/am-hooks/deploy/run.sh"}]},"version":1}` + "\n"
	writeNativeFile(t, nativeRoot, layout, []byte(reordered))

	if _, err := runLegacyToleranceFixture(context.Background(), repoRoot, []resolver.ResolvedArtifact{resolved}); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if data, readErr := os.ReadFile(legacyHookFileFor(hcc.TargetCursor, false, repoRoot, home)); readErr == nil {
		t.Fatalf("legacy hook output recreated for a reordered native entry: %s", data)
	}
	nativeAfter, err := os.ReadFile(filepath.Join(nativeRoot, filepath.FromSlash(layout.rel)))
	if err != nil || string(nativeAfter) != reordered {
		t.Fatalf("native file rewritten: %v", err)
	}
}

// A hook that emits more than one native rule is proven only when EVERY
// recorded entry is still owned-clean. A recorded rule missing from the file,
// or one whose bytes drifted, is partial proof: the legacy write proceeds
// exactly as before and the native bytes are untouched.
// spec: hook-native-location-tolerance/mismatched-source-or-native-value-retains-legacy-behavior
func TestPartialNativeProofRetainsLegacyOutput(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	home := t.TempDir()
	t.Setenv("HOME", home)

	secondRule := `{"hooks":[{"command":".factory/am-hooks/deploy/audit.sh","type":"command"}],"matcher":"Write"}`
	cases := map[string]func(t *testing.T, nativeRoot string, layout nativeHookLayout, seed nativeSeed, digest string){
		// The writer recorded two rules for this hook; only one survives in
		// the file, so the proof is incomplete.
		"missing_recorded_rule": func(t *testing.T, nativeRoot string, layout nativeHookLayout, seed nativeSeed, digest string) {
			seedNativeProof(t, nativeRoot, layout, []byte(seed.doc),
				nativeHookProofEntry(t, seed.event, seed.rule, "deploy", digest),
				nativeHookProofEntry(t, "PostToolUse", secondRule, "deploy", digest))
		},
		// Both recorded rules exist but one's bytes changed, so it is no
		// longer the recorded identity — partial proof again.
		"drifted_recorded_rule": func(t *testing.T, nativeRoot string, layout nativeHookLayout, seed nativeSeed, digest string) {
			drifted := `{"hooks":[{"command":".factory/am-hooks/deploy/changed.sh","type":"command"}],"matcher":"Write"}`
			body := `{"PostToolUse":[` + drifted + `],"PreToolUse":[` + seed.rule + `]}` + "\n"
			seedNativeProof(t, nativeRoot, layout, []byte(body),
				nativeHookProofEntry(t, seed.event, seed.rule, "deploy", digest),
				nativeHookProofEntry(t, "PostToolUse", secondRule, "deploy", digest))
		},
	}
	for name, seedFn := range cases {
		t.Run(name, func(t *testing.T) {
			repoRoot := t.TempDir()
			resolved, src := toleranceHookFixture(t, config.RepoCommitted, hcc.TargetFactory)
			nativeRoot := filepath.Join(repoRoot, ".factory")
			layout, _ := nativeHookLayoutFor(hcc.TargetFactory, false)
			seed := nativeSeedFor(t, hcc.TargetFactory, false)
			seedFn(t, nativeRoot, layout, seed, toleranceFingerprint(t, src, "factory", HookScopeRepository))

			if _, err := runLegacyToleranceFixture(context.Background(), repoRoot, []resolver.ResolvedArtifact{resolved}); err != nil {
				t.Fatalf("sync: %v", err)
			}
			data, err := os.ReadFile(filepath.Join(nativeRoot, "hooks", "hooks.json"))
			if err != nil {
				t.Fatalf("partial proof suppressed legacy output: %v", err)
			}
			if !strings.Contains(string(data), "run.sh") {
				t.Fatalf("legacy output missing the hook under partial proof: %s", data)
			}
		})
	}
}

// A proven sibling does not leak ownership onto unproven hooks: the second
// hook is still written to the legacy file, and the handwritten native entry
// keeps its bytes.
// spec: hook-native-location-tolerance/native-owned-entry-prevents-duplicate-legacy-output
// spec: hook-native-location-tolerance/handwritten-hook-does-not-become-owned
func TestNativeOwnedHookKeepsUnprovenSiblings(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	repoRoot := t.TempDir()
	resolved, src := toleranceHookFixture(t, config.RepoCommitted, hcc.TargetFactory)
	// A second selected hook with NO native entry keeps legacy output.
	siblings, _ := sourceBackedHookFixtures(t, "claude", config.RepoCommitted, hcc.TargetFactory, "audit",
		[]byte(`{"hooks":{"PostToolUse":[{"matcher":"Read","hooks":[{"type":"command","command":"./audit.sh"}]}]}}`), nil)
	if len(siblings) != 1 {
		t.Fatalf("Claude sibling hooks = %d, want one", len(siblings))
	}
	sibling := siblings[0]

	nativeRoot := filepath.Join(repoRoot, ".factory")
	layout, _ := nativeHookLayoutFor(hcc.TargetFactory, false)
	seed := nativeSeedFor(t, hcc.TargetFactory, false)
	// The native file also carries a handwritten rule for another event.
	handwritten := `{"hooks":[{"command":"./hand.sh","type":"command"}],"matcher":"Write"}`
	body := `{"PreToolUse":[` + seed.rule + `],"SessionStart":[` + handwritten + `]}` + "\n"
	seedNativeProof(t, nativeRoot, layout, []byte(body),
		nativeHookProofEntry(t, seed.event, seed.rule, "deploy",
			toleranceFingerprint(t, src, "factory", HookScopeRepository)))

	if _, err := runLegacyToleranceFixture(context.Background(), repoRoot, []resolver.ResolvedArtifact{resolved, sibling}); err != nil {
		t.Fatalf("sync: %v", err)
	}
	legacyFile := filepath.Join(nativeRoot, "hooks", "hooks.json")
	data, err := os.ReadFile(legacyFile)
	if err != nil {
		t.Fatalf("legacy file must still carry the unproven sibling hook: %v", err)
	}
	content := string(data)
	if !strings.Contains(content, "audit.sh") {
		t.Fatalf("unproven hook missing from legacy output: %s", content)
	}
	if strings.Contains(content, "run.sh") {
		t.Fatalf("proven hook re-emitted into legacy output: %s", content)
	}
	nativeAfter, err := os.ReadFile(filepath.Join(nativeRoot, "hooks.json"))
	if err != nil || string(nativeAfter) != body {
		t.Fatalf("native file changed: %v", err)
	}
}

// A malformed native file fails closed for that target before any legacy
// mutation: the legacy file keeps its bytes and a stable coded diagnostic
// names the refusal.
// spec: hook-native-location-tolerance/malformed-native-file-leaves-both-locations-unchanged
// spec: hook-native-location-tolerance/read-only-check-cannot-mutate-ownership-state
func TestMalformedNativeHookFilePreservesBothLocations(t *testing.T) {
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("HOME", t.TempDir())
	repoRoot := t.TempDir()
	resolved, _ := toleranceHookFixture(t, config.RepoCommitted, hcc.TargetFactory)

	nativeRoot := filepath.Join(repoRoot, ".factory")
	if err := os.MkdirAll(nativeRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	malformed := []byte(`{"PreToolUse":"not-an-array"}`)
	nativePath := filepath.Join(nativeRoot, "hooks.json")
	if err := os.WriteFile(nativePath, malformed, 0o644); err != nil {
		t.Fatal(err)
	}
	legacyDir := filepath.Join(nativeRoot, "hooks")
	if err := os.MkdirAll(legacyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	legacyBefore := []byte(`{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"./old.sh"}],"_managed_by":"agent-marketplace"}]}` + "\n")
	legacyPath := filepath.Join(legacyDir, "hooks.json")
	if err := os.WriteFile(legacyPath, legacyBefore, 0o644); err != nil {
		t.Fatal(err)
	}

	report, err := Run(context.Background(), repoRoot, []resolver.ResolvedArtifact{resolved})
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if !diag.HasCode(report.Diags, diag.CodeHookNativeToleranceRefused) {
		t.Fatalf("missing %s diagnostic: %#v", diag.CodeHookNativeToleranceRefused, report.Diags)
	}
	if data, readErr := os.ReadFile(nativePath); readErr != nil || string(data) != string(malformed) {
		t.Fatalf("native file changed")
	}
	if data, readErr := os.ReadFile(legacyPath); readErr != nil || string(data) != string(legacyBefore) {
		t.Fatalf("legacy file changed under malformed native input: %v", data)
	}

	// The same refusal must surface under the read-only check without any
	// writes at all: no native file, no legacy file, no ownership-state file.
	stateBeforeCheck := nativeSupportSnapshot(t, stateHome)
	dryReport, err := Run(context.Background(), repoRoot, []resolver.ResolvedArtifact{resolved}, WithDryRun())
	if err != nil {
		t.Fatalf("sync --check: %v", err)
	}
	if !diag.HasCode(dryReport.Diags, diag.CodeHookNativeToleranceRefused) {
		t.Fatalf("check missing %s diagnostic: %#v", diag.CodeHookNativeToleranceRefused, dryReport.Diags)
	}
	if data, readErr := os.ReadFile(legacyPath); readErr != nil || string(data) != string(legacyBefore) {
		t.Fatalf("legacy file changed under --check")
	}
	if data, readErr := os.ReadFile(nativePath); readErr != nil || string(data) != string(malformed) {
		t.Fatalf("native file changed under --check")
	}
	assertNativeSupportSnapshot(t, stateBeforeCheck, nativeSupportSnapshot(t, stateHome))
	lockDir := filepath.Join(stateHome, "agent-marketplace", "locks")
	var stateFiles int
	if walkErr := filepath.Walk(stateHome, func(name string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(lockDir, name)
		if relErr == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !info.IsDir() {
			stateFiles++
		}
		return nil
	}); walkErr != nil {
		t.Fatal(walkErr)
	}
	if stateFiles != 0 {
		t.Fatalf("sync --check wrote %d ownership-state files", stateFiles)
	}
}

// A malformed native file blocks only its own (target, scope): another
// selected target still reconciles normally.
// spec: hook-native-location-tolerance/malformed-native-file-leaves-both-locations-unchanged
func TestMalformedNativeHookFileDoesNotBlockOtherTargets(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	repoRoot := t.TempDir()
	resolved, _ := toleranceHookFixture(t, config.RepoCommitted, hcc.TargetFactory)
	resolved.Harnesses = []hcc.Target{hcc.TargetFactory, hcc.TargetCursor}

	factoryRoot := filepath.Join(repoRoot, ".factory")
	if err := os.MkdirAll(factoryRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(factoryRoot, "hooks.json"), []byte(`{"PreToolUse":"not-an-array"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	report, err := runLegacyToleranceFixture(context.Background(), repoRoot, []resolver.ResolvedArtifact{resolved})
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if !diag.HasCode(report.Diags, diag.CodeHookNativeToleranceRefused) {
		t.Fatalf("missing %s diagnostic: %#v", diag.CodeHookNativeToleranceRefused, report.Diags)
	}
	if len(report.BlockedResources) != 1 || report.BlockedResources[0].Name != "deploy" || report.BlockedResources[0].Target != hcc.TargetFactory {
		t.Fatalf("blocked resources = %#v, want only the factory hook", report.BlockedResources)
	}
	// Cursor has no native file: its legacy output proceeds unaffected.
	data, err := os.ReadFile(filepath.Join(repoRoot, ".cursor", "hooks", "hooks.json"))
	if err != nil || !strings.Contains(string(data), "run.sh") {
		t.Fatalf("independent target did not reconcile: %v %q", err, data)
	}
}

// Windsurf's machine-scope native file IS the legacy file
// (~/.codeium/windsurf/hooks.json): a proven native entry suppresses the
// marked duplicate while the handwritten sibling keeps its exact bytes and
// order inside the same document.
// spec: hook-native-location-tolerance/windsurf-machine-hooks-share-one-file
func TestWindsurfMachineSharedFileKeepsSiblings(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	home := t.TempDir()
	t.Setenv("HOME", home)
	repoRoot := t.TempDir()
	resolved, src := toleranceHookFixture(t, config.UserPersonal, hcc.TargetWindsurf)

	// The shared file carries the proven rule under the Windsurf-native
	// pre_run_command event plus a handwritten sibling elsewhere.
	sharedDir := filepath.Join(home, ".codeium", "windsurf")
	provenRule := `{"command":".codeium/windsurf/am-hooks/deploy/run.sh"}`
	handwritten := `{"command":"./hand.sh","show_output":true}`
	sharedBody := []byte(`{"hooks":{"post_cascade_response":[` + handwritten + `],"pre_run_command":[` + provenRule + `]}}` + "\n")
	layout, _ := nativeHookLayoutFor(hcc.TargetWindsurf, true)
	seedNativeProof(t, sharedDir, layout, sharedBody,
		nativeHookProofEntry(t, "pre_run_command", provenRule, "deploy",
			toleranceFingerprint(t, src, "windsurf", HookScopeMachine)))

	if _, err := runLegacyToleranceFixture(context.Background(), repoRoot, []resolver.ResolvedArtifact{resolved}); err != nil {
		t.Fatalf("sync: %v", err)
	}
	sharedPath := filepath.Join(sharedDir, "hooks.json")
	after, err := os.ReadFile(sharedPath)
	if err != nil {
		t.Fatalf("shared file: %v", err)
	}
	// No marked duplicate of the proven rule may be added, and the
	// handwritten sibling keeps its bytes — ideally the whole file is
	// byte-identical because nothing had to change.
	if string(after) != string(sharedBody) {
		t.Fatalf("shared file changed:\nbefore: %s\nafter:  %s", sharedBody, after)
	}
}
