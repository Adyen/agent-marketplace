package ingest

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/fsblob"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/sqlite"
)

// spec: marketplace-publication/nested-factory-catalog
// spec: marketplace-publication/standalone-selection-from-a-factory-package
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
			{"name":"malformed","source":"./development/plugins/malformed"},
			{"name":"golden-path","source":"./development/plugins/golden-path"},
			{"name":"escape","source":"../../outside"}
		]
	}`)
	write(packagePath+".factory-plugin/plugin.json", `{"name":"golden-path","version":"1.0.0","license":"MIT"}`)
	write(packagePath+"skills/research/SKILL.md", "---\nname: research\ndescription: Research\n---\nResearch instructions\n")
	write(packagePath+"mcp.json", `{"mcpServers":{"docs":{"command":"node"}}}`)
	write(packagePath+"collections/onboarding/COLLECTION.yaml", "name: onboarding\nversion: 1.0.0\nresources:\n  - kind: mcp\n    name: docs\n  - kind: skill\n    name: research\n")
	write(packagePath+"resources/notes.txt", "Reviewed notes")
	write(packagePath+"SKILL.md", "Package notes")
	write(packagePath+".mcp.json", `{"mcpServers":{}}`)
	write(".agents/teams/development/plugins/malformed/.factory-plugin/plugin.json", `{"name":false}`)
	write("outside/.factory-plugin/plugin.json", `{"name":"escape"}`)
	write("other/.factory-plugin/marketplace.json", `{"name":"other","plugins":[
		{"name":"refused","source":"./refused","strict":"no"}
	]}`)
	write("other/refused/.factory-plugin/plugin.json", `{"name":"refused"}`)
	write("other/refused/skills/hidden/SKILL.md", "---\nname: hidden\ndescription: Hidden member\n---\nPrivate\n")
	commitAllIngestRepo(t, dir, "nested Factory catalog")
	source := store.Registry{
		ID: "src-test", Slug: "example-source", Ref: "main", Origins: []string{"file://" + dir},
		Acquisition: store.AcquisitionMirror, License: "MIT",
		Roots: []store.RegistryRoot{{Path: ".agents", SourceHarness: "factory"}, {Path: "other", SourceHarness: "factory"}},
	}
	build := func(ctx context.Context) (Revision, error) {
		return BuildRegistryRevision(ctx, testConfig(t, dir), "mp-test", source, dir, mustRepoCommit(t, dir))
	}
	first, err := build(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	meta := sqlite.New(":memory:")
	if err := meta.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = meta.Close() }()
	if err := meta.PutMarketplace(t.Context(), store.Marketplace{ID: "mp-test", Name: "Test", CanonicalURL: "https://example.invalid"}); err != nil {
		t.Fatal(err)
	}
	if err := meta.PutRegistry(t.Context(), source); err != nil {
		t.Fatal(err)
	}
	pub := store.RegistryRevisionPublication{
		Occurrence:          first.Occurrence,
		Resources:           first.Resources,
		ResourceOccurrences: first.ResourceOccurrences,
		Assessments:         first.Assessments,
		Collections:         first.Collections,
		ManifestPayload:     first.ManifestPayload,
		ExtraBlobs:          append(append([]store.BlobUpload(nil), first.ExtraBlobs...), first.CollectionManifests...),
		InspectionBlobs:     first.InspectionBlobs,
	}
	if err := store.PublishRegistryRevision(t.Context(), meta, fsblob.New(t.TempDir()), pub); err != nil {
		t.Fatalf("publish Factory catalog revision: %v", err)
	}
	want := map[string]bool{
		"plugin/golden-path": false, "skill/review": false, "collection/defaults": false,
		"skill/research": false, "mcpserver/docs": false, "collection/onboarding": false,
	}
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
	for _, name := range []string{"malformed", "escape", "refused"} {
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
	assets := slices.Collect(maps.Values(archive.Assets))
	for _, notes := range []string{"Reviewed notes", "Package notes"} {
		if !slices.ContainsFunc(assets, func(body []byte) bool { return string(body) == notes }) {
			t.Fatalf("verified package archive omitted %q", notes)
		}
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

	t.Run("source generation conflict", func(t *testing.T) {
		const invalidEntryCode = "marketplace.ingest.invalid-factory-catalog-entry"
		previousLogger := slog.Default()
		t.Cleanup(func() { slog.SetDefault(previousLogger) })
		var replaced bool
		slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{
			ReplaceAttr: func(_ []string, attr slog.Attr) slog.Attr {
				if !replaced && attr.Key == "code" && attr.Value.String() == invalidEntryCode {
					if err := os.Rename(filepath.Join(dir, ".agents"), filepath.Join(dir, "captured-agents")); err != nil {
						t.Fatal(err)
					}
					if err := os.MkdirAll(filepath.Join(dir, filepath.FromSlash(packagePath)), 0o755); err != nil {
						t.Fatal(err)
					}
					replaced = true
				}
				return attr
			},
		})))

		rev, err := build(t.Context())
		if !errors.Is(err, fsboundary.ErrGenerationConflict) {
			t.Errorf("publication with a replaced source returned %v, want generation conflict", err)
		}
		for _, d := range rev.Diagnostics {
			if d.Code == invalidEntryCode && strings.Contains(d.Message, "golden-path") {
				t.Errorf("source generation conflict was downgraded to an invalid-entry warning: %+v", d)
			}
		}
	})
}
