package ingest

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/config"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

// spec: marketplace-runtime-configuration/registry-level-binding-assesses-all-matching-target-packages-with-exact-digests
// spec: marketplace-runtime-configuration/invalid-or-missing-registry-level-profile-binding-fails-closed
func TestTargetProfileAssessmentBindings(t *testing.T) {
	repo, wantIdentity, explicitIdentity, commit := targetProfileAssessmentRepo(t, "one", "two")
	registry := assessmentBindingRegistry()
	cfg := parseTargetProfileAssessmentConfig(t, "profiles/invented-app.yaml")

	revision, err := BuildRegistryRevision(t.Context(), cfg, "mp-test", registry, repo, commit)
	if err != nil {
		t.Fatalf("BuildRegistryRevision() with registry path binding: %v", err)
	}
	if got := packageAssessmentIdentities(t, revision); len(got) != 2 ||
		got["invented-app/mod/one"] != wantIdentity || got["invented-app/mod/two"] != wantIdentity {
		t.Fatalf("discovered package assessment identities = %#v, want both packages bound to %#v", got, wantIdentity)
	}
	paths, err := PlaceCheckoutPaths(cfg, registry)
	if err != nil {
		t.Fatalf("PlaceCheckoutPaths(): %v", err)
	}
	if !slices.Equal(paths, []string{"packages/invented-app", "profiles/invented-app.yaml"}) {
		t.Fatalf("PlaceCheckoutPaths() = %q, want target package root and profile path", paths)
	}
	invalidPathConfig := parseTargetProfileAssessmentConfig(t, "../profiles/invented-app.yaml")
	if _, err := PlaceCheckoutPaths(invalidPathConfig, registry); err == nil ||
		!strings.Contains(err.Error(), `registry "src-test"`) ||
		!strings.Contains(err.Error(), `target "invented-app"`) ||
		!strings.Contains(err.Error(), "marketplace.profile.unavailable") {
		t.Fatalf("PlaceCheckoutPaths() error = %v, want registry/target path refusal", err)
	}

	t.Run("single explicit coordinate overrides default", func(t *testing.T) {
		oneRepo, _, explicit, oneCommit := targetProfileAssessmentRepo(t, "one")
		oneConfig := parseTargetProfileAssessmentConfig(t, "profiles/invented-app.yaml")
		oneConfig.HostPackageAssessmentProfiles = []config.HostPackageAssessmentProfile{{
			RegistryID: "src-test", Kind: "invented-app/mod", Name: "one", ProfileIdentity: explicit,
		}}
		got, err := BuildRegistryRevision(t.Context(), oneConfig, "mp-test", registry, oneRepo, oneCommit)
		if err != nil {
			t.Fatalf("BuildRegistryRevision() with explicit override: %v", err)
		}
		if identities := packageAssessmentIdentities(t, got); len(identities) != 1 ||
			identities["invented-app/mod/one"] != explicit {
			t.Fatalf("explicit assessment identities = %#v, want override %#v", identities, explicit)
		}
	})

	t.Run("pure target-package registry without coding-agent skills", func(t *testing.T) {
		pureRepo := createIngestRepo(t)
		if err := os.RemoveAll(filepath.Join(pureRepo, ".agents")); err != nil {
			t.Fatalf("remove .agents: %v", err)
		}
		writeAssessmentProfileFile(t, filepath.Join(pureRepo, "profiles", "invented-app.yaml"), []byte(checkoutProfileYAML))
		writeAssessmentBindingPackage(t, pureRepo, "invented-app", "mod", "solo")
		commitAllIngestRepo(t, pureRepo, "pure target package registry")
		pureCommit, err := repoCommit(pureRepo)
		if err != nil {
			t.Fatalf("repo commit: %v", err)
		}
		pureReg := store.Registry{
			ID: "src-test", Slug: "example-source", Ref: "main", Origins: []string{checkoutProfileOrigin},
			Acquisition: store.AcquisitionMirror, License: "MIT",
			Roots: []store.RegistryRoot{{Path: ".", SourceHarness: "claude"}},
		}
		got, err := BuildRegistryRevision(t.Context(), cfg, "mp-test", pureReg, pureRepo, pureCommit)
		if err != nil {
			t.Fatalf("BuildRegistryRevision() on pure target-package registry: %v", err)
		}
		if identities := packageAssessmentIdentities(t, got); len(identities) != 1 ||
			identities["invented-app/mod/solo"] != wantIdentity {
			t.Fatalf("pure registry assessment identities = %#v, want solo bound to %#v", identities, wantIdentity)
		}
	})

	t.Run("mixed effective identities are ambiguous", func(t *testing.T) {
		ambiguousConfig := cfg
		ambiguousConfig.HostPackageAssessmentProfiles = []config.HostPackageAssessmentProfile{{
			RegistryID: "src-test", Kind: "invented-app/mod", Name: "one", ProfileIdentity: explicitIdentity,
		}}
		_, err := BuildRegistryRevision(t.Context(), ambiguousConfig, "mp-test", registry, repo, commit)
		if err == nil || !strings.Contains(err.Error(), "marketplace.profile.selection-ambiguous") ||
			!strings.Contains(err.Error(), `registry "src-test"`) ||
			!strings.Contains(err.Error(), `target "invented-app"`) {
			t.Fatalf("BuildRegistryRevision() error = %v, want registry-scoped target ambiguity", err)
		}
	})

	for _, tc := range []struct {
		name, reference, profile, code string
	}{
		{"missing file", "profiles/missing.yaml", "", "marketplace.profile.unavailable"},
		{"mismatched target", "profiles/invented-app.yaml", strings.Replace(checkoutProfileYAML, "id: invented-app", "id: another-app", 1), "marketplace.profile.invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := createIngestRepo(t)
			if tc.profile != "" {
				writeAssessmentProfileFile(t, filepath.Join(repo, tc.reference), []byte(tc.profile))
				commitAllIngestRepo(t, repo, "invalid target profile assessment")
			}
			commit, err := repoCommit(repo)
			if err != nil {
				t.Fatalf("repo commit: %v", err)
			}
			cfg := parseTargetProfileAssessmentConfig(t, tc.reference)
			_, err = BuildRegistryRevision(t.Context(), cfg, "mp-test", registry, repo, commit)
			assertTargetProfileAssessmentFailure(t, err, tc.code)
		})
	}
}

