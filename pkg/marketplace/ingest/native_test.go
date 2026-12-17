package ingest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/config"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

const nativeOperator = `apiVersion: agent-marketplace.io/marketplace/v1
instance: {id: native-test, name: Native Test, canonical_url: https://marketplace.test}
storage: {metadata: {driver: sqlite, dsn: /tmp/native-test.db}, blobs: {driver: filesystem, path: /tmp/native-test-blobs}}
registries:
  - id: src-test
    slug: example-source
    origin: https://git.example.com/tools.git
    ref: main
    acquisition: mirror
    license: MIT
    roots: [{path: ., source_adapter: invented-app}]
    adapter_assessments: {invented-app: adapters/invented-app.yaml}
`

const syntheticIngest = `kinds:
  mod:
    deliver: place
    into: [mods/]
    support_files: [tool-index.txt]
    verify: initial-load
    ingest:
      - marker: "*/*/entry.txt"
        name: directory
        into: mods/{name}/
        files: [{source_path: index.txt, destination_path: tool-index.txt}]
`

// spec: native-adapter-ingestion/independent-adapter-declares-a-native-layout
// spec: marketplace-runtime-configuration/native-root-contains-nested-skills
// spec: marketplace-runtime-configuration/rule-change-at-the-same-commit
func TestNativeMirrorIngestion(t *testing.T) {
	cfg, err := config.ParseConfig([]byte(nativeOperator))
	if err != nil {
		t.Fatal(err)
	}
	repo := createIngestRepo(t)
	profile := checkoutProfileYAML[:strings.Index(checkoutProfileYAML, "kinds:")] + syntheticIngest
	const profilePath = "adapters/invented-app.yaml"
	for name, raw := range map[string]string{
		profilePath:                        profile,
		"adapters/refusal.yaml":            strings.Replace(profile, "mods/{name}/", "blocked/{name}/", 1),
		"components/example/entry.txt":     "original payload\n",
		"components/example/index.txt":     "original index\n",
		".agents/skills/embedded/SKILL.md": "---\nname: embedded\ndescription: Not an entry in this catalog\n---\n",
		"install.sh":                       "#!/bin/sh\nprintf ran > installed\n",
	} {
		writeAssessmentProfileFile(t, filepath.Join(repo, name), []byte(raw))
	}
	commitAllIngestRepo(t, repo, "native fixture")
	writeAssessmentProfileFile(t, filepath.Join(repo, ".git/hooks/entry.txt"), []byte("checkout metadata\n"))
	writeAssessmentProfileFile(t, filepath.Join(repo, ".git/hooks/index.txt"), []byte("checkout metadata\n"))
	writeAssessmentProfileFile(t, filepath.Join(repo, "components/.GiT/entry.txt"), []byte("nested Git metadata\n"))
	commit, err := repoCommit(repo)
	if err != nil {
		t.Fatal(err)
	}
	registry := assessmentBindingRegistry()
	rc := cfg.Registries[0]
	registry.Roots = nil
	for _, root := range rc.Roots {
		registry.Roots = append(registry.Roots, store.RegistryRoot(root))
	}
	revision, err := BuildRegistryRevision(t.Context(), cfg, "mp-test", registry, repo, commit)
	if err != nil {
		t.Fatal(err)
	}
	if got := packageAssessmentIdentities(t, revision); len(got) != 1 || got["invented-app/mod/example"].TargetID != "invented-app" {
		t.Fatalf("assessments = %#v", got)
	}
	for _, item := range revision.Assessments {
		if item.HostPackageIdentity == nil {
			continue
		}
		expected, err := targetprofile.BuildBinding(item.HostPackageIdentity.ProfileIdentity, []targetprofile.PackageFile{
			{SourcePath: "entry.txt", DestinationPath: "mods/example/entry.txt", Mode: 0o644, Bytes: []byte("original payload\n")},
			{SourcePath: "index.txt", DestinationPath: "tool-index.txt", Mode: 0o644, Bytes: []byte("original index\n")},
		})
		if err != nil || *item.HostPackageIdentity != expected {
			t.Fatalf("unexpected mapped package: %#v, %v", item.HostPackageIdentity, err)
		}
	}
	for _, item := range revision.Resources {
		if item.Coordinate.Kind != "invented-app/mod" && item.Coordinate.Kind != "adapter" {
			t.Fatalf("unexpected resource from native root: %#v", item.Coordinate)
		}
	}
	for file, want := range map[string]string{"components/example/entry.txt": "original payload\n", profilePath: profile} {
		got, err := os.ReadFile(filepath.Join(repo, file))
		if err != nil || string(got) != want {
			t.Fatalf("%s changed: %q (%v)", file, got, err)
		}
	}
	if _, err := os.Stat(filepath.Join(repo, "installed")); !os.IsNotExist(err) {
		t.Fatalf("installer sentinel: %v", err)
	}
	cfg, err = config.ParseConfig([]byte(strings.Replace(nativeOperator, profilePath, "adapters/refusal.yaml", 1)))
	if err != nil {
		t.Fatal(err)
	}
	_, err = BuildRegistryRevision(t.Context(), cfg, "mp-test", registry, repo, commit)
	if err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("changed rules must refuse the disallowed mapping: %v", err)
	}
}

