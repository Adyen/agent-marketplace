package materialize

import (
	"bytes"
	"context"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"os"
	"path/filepath"
	"testing"
)

func sharedGeminiMCPResource(name string, source config.Source) resolver.ResolvedArtifact {
	resource := ir.NewMcpServer(name+"-mcp", name+"-tool", nil, nil, nil, ir.SourceRef{})
	return resolver.ResolvedArtifact{Entry: catalog.Entry{Kind: resource.Kind(), Name: resource.Name(), Resource: resource}, Source: source, Harnesses: []hcc.Target{hcc.TargetGemini}}
}

func sharedGeminiResources(t testing.TB) []resolver.ResolvedArtifact {
	t.Helper()
	var desired []resolver.ResolvedArtifact
	for _, scope := range []struct {
		name   string
		source config.Source
	}{{"repository", config.RepoCommitted}, {"machine", config.UserPersonal}} {
		desired = append(desired, sharedGeminiMCPResource(scope.name, scope.source))
		hookName := scope.name + "-audit"
		command := "echo " + hookName
		definition := []byte(`{"hooks":{"PostToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"` + command + `"}]}]}}`)
		hooks, _ := sourceBackedHookFixtures(t, "claude", scope.source, hcc.TargetGemini, hookName, definition, nil)
		if len(hooks) != 1 {
			t.Fatalf("Gemini %s hook ingest returned %d resources, want one", scope.name, len(hooks))
		}
		desired = append(desired, hooks[0])
	}
	return desired
}

func configureSharedGeminiHome(tb testing.TB) string {
	tb.Helper()
	home := tb.TempDir()
	tb.Setenv("HOME", home)
	tb.Setenv("XDG_STATE_HOME", tb.TempDir())
	tb.Setenv("XDG_CACHE_HOME", tb.TempDir())
	tb.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	return home
}

// spec: owned-entry-reconciliation/gemini-shared-settings-retain-both-scopes
func TestGeminiSharedScopeFileKeepsBothScopes(t *testing.T) {
	home := configureSharedGeminiHome(t)
	root := filepath.Join(home, ".gemini")
	file := filepath.Join(root, "settings.json")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	original := []byte("{\n  // handwritten setting\n  \"theme\": \"manual\",\n  \"mcpServers\": {\"handwritten\": {\"command\": \"manual-tool\"}}\n}\n")
	if err := os.WriteFile(file, original, 0o640); err != nil {
		t.Fatal(err)
	}
	desired := sharedGeminiResources(t)
	report, err := Run(context.Background(), home, desired)
	if err != nil || hasErrorDiagnostics(report.Diags) {
		t.Fatalf("sync failed: %v %+v", err, report)
	}
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	settings := nativeMCPDocument(t, before)
	servers := settings["mcpServers"].(map[string]any)
	for _, name := range []string{"repository-mcp", "machine-mcp", "handwritten"} {
		if _, ok := servers[name]; !ok {
			t.Fatalf("shared settings lost %q: %s", name, before)
		}
	}
	for _, want := range []string{"// handwritten setting", "repository-audit", "machine-audit", "manual-tool"} {
		if !bytes.Contains(before, []byte(want)) {
			t.Fatalf("shared settings lost %q: %s", want, before)
		}
	}
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("custom permissions changed: %v %v", info, err)
	}
	store, err := ownership.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := store.Proof("settings.json")
	if err != nil {
		t.Fatalf("combined ownership proof: %v", err)
	}
	ownedIDs := proof.OwnedIDs()
	if len(ownedIDs) != 4 {
		t.Fatalf("combined ownership proof = %v, want both MCP servers and hooks", ownedIDs)
	}
	wantKinds := map[string]ownership.EntryKind{
		"repository-mcp":   ownership.KindMcpServer,
		"machine-mcp":      ownership.KindMcpServer,
		"repository-audit": ownership.KindHook,
		"machine-audit":    ownership.KindHook,
	}
	wantHookResources := map[string]bool{"repository-audit": true, "machine-audit": true}
	seenResources := make(map[string]bool, len(wantKinds))
	sourceDigests := make(map[string]string, len(wantHookResources))
	for _, id := range ownedIDs {
		entry, ok := proof.Entry(id)
		if !ok {
			t.Fatalf("owned identity %v has no entry", id)
		}
		wantKind, ok := wantKinds[entry.Resource]
		if !ok || id.Kind != wantKind || seenResources[entry.Resource] {
			t.Fatalf("owned entry = %+v, want one declared source and kind", entry)
		}
		seenResources[entry.Resource] = true
		if id.Kind == ownership.KindHook {
			if !wantHookResources[entry.Resource] || entry.SourceDigest == "" || len(entry.SourceEvidence) != 0 {
				t.Fatalf("owned hook source tuple = %+v, want one original resource with its scalar digest", entry)
			}
			sourceDigests[entry.Resource] = entry.SourceDigest
		} else if entry.SourceDigest != "" || len(entry.SourceEvidence) != 0 {
			t.Fatalf("MCP entry unexpectedly carries hook source evidence: %+v", entry)
		}
	}
	if len(seenResources) != len(wantKinds) || len(sourceDigests) != len(wantHookResources) || sourceDigests["repository-audit"] == sourceDigests["machine-audit"] {
		t.Fatalf("shared source identities = %+v / %+v, expected distinct repo and machine tuples", seenResources, sourceDigests)
	}
	for _, opts := range [][]RunOption{{WithDryRun()}, nil} {
		report, err := Run(context.Background(), home, desired, opts...)
		if err != nil || !report.InSync() {
			t.Fatalf("identical sync or check drifted: %v %+v", err, report)
		}
		after, err := os.ReadFile(file)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatalf("identical sync changed bytes: %v", err)
		}
		afterInfo, err := os.Stat(file)
		if err != nil || !afterInfo.ModTime().Equal(info.ModTime()) {
			t.Fatalf("identical sync rewrote settings: %v", err)
		}
	}
	report, err = Run(context.Background(), home, desired[2:])
	if err != nil || hasErrorDiagnostics(report.Diags) {
		t.Fatalf("pruning failed: %v %+v", err, report)
	}
	after, err := os.ReadFile(file)
	if err != nil || bytes.Contains(after, []byte("repository-mcp")) || bytes.Contains(after, []byte("repository-audit")) || !bytes.Contains(after, []byte("machine-mcp")) || !bytes.Contains(after, []byte("handwritten")) {
		t.Fatalf("pruning changed the wrong scope: %v %s", err, after)
	}
}

