package materialize

import (
	"context"
	"fmt"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// spec: materialization/unsafe-harness-root-preserves-external-state
func TestRunRejectsEscapingHarnessRoot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := t.TempDir()
	outside := t.TempDir()
	root := filepath.Join(repo, ".factory")
	if err := os.Symlink(outside, root); err != nil {
		t.Fatal(err)
	}
	resolved := []resolver.ResolvedArtifact{{
		Entry:  catalog.Entry{Kind: ir.KindSkill, Name: "root-probe", Resource: ir.NewSkill("root-probe", "root boundary control", "inert body", nil, nil, ir.SourceRef{})},
		Source: config.RepoCommitted, Harnesses: []hcc.Target{hcc.TargetFactory},
	}}
	report, err := Run(context.Background(), repo, resolved)
	if err != nil {
		t.Fatal(err)
	}
	refused := false
	for _, diagnostic := range report.Diags {
		refused = refused || diagnostic.Code == "materialize.destination.error" && diagnostic.Target == "factory"
	}
	if !refused {
		t.Fatalf("escaping harness root was accepted: %+v", report.Diags)
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Fatalf("refusal wrote external output: %v %v", entries, err)
	}
	if text, err := os.Readlink(root); err != nil || text != outside {
		t.Fatalf("refusal changed root link: %q %v", text, err)
	}
	control := t.TempDir()
	report, err = Run(context.Background(), control, resolved)
	if err != nil || len(report.Diags) != 0 {
		t.Fatalf("real-root control failed: report=%+v err=%v", report, err)
	}
	if _, err := os.Stat(filepath.Join(control, ".factory", "skills", "root-probe", "SKILL.md")); err != nil {
		t.Fatalf("valid control did not install native skill: %v", err)
	}
}

type rootBoundaryCase struct {
	name     string
	target   hcc.Target
	repoRoot string
	userRoot string
	artifact string
	subagent bool
}

var rootBoundaryCases = []rootBoundaryCase{
	{"claude", hcc.TargetClaude, ".claude", ".claude", "skills/root-probe/SKILL.md", false},
	{"factory", hcc.TargetFactory, ".factory", ".factory", "skills/root-probe/SKILL.md", false},
	{"cursor", hcc.TargetCursor, ".cursor", ".cursor", "skills/root-probe/SKILL.md", false},
	{"windsurf", hcc.TargetWindsurf, ".windsurf", ".codeium/windsurf", "skills/root-probe/SKILL.md", false},
	{"gemini", hcc.TargetGemini, ".gemini", ".gemini", "skills/root-probe/SKILL.md", false},
	{"devin", hcc.TargetDevin, ".devin", ".config/devin", "skills/root-probe/SKILL.md", false},
	{"codex-skills", hcc.TargetCodex, ".agents", ".agents", "skills/root-probe/SKILL.md", false},
	{"codex-config", hcc.TargetCodex, ".codex", ".codex", "agents/root-probe.toml", true},
}

func rootBoundaryFixture(t *testing.T, tc rootBoundaryCase, machine bool) (string, string, []resolver.ResolvedArtifact) {
	t.Helper()
	home, repo := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	root, source := filepath.Join(repo, tc.repoRoot), config.RepoCommitted
	if machine {
		root, source = filepath.Join(home, tc.userRoot), config.UserPersonal
	}
	resource := ir.Resource(ir.NewSkill("root-probe", "root control", "inert body", nil, nil, ir.SourceRef{}))
	if tc.subagent {
		resource = ir.NewSubagent("root-probe", "root control", "inert body", "", nil, "", nil, "", nil, ir.SourceRef{})
	}
	return repo, root, []resolver.ResolvedArtifact{{Entry: catalog.Entry{Kind: resource.Kind(), Name: "root-probe", Resource: resource}, Source: source, Harnesses: []hcc.Target{tc.target}}}
}

func requireRootBoundaryRefusal(t *testing.T, report *Report, err error, target hcc.Target) string {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	for _, diagnostic := range report.Diags {
		if diagnostic.Code == "materialize.destination.error" && diagnostic.Target == string(target) {
			return diagnostic.Message
		}
	}
	t.Fatalf("missing harness-boundary refusal: %+v", report.Diags)
	return ""
}

