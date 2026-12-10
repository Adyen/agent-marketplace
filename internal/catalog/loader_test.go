package catalog

import (
	"errors"
	"fmt"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"github.com/Adyen/agent-marketplace/internal/skill"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDiscover_MixedRootEmitsSubBundlesIgnoredWarning verifies that when a
// directory has root-level resources (making it a bundle) AND subdirectories
// that are also bundles, a warning is emitted telling the user to restructure
// so the parent is a pure container. Sub-bundles are NOT discovered in this
// case — only root-level resources are returned.
// spec: catalog-discovery/mixed-root-warning-identifies-resources-and-remediation
func TestDiscover_MixedRootEmitsSubBundlesIgnoredWarning(t *testing.T) {
	dir := t.TempDir()

	// Root-level commands/ makes Autodetect detect this as a bundle.
	if err := os.MkdirAll(filepath.Join(dir, "commands"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "commands", "root-cmd.md"), `---
name: root-cmd
description: Root command
---

# Root Command
`)

	// Sub-directory that is also a bundle — should NOT be discovered,
	// but the user should be warned.
	pluginA := filepath.Join(dir, "guides", "alpha-plugin")
	if err := os.MkdirAll(filepath.Join(pluginA, "skills", "skill-a"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(pluginA, "skills", "skill-a", "SKILL.md"), `---
name: skill-a
description: Alpha skill
metadata:
  tags: []
---

# Skill A
`)

	result, err := Discover(dir, "claude")
	if err != nil {
		t.Fatalf("Discover(%q, \"claude\") = _, %v", dir, err)
	}

	// Only root-level resources should be returned.
	if len(result.Entries) != 1 {
		t.Fatalf("expected 1 entry (root-cmd only, no sub-bundle), got %d: %#v", len(result.Entries), result.Entries)
	}
	if result.Entries[0].Name != "root-cmd" {
		t.Errorf("expected root-cmd, got %q", result.Entries[0].Name)
	}

	// A warning must be emitted about ignored sub-bundles.
	if len(result.Malformed) == 0 {
		t.Fatal("expected at least one MalformedSkill warning about ignored sub-bundles, got none")
	}
	found := false
	for _, m := range result.Malformed {
		if m.DirName == "catalog.discover.sub-bundles-ignored" {
			found = true
			message := m.Error.Error()
			if !strings.Contains(message, `root resource example: command "root-cmd" at "commands/root-cmd.md"`) {
				t.Errorf("warning message should identify a root resource to move, got: %v", m.Error)
			}
			if !strings.Contains(message, `"guides/alpha-plugin" (affected: skill "skill-a")`) {
				t.Errorf("warning message should identify the ignored bundle and affected resource, got: %v", m.Error)
			}
			if !strings.Contains(message, "common/") {
				t.Errorf("warning message should suggest common/ sub-bundle, got: %v", m.Error)
			}
			if !strings.Contains(message, `path: "<entry-path>/guides/alpha-plugin"`) {
				t.Errorf("warning message should explain how to target the ignored bundle, got: %v", m.Error)
			}
			if strings.Contains(message, dir) {
				t.Errorf("warning message should use registry-relative paths, got: %v", m.Error)
			}
			break
		}
	}
	if !found {
		t.Errorf("expected MalformedSkill with DirName %q, got: %#v", "catalog.discover.sub-bundles-ignored", result.Malformed)
	}
}

// spec: catalog-discovery/ignored-bundle-warning-identifies-its-registry-entry
func TestLoadRegistriesAddsRegistryToIgnoredSubBundleWarning(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	snapshot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(snapshot, "catalog"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Registries: []config.RegistryEntry{{
		URL:  "https://example.invalid/team/resources.git",
		Ref:  "main",
		Path: "catalog",
	}}}
	cause := errors.New("nested bundles are ignored")
	result := LoadRegistries(cfg, "", LoadModeRefresh,
		WithCloneOrPull(func(_, _ string) (string, error) { return snapshot, nil }),
		WithDiscoverFunc(func(dir, _ string) (LoadedCatalog, error) {
			return LoadedCatalog{Malformed: []skill.MalformedSkill{{
				DirName: "catalog.discover.sub-bundles-ignored",
				Path:    dir,
				Error:   cause,
			}}}, nil
		}),
	)

	if len(result.Malformed) != 1 {
		t.Fatalf("malformed diagnostics = %#v, want one ignored-sub-bundle warning", result.Malformed)
	}
	if !errors.Is(result.Malformed[0].Error, cause) {
		t.Fatalf("registry context did not preserve the diagnostic cause: %v", result.Malformed[0].Error)
	}
	message := result.Malformed[0].Error.Error()
	if want := `registry "https://example.invalid/team/resources.git" (ref "main", entry path "catalog")`; !strings.Contains(message, want) {
		t.Fatalf("warning message should identify the configured registry; missing %q in %q", want, message)
	}
}

// spec: catalog-discovery/ignored-bundle-warning-retains-captured-source-authority
func TestIgnoredSubBundleWarningUsesCapturedSourceRoot(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "registry")
	writeDiscoveryFiles(t, root, map[string]string{
		"commands/root.md":                  "---\nname: root\ndescription: Root\n---\nRoot",
		"guides/original/skills/a/SKILL.md": "---\nname: original\ndescription: Original\n---\nOriginal",
	})
	source, err := fsboundary.OpenSourceFS(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = source.Close() })
	if err := os.Rename(root, root+".captured"); err != nil {
		t.Fatal(err)
	}
	writeDiscoveryFiles(t, root, map[string]string{
		"commands/replacement.md":             "---\nname: replacement-root\ndescription: Replacement\n---\nReplacement",
		"foreign/skills/replacement/SKILL.md": "---\nname: replacement\ndescription: Replacement\n---\nReplacement",
	})

	result, err := DiscoverSourceWithOptions(source, root, "claude", IngestOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Entries) != 1 || result.Entries[0].Name != "root" {
		t.Fatalf("discovery lost the captured root resource: %+v", result.Entries)
	}
	for _, malformed := range result.Malformed {
		if malformed.DirName != ignoredSubBundlesDiagnostic {
			continue
		}
		message := malformed.Error.Error()
		if !strings.Contains(message, `"guides/original" (affected: skill "original")`) || strings.Contains(message, "replacement") || strings.Contains(message, "foreign") {
			t.Fatalf("ignored-bundle warning used the replacement root: %s", message)
		}
		return
	}
	t.Fatal("captured root's ignored bundle was not reported")
}