// spec: owned-entry-reconciliation/gemini-shared-identity-conflict-refuses-mutation
// spec: owned-entry-reconciliation/gemini-shared-scope-restricted-mutation-refuses
func TestGeminiSharedScopeRefusalsPreserveSettingsAndOwnership(t *testing.T) {
	for _, operation := range []string{"conflict", "repository-only", "machine-only"} {
		t.Run(operation, func(t *testing.T) {
			home := configureSharedGeminiHome(t)
			desired := sharedGeminiResources(t)
			report, err := Run(context.Background(), home, desired)
			if err != nil || hasErrorDiagnostics(report.Diags) {
				t.Fatalf("valid control failed: %v %+v", err, report)
			}
			root := filepath.Join(home, ".gemini")
			store, err := ownership.Open(root)
			if err != nil {
				t.Fatal(err)
			}
			file := &RepairFile{OutDir: root, Rel: "settings.json", store: store}
			before := ownedCleanupDiskState(t, file)
			info, err := os.Stat(file.AbsFile())
			if err != nil {
				t.Fatal(err)
			}
			var opts []RunOption
			switch operation {
			case "conflict":
				name := "repository-mcp"
				desired[2].Entry = catalog.Entry{Kind: ir.KindMcpServer, Name: name, Resource: ir.NewMcpServer(name, "different-tool", nil, nil, nil, ir.SourceRef{})}
			case "repository-only":
				opts = []RunOption{WithRepoScopeOnly()}
			case "machine-only":
				opts = []RunOption{WithMachineScopeOnly()}
			}
			for _, dryRun := range []bool{false, true} {
				options := append([]RunOption(nil), opts...)
				if dryRun {
					options = append(options, WithDryRun())
				}
				report, err := Run(context.Background(), home, desired, options...)
				if err != nil || !hasDiagCode(report.Diags, "materialize.destination.overlap") {
					t.Fatalf("shared destination was not refused: %v %+v", err, report)
				}
				requireOwnedCleanupDiskState(t, file, before)
				after, err := os.Stat(file.AbsFile())
				if err != nil || !info.ModTime().Equal(after.ModTime()) || info.Mode() != after.Mode() {
					t.Fatalf("refusal changed file metadata: %v", err)
				}
			}
		})
	}
}