// spec: materialization/contained-root-and-scope-aliases-remain-usable
func TestRunHarnessRootAliasesRemainUsable(t *testing.T) {
	for _, tc := range rootBoundaryCases {
		for _, machine := range []bool{false, true} {
			for _, mode := range []config.MaterializationMode{config.MaterializationModeSymlink, config.MaterializationModeFile} {
				t.Run(fmt.Sprintf("%s/machine=%v/%s", tc.name, machine, mode), func(t *testing.T) {
					repo, root, resolved := rootBoundaryFixture(t, tc, machine)
					if err := os.MkdirAll(filepath.Dir(root), 0o755); err != nil {
						t.Fatal(err)
					}
					contained := filepath.Join(filepath.Dir(root), "native-output")
					if err := os.Mkdir(contained, 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink("native-output", root); err != nil {
						t.Fatal(err)
					}
					before, err := os.Lstat(root)
					if err != nil {
						t.Fatal(err)
					}
					alias := filepath.Join(t.TempDir(), "scope-alias")
					if machine {
						home, err := os.UserHomeDir()
						if err != nil {
							t.Fatal(err)
						}
						if err := os.Symlink(home, alias); err != nil {
							t.Fatal(err)
						}
						t.Setenv("HOME", alias)
						t.Setenv("CODEX_HOME", filepath.Join(alias, ".codex"))
					} else {
						if err := os.Symlink(repo, alias); err != nil {
							t.Fatal(err)
						}
						repo = alias
					}
					modes := config.MaterializationModes{Project: mode, Machine: mode}
					report, err := Run(context.Background(), repo, resolved, WithMaterializationModes(modes))
					if err != nil {
						t.Fatal(err)
					}
					requireNoErrorDiags(t, report.Diags)
					if raw, err := os.ReadFile(filepath.Join(contained, tc.artifact)); err != nil || !strings.Contains(string(raw), "inert body") {
						t.Fatalf("native output missing: %q %v", raw, err)
					}
					if after, err := os.Lstat(root); err != nil || !os.SameFile(before, after) {
						t.Fatalf("root alias was replaced: %v", err)
					}
				})
			}
		}
	}
}

// spec: materialization/unsafe-output-ancestor-refuses-before-target-writes
// spec: materialization/unsafe-output-ancestor-refusal-names-the-offending-path
func TestRunUnsafeOutputAncestorPreservesState(t *testing.T) {
	tc := rootBoundaryCases[1]
	for _, kind := range []string{"symlink", "regular-file"} {
		for _, mode := range []config.MaterializationMode{config.MaterializationModeSymlink, config.MaterializationModeFile} {
			t.Run(kind+"/"+string(mode), func(t *testing.T) {
				repo, root, resolved := rootBoundaryFixture(t, tc, false)
				if err := os.Mkdir(root, 0o755); err != nil {
					t.Fatal(err)
				}
				outside := t.TempDir()
				ancestor := filepath.Join(root, "skills")
				wantReason := "is a symbolic link"
				if kind == "symlink" {
					if err := os.Symlink(outside, ancestor); err != nil {
						t.Fatal(err)
					}
				} else {
					if err := os.WriteFile(ancestor, []byte("preserve"), 0o600); err != nil {
						t.Fatal(err)
					}
					wantReason = "is not a directory"
				}
				before, err := os.Lstat(ancestor)
				if err != nil {
					t.Fatal(err)
				}
				canonicalRoot, err := filepath.EvalSymlinks(root)
				if err != nil {
					t.Fatal(err)
				}
				canonicalAncestor := filepath.Join(canonicalRoot, "skills")
				report, err := Run(context.Background(), repo, resolved, WithMaterializationModes(config.MaterializationModes{Project: mode, Machine: mode}))
				message := requireRootBoundaryRefusal(t, report, err, tc.target)
				if !strings.Contains(message, canonicalAncestor) || !strings.Contains(message, wantReason) {
					t.Fatalf("refusal %q does not name %s and %q", message, canonicalAncestor, wantReason)
				}
				if after, err := os.Lstat(ancestor); err != nil || !os.SameFile(before, after) {
					t.Fatalf("unsafe ancestor replaced: %v", err)
				}
				if kind == "symlink" {
					if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
						t.Fatalf("external output written: %v %v", entries, err)
					}
				} else if raw, err := os.ReadFile(ancestor); err != nil || string(raw) != "preserve" {
					t.Fatalf("non-directory ancestor changed: %q %v", raw, err)
				}
			})
		}
	}
}

// spec: materialization/read-only-root-admission-creates-no-output
func TestRunRootAdmissionDryRunCreatesNoOutput(t *testing.T) {
	for _, tc := range rootBoundaryCases {
		t.Run(tc.name, func(t *testing.T) {
			repo, root, resolved := rootBoundaryFixture(t, tc, false)
			report, err := Run(context.Background(), repo, resolved, WithDryRun())
			if err != nil {
				t.Fatal(err)
			}
			requireNoErrorDiags(t, report.Diags)
			if report.TotalWritten() == 0 {
				t.Fatal("dry-run did not exercise pending native output")
			}
			if _, err := os.Lstat(root); !os.IsNotExist(err) {
				t.Fatalf("read-only admission created output root: %v", err)
			}
		})
	}
}
