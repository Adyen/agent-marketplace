package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
)

// spec: target-profile-place/direct-aggregate-fragments-are-not-whole-file-collisions
func TestInspectPlaceDestinationCollisionsIgnoresAggregateFragments(t *testing.T) {
	fixture := newApprovedPlaceAggregateFixture(t)
	if err := os.WriteFile(filepath.Join(fixture.root, "keys.json"),
		[]byte(`{"global":{"user":{"key":"alt+u"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	regularPath := "mods/review-mod/guide.md"
	if err := os.MkdirAll(filepath.Dir(filepath.Join(fixture.root, regularPath)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixture.root, regularPath), []byte("unmanaged file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	aggregate := resolvedPlacePackageKindForPublish(t, fixture, "invented-app/shortcuts", "review-shortcuts",
		[]targetprofile.PackageFile{placePublishAggregateFile("keys", []byte(`{"global":{"review":{"key":"alt+r"}}}`))})
	regular := resolvedPlacePackageKindForPublish(t, fixture, "invented-app/mod", "review-mod",
		[]targetprofile.PackageFile{{
			SourcePath: "payload/guide.md", DestinationPath: regularPath,
			Mode: 0o644, Bytes: []byte("managed candidate\n"),
		}})
	collisions, err := inspectPlaceDestinationCollisions(context.Background(), fixture.root, fixture.state,
		"invented-app", []marketplace.ResolvedPlacePackage{aggregate, regular})
	if err != nil {
		t.Fatal(err)
	}
	if len(collisions) != 1 || collisions[0].Name != "review-mod" || collisions[0].DestinationPath != regularPath {
		t.Fatalf("whole-file collisions = %#v, want only the regular-file control at %s", collisions, regularPath)
	}
}

// spec: target-profile-place/direct-aggregate-fragments-are-not-whole-file-collisions
func TestResolveDirectPlacePackagesRetainsAggregateMetadata(t *testing.T) {
	profile, identity, err := targetprofile.BuiltinProfile("herdr-app")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	packageRoot := filepath.Join(root, "resources", "herdr-app", "shortcuts", "review-shortcuts")
	if err := os.MkdirAll(filepath.Join(packageRoot, "payload"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packageRoot, "agent-marketplace.yaml"), []byte(
		`{adapter_id: herdr-app, kind: herdr-app/shortcuts, name: review-shortcuts, fragments: [{aggregate: keys, source_path: keys.json}]}`,
	), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packageRoot, "payload", "keys.json"),
		[]byte(`{"global":{"review-shortcut":{"key":"alt+s"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Registries: []config.RegistryEntry{{
		Source: config.UserPersonal, V4Kind: config.V4SourceDirectory, URL: root,
		V4PlaceRequests: []config.V4ResourceRequest{{
			Kind: "herdr-app/shortcuts", Name: "review-shortcuts", Locator: "herdr-app.shortcuts/review-shortcuts",
		}},
	}}}
	resolved, err := resolveDirectPlacePackages(t.Context(), cfg, config.Evidence{},
		map[targetprofile.Identity][]byte{identity: profile})
	if err != nil {
		t.Fatal(err)
	}
	if len(resolved) != 1 || len(resolved[0].Files) != 1 ||
		resolved[0].Files[0].Aggregate != "keys" || resolved[0].Files[0].DestinationPath != "keys.json" {
		t.Fatalf("resolved direct aggregate package = %#v", resolved)
	}
}
