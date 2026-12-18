package ingest

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

// spec: marketplace-publication/nested-factory-catalog
// spec: marketplace-publication/invalid-catalog-sibling
func TestBuildRegistryRevisionPublishesFactoryCatalogPackage(t *testing.T) {
	dir := createIngestRepo(t)
	const packagePath = ".agents/teams/development/plugins/golden-path/"
	write := func(path, body string) {
		t.Helper()
		name := filepath.Join(dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".agents/teams/.factory-plugin/marketplace.json", `{
		"name":"team",
		"plugins":[
			{"name":"golden-path","source":"./development/plugins/golden-path"},
			{"name":"malformed","source":"./development/plugins/malformed"},
			{"name":"escape","source":"../../outside"}
		]
	}`)
	write(packagePath+".factory-plugin/plugin.json", `{"name":"golden-path","version":"1.0.0","license":"MIT"}`)
	write(packagePath+"skills/private-member/SKILL.md", "---\nname: private-member\ndescription: Private member\n---\nPrivate instructions\n")
	write(packagePath+"resources/notes.txt", "Reviewed notes")
	write(".agents/teams/development/plugins/malformed/.factory-plugin/plugin.json", `{"name":false}`)
	write("outside/.factory-plugin/plugin.json", `{"name":"escape"}`)
	commitAllIngestRepo(t, dir, "nested Factory catalog")
	source := store.Registry{
		ID: "src-test", Slug: "example-source", Ref: "main", Origins: []string{"file://" + dir},
		Acquisition: store.AcquisitionMirror, License: "MIT",
		Roots: []store.RegistryRoot{{Path: ".agents", SourceHarness: "factory"}},
	}
	build := func(ctx context.Context) (Revision, error) {
		return BuildRegistryRevision(ctx, testConfig(t, dir), "mp-test", source, dir, mustRepoCommit(t, dir))
	}
	first, err := build(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"plugin/golden-path": false, "skill/review": false, "collection/defaults": false}
	for _, r := range first.Resources {
		key := r.Coordinate.Kind + "/" + r.Coordinate.Name
		if seen, ok := want[key]; seen || !ok {
			t.Errorf("unexpected publication %s", key)
		} else {
			want[key] = true
		}
	}
	for key, found := range want {
		if !found {
			t.Errorf("missing publication %s", key)
		}
	}
	for _, name := range []string{"malformed", "escape"} {
		found := false
		for _, d := range first.Diagnostics {
			if strings.Contains(d.Message, name) && !d.Error && !strings.Contains(d.Message, dir) {
				found = true
			}
		}
		if !found {
			t.Errorf("no safe diagnostic for %s: %+v", name, first.Diagnostics)
		}
	}
	if t.Failed() {
		return
	}
	before := resourceRevisionFor(t, first.Resources, "plugin")
	if before.ArchiveDigest == "" {
		t.Fatal("installable package has no archive")
	}
	archiveIndex := slices.IndexFunc(first.ExtraBlobs, func(blob store.BlobUpload) bool { return blob.Digest == before.ArchiveDigest })
	if archiveIndex < 0 {
		t.Fatal("publication did not stage the package archive")
	}
	archive, err := hccartifact.VerifyArchiveBytes(first.ExtraBlobs[archiveIndex].Data, string(before.ArchiveDigest))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(slices.Collect(maps.Values(archive.Assets)), func(body []byte) bool { return string(body) == "Reviewed notes" }) {
		t.Fatal("verified package archive omitted the bundled support bytes")
	}

	write(packagePath+"resources/notes.txt", "Unrecognized binary content: \xff\xe2")
	commitAllIngestRepo(t, dir, "change package support bytes")
	second, err := build(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	after := resourceRevisionFor(t, second.Resources, "plugin")
	if after.ContentDigest == before.ContentDigest {
		t.Fatal("modified package support bytes retained the old revision")
	}
	if !slices.ContainsFunc(second.Assessments, func(assessment store.ResourceAssessment) bool {
		return assessment.Coordinate == after.Coordinate && assessment.ContentDigest == after.ContentDigest &&
			assessment.Decision == store.AssessmentDecisionReject && slices.ContainsFunc(assessment.Findings, func(f store.Finding) bool {
			return f.Code == "marketplace.find.invalid-utf8" && f.Location != nil && f.Location.Path == "support/resources/notes.txt"
		})
	}) {
		t.Error("analysis did not reject the change to resources/notes.txt")
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := build(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled publication returned %v", err)
	}
}