// spec: catalog-discovery/ignored-bundle-details-are-sorted-and-bounded
func TestIgnoredSubBundlesMessageIsDeterministicAndBounded(t *testing.T) {
	root := filepath.Join(string(filepath.Separator), "registry")
	bundles := make([]subBundle, 0, 6)
	for bundleIndex := 0; bundleIndex < 6; bundleIndex++ {
		entries := make([]Entry, 0, 6)
		for resourceIndex := 5; resourceIndex >= 0; resourceIndex-- {
			entries = append(entries, Entry{Kind: ir.KindSkill, Name: fmt.Sprintf("skill-%02d", resourceIndex)})
		}
		bundles = append(bundles, subBundle{
			path:    filepath.Join(root, fmt.Sprintf("bundle-%02d", bundleIndex)),
			catalog: &Catalog{Entries: entries},
		})
	}

	rootEntries := []Entry{
		{Kind: ir.KindSkill, Name: "nested", Path: filepath.Join(root, "bundle-00", "skills", "nested", "SKILL.md")},
		{Kind: ir.KindCommand, Name: "root", Path: filepath.Join(root, "commands", "root.md")},
	}
	message := ignoredSubBundlesMessage(root, rootEntries, bundles, bundles)
	for _, want := range []string{
		`root resource example: command "root" at "commands/root.md"`,
		`"bundle-00" (affected: skill "skill-00", skill "skill-01", skill "skill-02", skill "skill-03", skill "skill-04", and 1 more)`,
		`"bundle-04"`,
		"nested bundles are ignored (6 total)",
		"and 1 more nested bundles",
	} {
		if !strings.Contains(message, want) {
			t.Errorf("warning message missing %q: %s", want, message)
		}
	}
	for _, unwanted := range []string{`"bundle-05"`, `skill "skill-05"`} {
		if strings.Contains(message, unwanted) {
			t.Errorf("warning message should bound detailed output and omit %q: %s", unwanted, message)
		}
	}
}