// spec: native-adapter-ingestion/existing-curated-selection-is-unchanged
func TestNativeFilesDoNotChangeCuratedSelection(t *testing.T) {
	repo, _, _, _ := targetProfileAssessmentRepo(t, "curated")
	cfg := parseTargetProfileAssessmentConfig(t, "adapters/invented-app.yaml")
	registry := assessmentBindingRegistry()
	before, err := repoCommit(repo)
	if err != nil {
		t.Fatal(err)
	}
	a, err := BuildRegistryRevision(t.Context(), cfg, "mp-test", registry, repo, before)
	if err != nil {
		t.Fatal(err)
	}
	writeAssessmentProfileFile(t, filepath.Join(repo, ".agents/components/native/entry.txt"), []byte("native input"))
	commitAllIngestRepo(t, repo, "native file beside curated package")
	after, err := repoCommit(repo)
	if err != nil {
		t.Fatal(err)
	}
	b, err := BuildRegistryRevision(t.Context(), cfg, "mp-test", registry, repo, after)
	if err != nil {
		t.Fatal(err)
	}
	bindings := func(rev Revision) map[string]targetprofile.Binding {
		got := make(map[string]targetprofile.Binding)
		for _, item := range rev.Assessments {
			if item.HostPackageIdentity != nil {
				got[item.Coordinate.Name] = *item.HostPackageIdentity
			}
		}
		return got
	}
	first, second := bindings(a), bindings(b)
	if len(first) != 1 || len(second) != 1 || first["curated"] != second["curated"] || first["curated"].DeliveryMappingDigest == "" {
		t.Fatalf("curated mapping changed: %#v vs %#v", first, second)
	}
}

// spec: marketplace-runtime-configuration/invalid-or-conflicting-selection
func TestNativeMirrorSelectorRefusals(t *testing.T) {
	for label, raw := range map[string]string{
		"index-only": strings.Replace(nativeOperator, "acquisition: mirror", "acquisition: index-only", 1),
		"no binding": strings.Replace(nativeOperator, "    adapter_assessments: {invented-app: adapters/invented-app.yaml}\n", "", 1),
		"harness":    strings.Replace(nativeOperator, "source_adapter: invented-app", "source_adapter: invented-app, source_harness: claude", 1),
	} {
		t.Run(label, func(t *testing.T) {
			_, err := config.ParseConfig([]byte(raw))
			if err == nil || !strings.Contains(err.Error(), "source_adapter") || strings.Contains(err.Error(), "field source_adapter not found") {
				t.Fatalf("want a native selector conflict, got %v", err)
			}
		})
	}
}
