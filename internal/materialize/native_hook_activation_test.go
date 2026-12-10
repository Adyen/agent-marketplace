package materialize

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/jsonc"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func nativeHookActivationSupportPath(t *testing.T, resolved resolver.ResolvedArtifact, target hcc.Target, machine bool, root string) (hookSupportPlan, string) {
	t.Helper()
	plans, conflicts := prepareHookSupport([]skillTarget{{skill: resolved, target: target, machineScope: machine}})
	plan := plans[0]
	if plan.err != nil || len(conflicts) != 0 || len(plan.artifacts) == 0 {
		t.Fatalf("prepareHookSupport error=%v plan=%+v conflicts=%+v", plan.err, plan, conflicts)
	}
	return plan, filepath.Join(root, filepath.FromSlash(plan.artifacts[0].Path))
}

// spec: hook-native-location-tolerance/satisfaction-proof-matches-every-contributor-exactly
func TestNativeHookActivationInstalledAliasIsReaderProofIdentity(t *testing.T) {
	repo, _, _ := nativeHookJSONTestEnvironment(t)
	resolved, _ := marketplaceHookFixture(t, hcc.TargetFactory, "sha256:abababababababababababababababababababababababababababababababab")
	resolved.Name = "selected-entry"
	resolved.InstalledName = "installed-alias"
	canonicalName := resolved.Resource.Name()
	if resolved.Name == resolved.InstalledName || resolved.InstalledName == canonicalName || resolved.Name == canonicalName {
		t.Fatalf("fixture identities are not distinct: entry=%q installed=%q canonical=%q", resolved.Name, resolved.InstalledName, canonicalName)
	}
	plans, conflicts := prepareHookSupport([]skillTarget{{skill: resolved, target: hcc.TargetFactory}})
	if len(conflicts) != 0 || plans[0].err != nil || plans[0].sourceDigest == "" {
		t.Fatalf("prepareHookSupport = %+v / %v", plans, conflicts)
	}
	report, err := Run(context.Background(), repo, []resolver.ResolvedArtifact{resolved})
	if err != nil || diag.HasErrors(report.Diags) {
		t.Fatalf("Run: %v / %v", err, report)
	}
	if resolved.Resource.Name() != canonicalName {
		t.Fatalf("Run mutated canonical resource name: %q, want %q", resolved.Resource.Name(), canonicalName)
	}
	nativePath := filepath.Join(repo, ".factory", "hooks.json")
	if got := additiveSafetyCommands(t, nativePath, "", "PreToolUse"); !reflect.DeepEqual(got, []string{"./run.sh"}) {
		t.Fatalf("native commands = %v", got)
	}
	store := nativeHookMetadataStore(t, filepath.Join(repo, ".factory"))
	proof := nativeHookMetadataProof(t, store, "hooks.json")
	if proof.OwnedCount() != 1 || len(proof.OwnedIDs()) != 1 || len(proof.HookSatisfactions()) != 0 {
		t.Fatalf("native alias proof = owned %v, satisfactions %+v", proof.OwnedIDs(), proof.HookSatisfactions())
	}
	entry, ok := proof.Entry(proof.OwnedIDs()[0])
	if !ok || entry.Resource != resolved.InstalledName || entry.SourceDigest != plans[0].sourceDigest {
		t.Fatalf("proof entry = %+v, want resource %q and captured digest %q", entry, resolved.InstalledName, plans[0].sourceDigest)
	}
	key := outputKey{target: hcc.TargetFactory}
	inspection := nativeHookInspectionFor(map[outputKey]*nativeHookInspection{}, key, repo)
	fragment, err := frozenLegacyToleranceFragment(hcc.TargetFactory, resolved.Resource.(*ir.Hook))
	if err != nil {
		t.Fatal(err)
	}
	remaining, err := suppressNativeSatisfiedHookRules(resolved, key, filepath.Join(repo, ".factory"), inspection, []artifact.Artifact{fragment})
	if err != nil || len(remaining) != 0 {
		t.Fatalf("reader did not consume installed-alias proof: remaining=%d err=%v", len(remaining), err)
	}
	assertPathAbsent(t, legacyHookFileFor(hcc.TargetFactory, false, repo, ""))
}

