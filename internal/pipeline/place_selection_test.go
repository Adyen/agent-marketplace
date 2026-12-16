package pipeline

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/config"
)

// spec: tui-navigation/browse-search-and-toggle-a-marketplace-adapter-resource-from-the-tui
func TestToggleDirectPlaceResourceSelectsAndDeselects(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := t.TempDir()
	t.Chdir(repo)
	config.ResetRepoRootCache()
	t.Cleanup(config.ResetRepoRootCache)

	userConfigPath := filepath.Join(home, ".agents", "config.yaml")
	repoConfigPath := filepath.Join(repo, ".agents", "config.yaml")
	repoConfig := []byte("apiVersion: agent-marketplace/v4\nsources: {}\n")
	if err := os.MkdirAll(filepath.Dir(repoConfigPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(repoConfigPath, repoConfig, 0o644); err != nil {
		t.Fatal(err)
	}

	gitRepo := newPlaceGitRepo(t)
	if err := os.MkdirAll(filepath.Join(gitRepo, "registry"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitRepo, "registry", "marker.yaml"), []byte("fixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	placeFixtureGit(t, gitRepo, "add", ".")
	placeFixtureGit(t, gitRepo, "commit", "-m", "seed registry")
	gitEntry := config.RegistryEntry{
		URL: mustCanonicalGitURL(t, gitRepo), Ref: "main", Path: "registry",
		V4Kind: config.V4SourceGit, SourceHarness: "factory",
	}
	dirRoot := filepath.Join(repo, "local-registry")
	if err := os.MkdirAll(dirRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	dirEntry := config.RegistryEntry{URL: dirRoot, V4Kind: config.V4SourceDirectory, SourceHarness: "factory"}

	target := config.LayerTarget{Source: config.UserPersonal, StagedPath: userConfigPath, DeclaringPath: userConfigPath}
	readUser := func() string {
		data, err := os.ReadFile(userConfigPath)
		if err != nil {
			t.Fatalf("read user config: %v", err)
		}
		return string(data)
	}
	readRepo := func() string {
		data, err := os.ReadFile(repoConfigPath)
		if err != nil {
			t.Fatalf("read repo config: %v", err)
		}
		return string(data)
	}

	// A repo-relative directory source may never be authored into the
	// machine-wide layer; the global path boundary refuses before any write.
	relativeEntry := config.RegistryEntry{URL: "./local-registry", V4Kind: config.V4SourceDirectory}
	if err := config.ValidateGlobalRegistryWrite(relativeEntry); err == nil {
		t.Fatal("repo-relative directory source passed the global write boundary")
	}

	for _, tc := range []struct {
		name    string
		entry   config.RegistryEntry
		kind    string
		rname   string
		locator string
	}{
		{"git", gitEntry, "invented-git/mod", "git-mod", "invented-git.mod/git-mod"},
		{"directory", dirEntry, "invented-dir/mod", "dir-mod", "invented-dir.mod/dir-mod"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := ToggleDirectPlaceResource(target, tc.entry, tc.kind, tc.rname, true); err != nil {
				t.Fatalf("select %s adapter resource: %v", tc.name, err)
			}
			selected := readUser()
			if !strings.Contains(selected, "- "+tc.locator) {
				t.Fatalf("selected user config lacks %q:\n%s", tc.locator, selected)
			}
			if readRepo() != string(repoConfig) {
				t.Fatal("direct adapter selection changed the repository layer")
			}
			if err := ToggleDirectPlaceResource(target, tc.entry, tc.kind, tc.rname, false); err != nil {
				t.Fatalf("deselect %s adapter resource: %v", tc.name, err)
			}
			deselected := readUser()
			if strings.Contains(deselected, tc.locator) {
				t.Fatalf("deselected user config still contains %q:\n%s", tc.locator, deselected)
			}
			if readRepo() != string(repoConfig) {
				t.Fatal("direct adapter deselection changed the repository layer")
			}
		})
	}
	// An unsupported scope stays refused: organization layers are not writable.
	orgTarget := config.LayerTarget{Source: config.Organization, StagedPath: filepath.Join(repo, "org.yaml"), DeclaringPath: filepath.Join(repo, "org.yaml")}
	if err := ToggleDirectPlaceResource(orgTarget, dirEntry, "invented-dir/mod", "dir-mod", true); err == nil {
		t.Fatal("organization layer accepted a direct adapter selection")
	}

	orgEntry := dirEntry
	orgEntry.Source = config.Organization
	userConfig := "apiVersion: agent-marketplace/v4\n" +
		"sources:\n  local: {directory: " + dirRoot + ", source_harness: factory}\n" +
		"resources:\n  local:\n    include:\n      - invented-dir.mod/dir-mod\n"
	if err := os.WriteFile(userConfigPath, []byte(userConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ToggleDirectPlaceResource(target, orgEntry, "invented-dir/mod", "dir-mod", false); err != nil {
		t.Fatalf("exclude organization-selected direct resource: %v", err)
	}
	updated, err := config.LoadRootConfigFromPath(userConfigPath)
	if err != nil {
		t.Fatalf("load user config after organization exclusion: %v", err)
	}
	var excluded, included bool
	for _, entry := range updated.Registries {
		for _, decision := range entry.V4Decisions {
			excluded = excluded || decision.Action == config.V4SelectionExclude &&
				decision.Exclusion == "invented-dir.mod/dir-mod"
			included = included || decision.Action == config.V4SelectionExplicit &&
				decision.Locator == "invented-dir.mod/dir-mod"
		}
	}
	if !excluded || included {
		t.Fatalf("user decisions after deselecting inherited resource = %#v, want only the exact exclusion", updated.Registries)
	}
}