// TestDiscover_SubBundlesIgnoredSuppressedWhenCatalogCoversThem verifies that
// the sub-bundles-ignored warning is NOT emitted when the loaded catalog
// already contains entries from the sub-bundle directories. A root bundle
// can discover a skill in a plugin-marked subdirectory, which then holds no
// missed resources. Invalid metadata.requires on that skill is unrelated to
// sub-bundle discovery.
// spec: resource-prerequisites/covered-sub-bundle-with-malformed-prerequisite
func TestDiscover_SubBundlesIgnoredSuppressedWhenCatalogCoversThem(t *testing.T) {
	dir := t.TempDir()

	// Create a root multi-skill bundle with a plain skill and a plugin-marked
	// team directory. The root catalog discovers both skills directly, so
	// the team directory also looks like a sub-bundle without containing
	// missed resources.
	if err := os.MkdirAll(filepath.Join(dir, "plain"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "plain", "SKILL.md"), "---\nname: plain\ndescription: Plain skill\nmetadata:\n  tags: []\n---\n\n# Plain\n")

	if err := os.MkdirAll(filepath.Join(dir, "team", ".claude-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "team", ".claude-plugin", "plugin.json"), `{"name":"team"}`)
	writeFile(t, filepath.Join(dir, "team", "SKILL.md"), "---\nname: team\ndescription: Team skill\nmetadata:\n  tags: []\n  requires:\n    - helper-skill\n    - kind: weird\n      name: leaked-value\n---\n\n# Team\n")

	result, err := Discover(dir, "claude")
	if err != nil {
		t.Fatalf("Discover(%q, \"claude\") = _, %v", dir, err)
	}

	if len(result.Entries) != 2 {
		t.Fatalf("expected 2 entries (plain and team), got %d: %#v", len(result.Entries), result.Entries)
	}

	requiresWarning := false
	for _, d := range result.Diagnostics {
		if d.Code == CodeRequiresInvalid && d.Resource == "team" {
			requiresWarning = true
		}
	}
	if !requiresWarning {
		t.Errorf("expected a %s warning for team, got diagnostics: %#v", CodeRequiresInvalid, result.Diagnostics)
	}

	// The sub-bundles-ignored warning must NOT be emitted because the
	// loaded catalog already covers the "team" sub-bundle directory.
	for _, m := range result.Malformed {
		if m.DirName == "catalog.discover.sub-bundles-ignored" {
			t.Fatalf("unexpected sub-bundles-ignored warning (catalog covers the sub-bundles): %v", m.Error)
		}
	}
}

func writeDiscoveryFiles(t testing.TB, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// spec: directory-source-discovery/windsurf-metadata-does-not-abort-discovery
func TestDiscover_WindsurfGitMetadataDoesNotAbort(t *testing.T) {
	dir := t.TempDir()
	for rel, content := range map[string]string{
		".windsurf/skills/.git/HEAD":           "ref: refs/heads/main\n",
		".windsurf/skills/good-skill/SKILL.md": "---\nname: good-skill\ndescription: ok\n---\nGood\n",
	} {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, path, content)
	}

	result, err := Discover(dir, "windsurf")
	if err != nil {
		t.Fatalf("Discover(%q, \"windsurf\") = _, %v", dir, err)
	}
	if len(result.Entries) != 1 || result.Entries[0].Name != "good-skill" {
		t.Fatalf("expected exactly the good-skill entry, got %#v", result.Entries)
	}
}

// spec: directory-source-discovery/factory-git-metadata-directory-symlink-is-not-a-skill
func TestDiscover_FactoryGitMetadataSymlinkIgnored(t *testing.T) {
	dir := t.TempDir()

	gitTarget := filepath.Join(dir, "git-metadata")
	if err := os.MkdirAll(gitTarget, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(gitTarget, "HEAD"), "ref: refs/heads/main\n")

	skillPath := filepath.Join(dir, ".factory", "skills", "good-skill", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skillPath), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, skillPath, "---\nname: good-skill\ndescription: ok\n---\nGood\n")

	if err := os.Symlink(gitTarget, filepath.Join(dir, ".factory", "skills", ".git")); err != nil {
		t.Fatal(err)
	}

	result, err := Discover(dir, "factory")
	if err != nil {
		t.Fatalf("Discover(%q, \"factory\") = _, %v", dir, err)
	}
	if len(result.Entries) != 1 || result.Entries[0].Name != "good-skill" {
		t.Fatalf("expected exactly the good-skill entry, got %#v", result.Entries)
	}
	for _, m := range result.Malformed {
		if strings.Contains(m.DirName, ".git") || strings.Contains(m.Path, ".git") {
			t.Errorf("unexpected malformed entry for git metadata: %#v", m)
		}
	}
	for _, d := range result.Diagnostics {
		if strings.Contains(d.Resource, ".git") || strings.Contains(d.Source.File, ".git") {
			t.Errorf("unexpected diagnostic for git metadata: %#v", d)
		}
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