// spec: hook-resources/every-harness-target-receives-hooks-in-its-native-file
// spec: hook-resources/factory-hooks-use-the-standalone-native-file
func TestFactoryNativeHookPreservesStandaloneRootFormatting(t *testing.T) {
	repo, _, _ := nativeHookJSONTestEnvironment(t)
	nativeFile := filepath.Join(repo, ".factory", "hooks.json")
	seed := []byte(`{
  // keep Factory root formatting
  "PostToolUse" : [ { "matcher" : "Manual", "hooks" : [ { "type" : "command", "command" : "echo manual" } ] } ]
}
`)
	if err := os.MkdirAll(filepath.Dir(nativeFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nativeFile, seed, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(nativeFile, 0o640); err != nil {
		t.Fatal(err)
	}
	hook := additiveSafetyProvider(t, hcc.TargetFactory, false, "echo factory-native", "")
	report, err := Run(context.Background(), repo, []resolver.ResolvedArtifact{hook}, WithMaterializationModes(config.MaterializationModes{Project: config.MaterializationModeFile, Machine: config.MaterializationModeFile}))
	if err != nil || diag.HasErrors(report.Diags) {
		t.Fatalf("Run: %v / %v", err, report)
	}
	data, err := os.ReadFile(nativeFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("// keep Factory root formatting")) || !bytes.Contains(data, []byte(`"PostToolUse" : [ { "matcher" : "Manual"`)) ||
		!bytes.Contains(data, []byte("echo manual")) || !bytes.Contains(data, []byte("echo factory-native")) || bytes.Contains(data, []byte("_managed_by")) {
		t.Fatalf("Factory native output did not preserve its standalone root data: %s", data)
	}
	doc, err := jsonc.Parse(nativeFile, data)
	if err != nil {
		t.Fatal(err)
	}
	if _, wrapped := doc.Root().Member("hooks"); wrapped {
		t.Fatalf("Factory native output was wrapped in a hooks member: %s", data)
	}
	if got := doc.Root().Keys(); !reflect.DeepEqual(got, []string{"PostToolUse", "PreToolUse"}) {
		t.Fatalf("Factory root event order = %v", got)
	}
	info, err := os.Stat(nativeFile)
	if err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("Factory native mode changed: info=%v err=%v", info, err)
	}
}

func geminiMCPProvider(t testing.TB, name, command string) resolver.ResolvedArtifact {
	t.Helper()
	sourceRoot := t.TempDir()
	definitionPath := filepath.Join(sourceRoot, ".mcp.json")
	definition, err := json.Marshal(map[string]any{"mcpServers": map[string]any{
		name: map[string]any{"command": command, "args": []string{"--stdio"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(definitionPath, definition, 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := catalog.LoadWithOptions(sourceRoot, "claude", catalog.IngestOptions{LegacyBareMCP: true})
	if err != nil {
		t.Fatalf("Claude MCP catalog: %v", err)
	}
	if len(loaded.Entries) != 1 || loaded.Entries[0].Kind != ir.KindMcpServer || loaded.Entries[0].Name != name {
		t.Fatalf("Claude MCP catalog entries = %+v, want %q", loaded.Entries, name)
	}
	entry := loaded.Entries[0]
	entry.Path = definitionPath
	return resolver.ResolvedArtifact{
		Entry:       entry,
		Source:      config.RepoCommitted,
		RegistryURL: sourceRoot,
		CatalogKey:  sourceRoot,
		V4Kind:      config.V4SourceDirectory,
		Harnesses:   []hcc.Target{hcc.TargetGemini},
	}
}

// spec: hook-resources/every-harness-target-receives-hooks-in-its-native-file
// spec: hook-resources/new-entries-carry-no-in-file-marker
func TestGeminiUnprovenMCPMarkerDoesNotBlockHookPublication(t *testing.T) {
	repo, _, _ := nativeHookJSONTestEnvironment(t)
	nativeRoot := filepath.Join(repo, ".gemini")
	nativeFile := filepath.Join(nativeRoot, "settings.json")
	seed := []byte(`{
  "unrelated" : { "keep" : true },
  "mcpServers" : { "blocked" : { "_managed_by" : "handwritten-marker", "command" : "manual-bin" } }
}
`)
	if err := os.MkdirAll(nativeRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nativeFile, seed, 0o640); err != nil {
		t.Fatal(err)
	}
	hook := additiveSafetyProvider(t, hcc.TargetGemini, false, "echo independent-hook", "")
	mcp := geminiMCPProvider(t, "blocked", "replacement-bin")
	report, err := Run(context.Background(), repo, []resolver.ResolvedArtifact{hook, mcp}, WithMaterializationModes(config.MaterializationModes{Project: config.MaterializationModeFile, Machine: config.MaterializationModeFile}))
	if err != nil || report == nil || !diag.HasCode(report.Diags, "materialize.collision.user-owned") {
		t.Fatalf("Run diagnostics = %v, error = %v; want an unproven MCP collision", report, err)
	}
	data, err := os.ReadFile(nativeFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("echo independent-hook")) || !bytes.Contains(data, []byte("handwritten-marker")) || !bytes.Contains(data, []byte("manual-bin")) || bytes.Contains(data, []byte("replacement-bin")) {
		t.Fatalf("MCP refusal did not preserve its marker while publishing the independent hook: %s", data)
	}
	store := nativeHookMetadataStore(t, nativeRoot)
	proof := nativeHookMetadataProof(t, store, "settings.json")
	if proof.OwnedCount() != 1 {
		t.Fatalf("unproven MCP marker was adopted or hook publication was lost: %+v", proof.OwnedIDs())
	}
	for _, id := range proof.OwnedIDs() {
		if id.Kind != ownership.KindHook {
			t.Fatalf("unexpected owned Gemini entry: %+v", id)
		}
	}
}

// spec: hook-native-location-tolerance/handwritten-native-satisfaction-prevents-legacy-recreation
func TestNativeHookActivationHandwrittenSatisfactionIsNotAdopted(t *testing.T) {
	repo, home, codexHome := nativeHookJSONTestEnvironment(t)
	resolved, sourceRoot := namedHookFixture(t, config.RepoCommitted, hcc.TargetClaude, "alpha")
	caseLayout := nativeHookJSONCaseByName(t, "claude_repo")
	_, root, spec, nativePath := nativeHookMetadataTarget(t, caseLayout, repo, home, codexHome)
	seed := sharedNativeSeed(t, hcc.TargetClaude, false)
	nativeBytes := []byte(seed.doc)
	if err := os.MkdirAll(filepath.Dir(nativePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nativePath, nativeBytes, 0o640); err != nil {
		t.Fatal(err)
	}
	nativeBefore, nativeMode, nativeMtime := fileSnapshot(t, nativePath)
	report, err := Run(context.Background(), repo, []resolver.ResolvedArtifact{resolved})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if diag.HasErrors(report.Diags) || !diag.HasCode(report.Diags, diag.CodeMaterializeHookSatisfiedByUnmanaged) {
		t.Fatalf("handwritten native satisfaction diagnostics = %+v", report.Diags)
	}
	assertFileUnchanged(t, nativePath, nativeBefore, nativeMode, nativeMtime)
	assertPathAbsent(t, legacyHookFileFor(hcc.TargetClaude, false, repo, home))
	store := nativeHookMetadataStore(t, root)
	proof := nativeHookMetadataProof(t, store, spec.rel)
	if proof.OwnedCount() != 0 || len(proof.OwnedIDs()) != 0 {
		t.Fatalf("handwritten native hook was adopted: %+v", proof.OwnedIDs())
	}
	fingerprint := namedFingerprint(t, sourceRoot, resolved.Name, string(hcc.TargetClaude), HookScopeRepository)
	entry := nativeHookProofEntry(t, seed.event, seed.rule, resolved.Name, fingerprint)
	assertNativeHookSatisfactionRecord(t, proof, entry.ID(), entry.ValueDigest, resolved.Name, fingerprint)
	inspection, err := inspectNativeHookFile(store, root, hcc.TargetClaude, false)
	if err != nil {
		t.Fatalf("inspect handwritten native Hook: %v", err)
	}
	if !inspection.hookSatisfied(fingerprint, resolved.Name) {
		t.Fatal("native reader did not recognize the exact handwritten satisfaction")
	}
}