// spec: owned-entry-reconciliation/shared-gemini-native-work-preserves-repository-commands
func TestGeminiSharedScopePreservesRepositoryCommands(t *testing.T) {
	for _, mode := range []config.MaterializationMode{config.MaterializationModeSymlink, config.MaterializationModeFile} {
		t.Run(string(mode), func(t *testing.T) {
			for _, fixture := range []struct {
				name   string
				native bool
				alias  bool
			}{
				{name: "commands"},
				{name: "commands-and-native", native: true},
				{name: "alias-commands", alias: true},
				{name: "alias-commands-and-native", native: true, alias: true},
			} {
				t.Run(fixture.name, func(t *testing.T) {
					home := configureSharedGeminiHome(t)
					repo := home
					if fixture.alias {
						repo = filepath.Join(t.TempDir(), "home-alias")
						if err := os.Symlink(home, repo); err != nil {
							t.Fatal(err)
						}
					}
					var desired []resolver.ResolvedArtifact
					for _, name := range []string{"selected-command", "stale-command"} {
						command := ir.NewCommand(name, "Command fixture", "Inert fixture text", nil, ir.SourceRef{})
						desired = append(desired, resolver.ResolvedArtifact{
							Entry:  catalog.Entry{Kind: command.Kind(), Name: name, Resource: command},
							Source: config.RepoCommitted, Harnesses: []hcc.Target{hcc.TargetGemini},
						})
					}
					if fixture.native {
						desired = append(desired, sharedGeminiResources(t)[:2]...)
					}
					modes := config.DefaultMaterializationModes()
					modes.Project, modes.Machine = mode, mode
					options := []RunOption{WithMaterializationModes(modes)}
					report, err := Run(t.Context(), repo, desired, options...)
					if err != nil || hasErrorDiagnostics(report.Diags) {
						t.Fatalf("first sync failed: %v %+v", err, report)
					}
					commandPath := filepath.Join(home, ".gemini", "commands", "selected-command.toml")
					before, err := os.ReadFile(commandPath)
					if err != nil || !bytes.Contains(before, []byte("Inert fixture text")) {
						t.Fatalf("selected command missing after first sync: %v %s", err, before)
					}
					stalePath := filepath.Join(home, ".gemini", "commands", "stale-command.toml")
					if _, err := os.ReadFile(stalePath); err != nil {
						t.Fatalf("cleanup control did not install the stale command: %v", err)
					}
					info, err := os.Stat(commandPath)
					if err != nil {
						t.Fatal(err)
					}
					for _, dryRun := range []bool{false, true} {
						opts := append([]RunOption(nil), options...)
						if dryRun {
							opts = append(opts, WithDryRun())
						}
						report, err := Run(t.Context(), repo, desired, opts...)
						if err != nil || !report.InSync() {
							t.Fatalf("repeat sync or check drifted: %v %+v", err, report)
						}
						after, err := os.ReadFile(commandPath)
						if err != nil || !bytes.Equal(before, after) {
							t.Fatalf("repeat sync or check changed command bytes: %v", err)
						}
						afterInfo, err := os.Stat(commandPath)
						if err != nil || !afterInfo.ModTime().Equal(info.ModTime()) {
							t.Fatalf("repeat sync or check rewrote command: %v", err)
						}
					}
					desired = append(desired[:1:1], desired[2:]...)
					report, err = Run(t.Context(), repo, desired, options...)
					if err != nil || hasErrorDiagnostics(report.Diags) {
						t.Fatalf("stale command cleanup failed: %v %+v", err, report)
					}
					if _, err := os.Stat(commandPath); err != nil {
						t.Fatalf("cleanup lost selected command: %v", err)
					}
					if _, err := os.Lstat(stalePath); !os.IsNotExist(err) {
						t.Fatalf("stale command was not pruned: %v", err)
					}
				})
			}
		})
	}
}

// spec: owned-entry-reconciliation/empty-shared-gemini-desired-set-retains-cleanup
func TestGeminiSharedScopeEmptyDesiredSetPrunesOutput(t *testing.T) {
	home := configureSharedGeminiHome(t)
	root := filepath.Join(home, ".gemini")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	settingsPath := filepath.Join(root, "settings.json")
	if err := os.WriteFile(settingsPath, []byte("{\"theme\":\"handwritten\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	command := ir.NewCommand("selected-command", "Command fixture", "Inert fixture text", nil, ir.SourceRef{})
	desired := append(sharedGeminiResources(t)[:2:2], resolver.ResolvedArtifact{
		Entry:  catalog.Entry{Kind: command.Kind(), Name: command.Name(), Resource: command},
		Source: config.RepoCommitted, Harnesses: []hcc.Target{hcc.TargetGemini},
	})
	report, err := Run(t.Context(), home, desired)
	if err != nil || hasErrorDiagnostics(report.Diags) {
		t.Fatalf("valid control failed: %v %+v", err, report)
	}
	commandPath := filepath.Join(root, "commands", "selected-command.toml")
	if _, err := os.ReadFile(commandPath); err != nil {
		t.Fatalf("valid control did not install the command: %v", err)
	}
	settings, err := os.ReadFile(settingsPath)
	if err != nil || !bytes.Contains(settings, []byte("repository-mcp")) || !bytes.Contains(settings, []byte("repository-audit")) {
		t.Fatalf("valid control did not install native entries: %v %s", err, settings)
	}
	report, err = Run(t.Context(), home, nil)
	if err != nil || hasErrorDiagnostics(report.Diags) {
		t.Fatalf("cleanup failed: %v %+v", err, report)
	}
	if _, err := os.Lstat(commandPath); !os.IsNotExist(err) {
		t.Fatalf("empty desired set did not prune stale command: %v", err)
	}
	settings, err = os.ReadFile(settingsPath)
	if err != nil || !bytes.Contains(settings, []byte("handwritten")) || bytes.Contains(settings, []byte("repository-mcp")) || bytes.Contains(settings, []byte("repository-audit")) {
		t.Fatalf("cleanup changed the wrong settings: %v %s", err, settings)
	}
}