func packageAssessmentIdentities(t *testing.T, revision Revision) map[string]targetprofile.Identity {
	t.Helper()
	got := make(map[string]targetprofile.Identity)
	for _, assessment := range revision.Assessments {
		if assessment.HostPackageIdentity == nil {
			continue
		}
		got[assessment.Coordinate.Kind+"/"+assessment.Coordinate.Name] =
			assessment.HostPackageIdentity.ProfileIdentity
	}
	return got
}

func assertTargetProfileAssessmentFailure(t *testing.T, err error, code string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), `registry "src-test"`) ||
		!strings.Contains(err.Error(), `target "invented-app"`) || !strings.Contains(err.Error(), code) {
		t.Fatalf("BuildRegistryRevision() error = %v, want registry/target diagnostic with %s", err, code)
	}
}

func assessmentBindingRegistry() store.Registry {
	return store.Registry{ID: "src-test", Slug: "example-source", Ref: "main", Origins: []string{checkoutProfileOrigin},
		Acquisition: store.AcquisitionMirror, License: "MIT",
		Roots: []store.RegistryRoot{{Path: ".agents", SourceHarness: "factory"}}}
}

func parseTargetProfileAssessmentConfig(t *testing.T, reference string) config.Config {
	t.Helper()
	raw := fmt.Sprintf(`apiVersion: agent-marketplace.io/marketplace/v1
instance: {id: assessment-test, name: Assessment Test, canonical_url: https://marketplace.test}
storage: {metadata: {driver: sqlite, dsn: /tmp/assessment-test.db}, blobs: {driver: filesystem, path: /tmp/assessment-test-blobs}}
registries: [{id: src-test, slug: example-source, origin: %q, ref: main, acquisition: mirror, license: MIT, roots: [{path: .agents, source_harness: factory}], target_profile_assessments: {invented-app: %q}}]
`, checkoutProfileOrigin, reference)
	cfg, err := config.ParseConfig([]byte(raw))
	if err != nil {
		t.Fatalf("config.ParseConfig(): %v", err)
	}
	return cfg
}

func writeAssessmentBindingPackage(t *testing.T, repo, targetID, localKind, name string) {
	t.Helper()
	dir := filepath.Join(repo, "packages", targetID, localKind, name)
	writeAssessmentProfileFile(t, filepath.Join(dir, "agent-marketplace.yaml"),
		[]byte(fmt.Sprintf("{target_id: %s, kind: %s/%s, name: %s, files: [{source_path: guide.md, destination_path: mods/%s/guide.md}]}",
			targetID, targetID, localKind, name, name)))
	writeAssessmentProfileFile(t, filepath.Join(dir, "payload", "guide.md"), []byte("Package "+name+"\n"))
}

func targetProfileAssessmentRepo(t *testing.T, packages ...string) (string, targetprofile.Identity, targetprofile.Identity, string) {
	t.Helper()
	repo := createIngestRepo(t)
	defaultProfile := []byte(checkoutProfileYAML)
	overrideProfile := []byte(strings.Replace(checkoutProfileYAML, "label: Invented App", "label: Override App", 1))
	writeAssessmentProfileFile(t, filepath.Join(repo, "profiles", "invented-app.yaml"), defaultProfile)
	writeAssessmentProfileFile(t, filepath.Join(repo, "profiles", "override.yaml"), overrideProfile)
	for _, name := range packages {
		writeAssessmentBindingPackage(t, repo, "invented-app", "mod", name)
	}
	commitAllIngestRepo(t, repo, "target profile assessment fixture")
	commit, err := repoCommit(repo)
	if err != nil {
		t.Fatalf("repo commit: %v", err)
	}
	defaultIdentity := checkoutAssessmentProfileIdentity(defaultProfile)
	overrideIdentity := checkoutAssessmentProfileIdentity(overrideProfile)
	overrideIdentity.SourceID = strings.Replace(checkoutProfileSourceID, "invented-app.yaml", "override.yaml", 1)
	return repo, defaultIdentity, overrideIdentity, commit
}
