package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/cache"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
)

func TestWithDirectSourceRootCloses(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := newPlaceGitRepo(t)
	if err := os.MkdirAll(filepath.Join(repo, "nested-registry"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "nested-registry", "manifest.yaml"), []byte("fixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	placeFixtureGit(t, repo, "add", ".")
	placeFixtureGit(t, repo, "commit", "-m", "add nested registry")
	origin := mustCanonicalGitURL(t, repo)
	commit, err := lockfile.ParseGitOID("sha1:" + gitCommitForTest(t, repo))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cache.AcquireExactGit(origin, origin, commit); err != nil {
		t.Fatalf("acquire direct source snapshot: %v", err)
	}
	entry := config.RegistryEntry{
		URL: origin, Ref: "main", Path: "nested-registry",
		V4Kind: config.V4SourceGit, Source: config.UserPersonal,
	}
	lock := &lockfile.Document{
		APIVersion: lockfile.APIVersionV2,
		Scope:      lockfile.ScopeUser,
		Registries: []lockfile.GitRegistry{lockfile.NewGitRegistry(origin, entry.Ref, commit)},
	}
	evidence := config.Evidence{}
	evidence.Locks[config.UserPersonal] = lock

	before := directSourceDescriptorCount(t)
	var scoped *fsboundary.Dir
	if err := withDirectSourceRoot(context.Background(), entry, evidence, func(root *fsboundary.Dir) error {
		scoped = root
		_, _, err := root.ReadFile("manifest.yaml", 1024)
		return err
	}); err != nil {
		t.Fatalf("read scoped direct source: %v", err)
	}
	if scoped == nil {
		t.Fatal("direct source callback did not receive a scoped root")
	}
	if after := directSourceDescriptorCount(t); after != before {
		t.Fatalf("open descriptor count after scoped read = %d, want unchanged from %d", after, before)
	}
}

func TestListAdapterResourcesWithoutEnabledTargets(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := newPlaceGitRepo(t)
	for path, data := range map[string]string{
		"nested-registry/resources/invented-git/mod/git-extra/agent-marketplace.yaml": "fixture\n",
		"nested-registry/resources/invented-git/mod/git-extra/payload/guide.md":       "unselected extra\n",
	} {
		full := filepath.Join(repo, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	placeFixtureGit(t, repo, "add", ".")
	placeFixtureGit(t, repo, "commit", "-m", "add git adapter resource")
	origin := mustCanonicalGitURL(t, repo)
	commit, err := lockfile.ParseGitOID("sha1:" + gitCommitForTest(t, repo))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cache.AcquireExactGit(origin, origin, commit); err != nil {
		t.Fatalf("acquire direct source snapshot: %v", err)
	}
	gitEntry := config.RegistryEntry{
		URL: origin, Ref: "main", Path: "nested-registry",
		V4Kind: config.V4SourceGit, Source: config.UserPersonal,
		V4PlaceRequests: []config.V4ResourceRequest{
			{Kind: "adapter", Name: "invented-git"},
		},
	}
	hostedURL := "https://market.example"
	cfg := &config.Config{
		Registries: []config.RegistryEntry{gitEntry},
		Marketplaces: []config.MarketplaceEntry{{
			URL: hostedURL, Source: config.Organization,
			Resources: []config.MarketplaceResourcePin{
				{RegistrySlug: "tools", Kind: "invented-git/mod", Name: "hosted-mod", InstalledName: "hosted-renamed"},
				{RegistrySlug: "tools", Kind: "invented-git/mod", Name: "hosted-skip"},
				{RegistrySlug: "tools", Kind: "skill", Name: "plain-skill"},
			},
		}},
		MarketplaceExclusions: []config.MarketplaceExclusion{{
			URL: hostedURL, Locator: "tools/invented-git.mod/hosted-skip", Source: config.Organization,
		}},
	}
	evidence := config.Evidence{}
	evidence.Locks[config.UserPersonal] = &lockfile.Document{
		APIVersion: lockfile.APIVersionV2,
		Scope:      lockfile.ScopeUser,
		Registries: []lockfile.GitRegistry{lockfile.NewGitRegistry(origin, gitEntry.Ref, commit)},
	}
	// No enabled targets: read inventory still opens cached Git evidence and
	// preserves scoped hosted configured selections.
	resolved := ResolveResult{placeConfig: cfg, placeEvidence: evidence}
	listings, err := resolved.ListAdapterResources(context.Background())
	if err != nil {
		t.Fatalf("list adapter resources: %v", err)
	}
	byName := make(map[string]AdapterResourceListing, len(listings))
	for _, listing := range listings {
		byName[listing.Kind+"/"+listing.Name] = listing
	}
	extra, ok := byName["invented-git/mod/git-extra"]
	if !ok || extra.Selected {
		t.Fatalf("cached Git git-extra listing = %#v, want available and unselected", extra)
	}
	hosted, ok := byName["invented-git/mod/hosted-renamed"]
	if !ok || !hosted.Selected || hosted.Source != hostedURL {
		t.Fatalf("scoped hosted configured pin listing = %#v, want selected with source %q", hosted, hostedURL)
	}
	for _, absent := range []string{"invented-git/mod/hosted-skip", "skill/plain-skill"} {
		if listing, ok := byName[absent]; ok {
			t.Fatalf("unexpected listing %q: %#v", absent, listing)
		}
	}
}

func TestListAdapterResourcesPreserveDirectIdentityAndOrganizationOwner(t *testing.T) {
	const sourceURL = "https://example.invalid/direct.git"
	const kind = "herdr-app/mod"
	const name = "toggle-grid"
	entry := func(source config.Source, ref, path string, sourceKind config.V4SourceKind) config.RegistryEntry {
		return config.RegistryEntry{
			URL: sourceURL, Ref: ref, Path: path, V4Kind: sourceKind, Source: source,
			V4PlaceRequests: []config.V4ResourceRequest{{Kind: kind, Name: name}},
		}
	}
	user := entry(config.UserPersonal, "main", "registry", config.V4SourceGit)
	organization := user
	organization.Source = config.Organization
	organization.URL = strings.TrimSuffix(sourceURL, ".git")
	alternateRef := entry(config.UserPersonal, "release", "registry", config.V4SourceGit)
	alternatePath := entry(config.UserPersonal, "main", "nested", config.V4SourceGit)
	alternateKind := entry(config.UserPersonal, "main", "registry", config.V4SourceDirectory)

	resolved := ResolveResult{placeConfig: &config.Config{
		Registries: []config.RegistryEntry{user, organization, alternateRef, alternatePath, alternateKind},
	}}
	listings, err := resolved.ListAdapterResources(context.Background())
	if err != nil {
		t.Fatalf("list adapter resources: %v", err)
	}
	if len(listings) != 4 {
		t.Fatalf("direct resource identities = %d, want 4: %#v", len(listings), listings)
	}

	foundOrganization, foundRef, foundPath, foundKind := false, false, false, false
	for _, listing := range listings {
		if listing.Source != sourceURL || listing.Registry == nil || !listing.Selected {
			t.Fatalf("direct source listing lost its display source, registry, or selection: %#v", listing)
		}
		registry := listing.Registry
		switch {
		case registry.Ref == "main" && registry.Path == "registry" && registry.V4Kind == config.V4SourceGit:
			foundOrganization = registry.Source == config.Organization && registry.URL == organization.URL
		case registry.Ref == "release" && registry.Path == "registry" && registry.V4Kind == config.V4SourceGit:
			foundRef = true
		case registry.Ref == "main" && registry.Path == "nested" && registry.V4Kind == config.V4SourceGit:
			foundPath = true
		case registry.Ref == "main" && registry.Path == "registry" && registry.V4Kind == config.V4SourceDirectory:
			foundKind = true
		}
	}
	if !foundOrganization || !foundRef || !foundPath || !foundKind {
		t.Fatalf("direct identity/provenance cases = organization %t, ref %t, path %t, source kind %t; listings %#v",
			foundOrganization, foundRef, foundPath, foundKind, listings)
	}
	wantOrder := []struct {
		ref, path string
		kind      config.V4SourceKind
	}{
		{ref: "main", path: "nested", kind: config.V4SourceGit},
		{ref: "main", path: "registry", kind: config.V4SourceDirectory},
		{ref: "main", path: "registry", kind: config.V4SourceGit},
		{ref: "release", path: "registry", kind: config.V4SourceGit},
	}
	for i, want := range wantOrder {
		registry := listings[i].Registry
		if registry == nil || registry.Ref != want.ref || registry.Path != want.path || registry.V4Kind != want.kind {
			t.Fatalf("listing %d = %#v, want ref/path/kind %q/%q/%q", i, listings[i], want.ref, want.path, want.kind)
		}
	}
}

func directSourceDescriptorCount(t *testing.T) int {
	t.Helper()
	directory, err := os.Open("/dev/fd")
	if err != nil {
		t.Fatalf("read open descriptors: %v", err)
	}
	names, readErr := directory.Readdirnames(-1)
	closeErr := directory.Close()
	if readErr != nil || closeErr != nil {
		t.Fatalf("enumerate open descriptors: %v %v", readErr, closeErr)
	}
	return len(names)
}
