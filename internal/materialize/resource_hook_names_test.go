package materialize

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

// Marketplace hooks installed under one chosen name take the same path as
// registry hooks of that name, in either order.
// spec: opencode-hooks/same-named-hooks-from-two-registries-both-install
func TestOpenCodeRenamedHooksKeepSeparateDeclarations(t *testing.T) {
	hook := func(name, command string) resolver.ResolvedArtifact {
		return openCodeResource(ir.NewHookWithMatcher(name, "PreToolUse", "Bash", command, "command", nil, ir.SourceRef{}))
	}
	renamed := func(name, digest, command string) resolver.ResolvedArtifact {
		r := hook(name, command)
		r.IsMarketplace = true
		r.MarketplaceAcquisition = config.MarketplaceAcquisitionMirror
		r.MarketplaceInstanceID = "instance"
		r.MarketplaceRegistryID = "registry"
		r.MarketplaceResourceName = name
		r.MarketplaceDigest = "sha256:" + strings.Repeat(digest, 64)
		r.MarketplaceHookSupport = []artifact.Artifact{}
		r.InstalledName = "guard"
		return r
	}
	a, b := renamed("one", "a", "echo a"), renamed("two", "b", "echo b")
	c := hook("guard", "echo c")
	c.RegistryURL = "https://example.invalid/registry.git"

	for _, mode := range []config.MaterializationMode{config.MaterializationModeFile, config.MaterializationModeSymlink} {
		t.Run(string(mode), func(t *testing.T) {
			repo := openCodeSandbox(t)
			dir := filepath.Join(repo, ".opencode", "hooks", "agent-marketplace")
			for _, step := range []struct {
				selected []resolver.ResolvedArtifact
				first    string
				want     []string
			}{
				{[]resolver.ResolvedArtifact{a}, "echo a", []string{"echo a"}},
				{[]resolver.ResolvedArtifact{a, b, c}, "echo a", []string{"echo a", "echo b", "echo c"}},
				{[]resolver.ResolvedArtifact{c, a}, "echo c", []string{"echo a", "echo c"}},
				{[]resolver.ResolvedArtifact{b}, "echo b", []string{"echo b"}},
				{nil, "", nil},
			} {
				report, err := Run(t.Context(), repo, step.selected, WithMaterializationModes(config.MaterializationModes{Project: mode, Machine: mode}))
				if err != nil || diag.HasErrors(report.Diags) {
					t.Fatalf("want %q: %v %v", step.want, err, report.Diags)
				}
				files, err := filepath.Glob(filepath.Join(dir, "*.json"))
				if err != nil {
					t.Fatal(err)
				}
				var got []string
				for _, file := range files {
					data, err := os.ReadFile(file)
					if err != nil {
						t.Fatal(err)
					}
					declaration, ok := parseResourceHookDeclaration(data)
					if !ok {
						t.Fatalf("%s is not a hook declaration: %s", file, data)
					}
					for _, command := range []string{"echo a", "echo b", "echo c"} {
						if strings.Contains(string(declaration.raw), command) {
							got = append(got, command)
							if (filepath.Base(file) == "guard.json") != (command == step.first) {
								t.Fatalf("%q is installed as %s; guard.json belongs to %q", command, filepath.Base(file), step.first)
							}
						}
					}
				}
				slices.Sort(got)
				if !slices.Equal(got, step.want) {
					t.Fatalf("installed %q, want %q", got, step.want)
				}
			}
		})
	}
}
