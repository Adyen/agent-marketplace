package ingest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Adyen/agent-marketplace/internal/catalog"
	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	hccir "github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/analyze"
	marketplaceapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	marketplaceartifact "github.com/Adyen/agent-marketplace/pkg/marketplace/artifact"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/config"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/inspection"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/fsblob"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/sqlite"
)

func TestBuildRegistryRevision(t *testing.T) {
	ctx := context.Background()
	repoDir := createIngestRepo(t)
	commit, err := repoCommit(repoDir)
	if err != nil {
		t.Fatalf("repo commit: %v", err)
	}

	cfg := testConfig(t, repoDir)
	source := store.Registry{
		ID:          store.RegistryID("src-test"),
		Slug:        "example-source",
		Ref:         "main",
		Origins:     []string{"file://" + repoDir},
		Acquisition: store.AcquisitionMirror,
		License:     "MIT",
		Roots: []store.RegistryRoot{
			{Path: ".agents", SourceHarness: "factory"},
		},
	}

	rev, err := BuildRegistryRevision(ctx, cfg, store.MarketplaceID("mp-test"), source, repoDir, commit)
	if err != nil {
		t.Fatalf("BuildRegistryRevision: %v", err)
	}

	if rev.ManifestDigest == "" {
		t.Fatalf("manifest digest should not be empty")
	}
	if len(rev.Resources) == 0 {
		t.Fatalf("expected resources")
	}

	var skill *store.ResourceRevision
	for i := range rev.Resources {
		if rev.Resources[i].Coordinate.Kind == "skill" && rev.Resources[i].Coordinate.Name == "review" {
			skill = &rev.Resources[i]
			break
		}
	}
	if skill == nil {
		t.Fatalf("expected skill/review resource revision")
	}
	if skill.ContentDigest == "" {
		t.Fatalf("skill content digest should not be empty")
	}
	if skill.ArchiveDigest == "" {
		t.Fatalf("skill archive digest should not be empty for mirror mode")
	}
	if skill.License != "MIT" {
		t.Fatalf("skill license = %q, want MIT", skill.License)
	}

	if rev.Occurrence.RegistryRevisionManifestDigest != rev.ManifestDigest {
		t.Fatalf("occurrence manifest digest mismatch")
	}
	if rev.Occurrence.Ref != source.Ref {
		t.Fatalf("occurrence ref = %q, want %q", rev.Occurrence.Ref, source.Ref)
	}
	for _, field := range []string{"registry_url", "ref", "path", repoDir} {
		if strings.Contains(string(rev.ManifestPayload), field) {
			t.Fatalf("registry revision manifest exposed %q: %s", field, rev.ManifestPayload)
		}
	}
}

func TestBuildRegistryRevisionRecursivelyIngestsNestedBundles(t *testing.T) {
	repoDir := createIngestRepo(t)
	for _, fixture := range []struct {
		plugin string
		name   string
	}{
		{plugin: "alpha", name: "skill-a"},
		{plugin: "teams/platform/beta", name: "skill-b"},
	} {
		skillDir := filepath.Join(repoDir, "plugins", fixture.plugin, "skills", fixture.name)
		if err := os.MkdirAll(skillDir, 0o755); err != nil {
			t.Fatal(err)
		}
		body := "---\nname: " + fixture.name + "\ndescription: Nested skill\nlicense: MIT\n---\nNested body.\n"
		if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	collectionDir := filepath.Join(repoDir, "plugins", "alpha", "collections", "nested-defaults")
	if err := os.MkdirAll(collectionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	collection := "name: nested-defaults\nversion: 1.0.0\nresources:\n  - name: skill-a\n    kind: skill\n"
	if err := os.WriteFile(filepath.Join(collectionDir, "COLLECTION.yaml"), []byte(collection), 0o644); err != nil {
		t.Fatal(err)
	}
	commit, err := repoCommit(repoDir)
	if err != nil {
		t.Fatalf("repo commit: %v", err)
	}
	source := store.Registry{
		ID:          "src-test",
		Slug:        "example-source",
		Ref:         "main",
		Origins:     []string{"file://" + repoDir},
		Acquisition: store.AcquisitionMirror,
		License:     "MIT",
		Roots:       []store.RegistryRoot{{Path: "plugins", SourceHarness: "claude"}},
	}

	rev, err := BuildRegistryRevision(context.Background(), testConfig(t, repoDir), "mp-test", source, repoDir, commit)
	if err != nil {
		t.Fatalf("BuildRegistryRevision: %v", err)
	}
	got := make(map[string]bool)
	for _, resource := range rev.Resources {
		got[resource.Coordinate.Kind+"/"+resource.Coordinate.Name] = true
	}
	for _, want := range []string{"skill/skill-a", "skill/skill-b", "collection/nested-defaults"} {
		if !got[want] {
			t.Errorf("missing recursively discovered resource %q: %v", want, got)
		}
	}
	foundCollection := false
	for _, occurrence := range rev.ResourceOccurrences {
		if occurrence.Coordinate.Kind == "collection" && occurrence.Coordinate.Name == "nested-defaults" &&
			occurrence.SourcePath == "plugins/alpha/collections/nested-defaults/COLLECTION.yaml" {
			foundCollection = true
		}
	}
	if !foundCollection {
		t.Fatalf("missing nested collection provenance in %#v", rev.ResourceOccurrences)
	}
}

func TestBuildRegistryRevisionRejectsNestedBundleDiagnostics(t *testing.T) {
	repoDir := createIngestRepo(t)
	skillDir := filepath.Join(repoDir, "plugins", "broken", "skills", "broken")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: [broken\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commit, err := repoCommit(repoDir)
	if err != nil {
		t.Fatalf("repo commit: %v", err)
	}
	source := store.Registry{
		ID:          "src-test",
		Slug:        "example-source",
		Ref:         "main",
		Origins:     []string{"file://" + repoDir},
		Acquisition: store.AcquisitionMirror,
		Roots:       []store.RegistryRoot{{Path: "plugins", SourceHarness: "claude"}},
	}

	_, err = BuildRegistryRevision(context.Background(), testConfig(t, repoDir), "mp-test", source, repoDir, commit)
	if !errors.Is(err, ErrNoValidResources) {
		t.Fatalf("BuildRegistryRevision error = %v", err)
	}
}

func TestBuildRegistryRevisionRejectsMissingRoot(t *testing.T) {
	repoDir := createIngestRepo(t)
	commit, err := repoCommit(repoDir)
	if err != nil {
		t.Fatalf("repo commit: %v", err)
	}
	source := store.Registry{
		ID:          "src-test",
		Slug:        "example-source",
		Ref:         "main",
		Origins:     []string{"file://" + repoDir},
		Acquisition: store.AcquisitionMirror,
		Roots:       []store.RegistryRoot{{Path: "missing", SourceHarness: "claude"}},
	}

	_, err = BuildRegistryRevision(context.Background(), testConfig(t, repoDir), "mp-test", source, repoDir, commit)
	if err == nil || !strings.Contains(err.Error(), `root path "missing" does not exist`) {
		t.Fatalf("BuildRegistryRevision error = %v", err)
	}
}

func TestBuildRegistryRevisionCarriesSourceProvenance(t *testing.T) {
	repoDir := createIngestRepo(t)
	commit := mustRepoCommit(t, repoDir)
	source := store.Registry{
		ID:          "src-test",
		Slug:        "example-source",
		Ref:         "main",
		Origins:     []string{"https://gitlab.example.test/group/resources.git"},
		Acquisition: store.AcquisitionMirror,
		License:     "MIT",
		Roots:       []store.RegistryRoot{{Path: ".agents", SourceHarness: "factory"}},
	}

	rev, err := BuildRegistryRevision(context.Background(), testConfig(t, repoDir), "mp-test", source, repoDir, commit)
	if err != nil {
		t.Fatalf("BuildRegistryRevision: %v", err)
	}
	if rev.Occurrence.SourceOrigin != source.Origins[0] {
		t.Fatalf("source origin = %q, want %q", rev.Occurrence.SourceOrigin, source.Origins[0])
	}

	wantPaths := map[string]string{
		"skill/review":        ".agents/skills/review/SKILL.md",
		"collection/defaults": ".agents/collections/defaults/COLLECTION.yaml",
	}
	for _, occurrence := range rev.ResourceOccurrences {
		key := occurrence.Coordinate.Kind + "/" + occurrence.Coordinate.Name
		want, relevant := wantPaths[key]
		if !relevant {
			continue
		}
		if occurrence.Commit != commit || occurrence.SourcePath != want {
			t.Fatalf("%s provenance = commit %q path %q, want commit %q path %q", key, occurrence.Commit, occurrence.SourcePath, commit, want)
		}
		delete(wantPaths, key)
	}
	if len(wantPaths) != 0 {
		t.Fatalf("missing provenance occurrences: %#v", wantPaths)
	}
}

func TestBuildRegistryRevisionWarnsAndKeepsFirstDuplicateAcrossRoots(t *testing.T) {
	ctx := context.Background()
	repoDir := createIngestRepo(t)
	commit, err := repoCommit(repoDir)
	if err != nil {
		t.Fatalf("repo commit: %v", err)
	}

	duplicatePath := filepath.Join(repoDir, ".agents-duplicate", "skills", "review", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(duplicatePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(duplicatePath, []byte("---\nname: review\ndescription: Duplicate review\nlicense: MIT\n---\nDifferent content.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := testConfig(t, repoDir)
	source := store.Registry{
		ID:          "src-test",
		Slug:        "example-source",
		Ref:         "main",
		Origins:     []string{"file://" + repoDir},
		Acquisition: store.AcquisitionMirror,
		License:     "MIT",
		Roots: []store.RegistryRoot{
			{Path: ".agents", SourceHarness: "factory"},
		},
	}
	baseline, err := BuildRegistryRevision(ctx, cfg, "mp-test", source, repoDir, commit)
	if err != nil {
		t.Fatalf("baseline BuildRegistryRevision: %v", err)
	}
	var wantDigest store.RevisionDigest
	for _, resource := range baseline.Resources {
		if resource.Coordinate.Kind == "skill" && resource.Coordinate.Name == "review" {
			wantDigest = resource.ContentDigest
		}
	}
	if wantDigest == "" {
		t.Fatal("baseline skill/review not found")
	}

	var logs bytes.Buffer
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previousLogger) })

	source.Roots = append(source.Roots, store.RegistryRoot{Path: ".agents-duplicate", SourceHarness: "factory"})
	rev, err := BuildRegistryRevision(ctx, cfg, "mp-test", source, repoDir, commit)
	if err != nil {
		t.Fatalf("BuildRegistryRevision: %v", err)
	}
	var gotDigests []store.RevisionDigest
	for _, resource := range rev.Resources {
		if resource.Coordinate.Kind == "skill" && resource.Coordinate.Name == "review" {
			gotDigests = append(gotDigests, resource.ContentDigest)
		}
	}
	if len(gotDigests) != 1 || gotDigests[0] != wantDigest {
		t.Fatalf("skill/review digests = %v, want first occurrence %s", gotDigests, wantDigest)
	}
	for _, want := range []string{"duplicate resource identity", "src-test", "skill/review", ".agents/skills/review/SKILL.md", ".agents-duplicate/skills/review/SKILL.md"} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("warning logs missing %q: %s", want, logs.String())
		}
	}
}

func TestBuildRegistryRevisionRejectsDuplicateAtSamePath(t *testing.T) {
	repoDir := createIngestRepo(t)
	commit, err := repoCommit(repoDir)
	if err != nil {
		t.Fatalf("repo commit: %v", err)
	}
	source := store.Registry{
		ID:          "src-test",
		Slug:        "example-source",
		Ref:         "main",
		Origins:     []string{"file://" + repoDir},
		Acquisition: store.AcquisitionMirror,
		License:     "MIT",
		Roots: []store.RegistryRoot{
			{Path: ".agents", SourceHarness: "factory"},
			{Path: ".agents", SourceHarness: "factory"},
		},
	}
	_, err = BuildRegistryRevision(context.Background(), testConfig(t, repoDir), "mp-test", source, repoDir, commit)
	if err == nil || !strings.Contains(err.Error(), `duplicate resource "skill/review" at ".agents/skills/review/SKILL.md"`) {
		t.Fatalf("BuildRegistryRevision error = %v", err)
	}
}

func TestMCPInspectionRedactsSecretsEverywhere(t *testing.T) {
	const (
		envSecret    = "mcp-env-secret-7f2a"
		headerSecret = "mcp-header-secret-91bd"
		argSecret    = "mcp-arg-secret-c4e8"
		oauthSecret  = "mcp-oauth-secret-d03c"
		urlSecret    = "mcp-url-secret-a62f"
	)
	mcp := hccir.NewMcpServerWithOptions(
		"hostile",
		"node --token "+argSecret,
		[]string{"--token", argSecret},
		map[string]string{"API_TOKEN": envSecret},
		nil,
		hccir.SourceRef{},
		hccir.WithMcpURL("https://mcp.example.invalid/server?access_token="+urlSecret),
		hccir.WithMcpTransport("streamable-http"),
		hccir.WithMcpHeaders(map[string]string{"Authorization": "Bearer " + headerSecret}),
		hccir.WithMcpOAuth("public-client", oauthSecret, "https://mcp.example.invalid/resource?token="+urlSecret),
	)
	report, err := analyze.NewEngine().Analyze(context.Background(), mcp, nil, analyze.DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	for _, finding := range report.Findings {
		for _, secret := range []string{envSecret, headerSecret, argSecret, oauthSecret, urlSecret} {
			if strings.Contains(finding.Message, secret) {
				t.Fatalf("MCP finding exposed hostile secret %q: %#v", secret, finding)
			}
		}
	}

	// Establish that the installation artifact intentionally retains the full
	// configuration; inspection must not accidentally reuse this payload.
	artifact, err := hccartifact.FromIR(mcp)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{envSecret, headerSecret, argSecret, oauthSecret, urlSecret} {
		if !strings.Contains(string(artifact.Payload), secret) {
			t.Fatalf("fixture artifact did not contain hostile secret %q", secret)
		}
	}

	primary, support := inspectionInput(mcp, marketplaceartifact.BuildResult{Artifact: artifact}, nil)
	projection, err := inspection.Build(
		store.ResourceCoordinate{Marketplace: "marketplace", Registry: "source-id", Kind: "mcpserver", Name: "hostile"},
		"sha256:"+strings.Repeat("a", 64), primary, support, 10, 4096, 8192,
	)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(primary), `"environment_keys":["API_TOKEN"]`) || !strings.Contains(string(primary), `"header_keys":["Authorization"]`) {
		t.Fatalf("redacted primary omitted safe keys: %s", primary)
	}
	if strings.Contains(string(primary), "node --token") || strings.Contains(string(primary), "argument_count") && strings.Contains(string(primary), argSecret) {
		t.Fatalf("redacted primary exposed argv: %s", primary)
	}
	assertNoMCPSecrets := func(where string, values ...[]byte) {
		t.Helper()
		for _, value := range values {
			text := string(value)
			for _, secret := range []string{envSecret, headerSecret, argSecret, oauthSecret, urlSecret} {
				if strings.Contains(text, secret) {
					t.Fatalf("%s exposed hostile MCP secret %q: %s", where, secret, text)
				}
			}
		}
	}
	assertNoMCPSecrets("inspection primary", primary)
	assertNoMCPSecrets("inspection manifest", projection.Payload)
	for digest, body := range projection.Bodies {
		assertNoMCPSecrets("inspection body "+digest, body)
	}

	ctx := context.Background()
	meta := sqlite.New(":memory:")
	if err := meta.Open(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = meta.Close() }()
	blobs := fsblob.New(t.TempDir())
	source := store.Registry{ID: "source-id", Slug: "source", Origins: []string{"https://example.invalid/repo"}, Ref: "main", Roots: []store.RegistryRoot{{Path: ".agents"}}, Acquisition: store.AcquisitionIndexOnly}
	if err := meta.PutRegistry(ctx, source); err != nil {
		t.Fatal(err)
	}
	if err := meta.PutMarketplace(ctx, store.Marketplace{ID: "marketplace", Name: "Test", CanonicalURL: "https://example.invalid"}); err != nil {
		t.Fatal(err)
	}
	for digest, body := range projection.Bodies {
		if err := blobs.Put(ctx, store.ArchiveDigest(digest), body); err != nil {
			t.Fatal(err)
		}
	}
	if err := blobs.Put(ctx, store.ArchiveDigest(projection.Manifest.ManifestDigest), projection.Payload); err != nil {
		t.Fatal(err)
	}
	revision := "sha256:" + strings.Repeat("a", 64)
	coord := store.ResourceCoordinate{Marketplace: "marketplace", Registry: source.ID, Kind: "mcpserver", Name: "hostile"}
	resource := store.ResourceRevision{Coordinate: coord, ContentDigest: store.RevisionDigest(revision)}
	commit := strings.Repeat("c", 40)
	manifestDigest := store.RevisionDigest("sha256:" + strings.Repeat("d", 64))
	assessment, err := store.FinalizeResourceAssessment(store.ResourceAssessment{Coordinate: coord, ContentDigest: resource.ContentDigest, AnalyzerVersion: analyze.AnalyzerVersionV1, PolicyDigest: store.PolicyDigest("sha256:" + strings.Repeat("b", 64)), Decision: store.AssessmentDecisionWarn, InspectionManifestDigest: store.RevisionDigest(projection.Manifest.ManifestDigest), AssessedAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	for _, put := range []func() error{
		func() error { return meta.PutResourceRevision(ctx, resource) },
		func() error {
			return meta.PutRegistryOccurrence(ctx, store.RegistryOccurrence{RegistryID: source.ID, Ref: source.Ref, Commit: commit, RegistryRevisionManifestDigest: manifestDigest, Acquisition: source.Acquisition, OccurredAt: time.Now().UTC()})
		},
		func() error {
			return meta.PutResourceOccurrence(ctx, store.ResourceOccurrence{Coordinate: coord, ContentDigest: resource.ContentDigest, Commit: commit, ManifestDigest: manifestDigest})
		},
		func() error { return meta.PutResourceAssessment(ctx, assessment) },
		func() error { return meta.SetCurrentResourceAssessment(ctx, assessment) },
	} {
		if err := put(); err != nil {
			t.Fatal(err)
		}
	}

	var logs bytes.Buffer
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(previousLogger)
	server := marketplaceapi.NewServer(config.Config{Instance: config.Instance{ID: "marketplace"}}, meta, blobs)
	httpServer := httptest.NewServer(server.PublicHandler())
	defer httpServer.Close()
	paths := []string{
		"/api/v1/resources/source/mcpserver/hostile/revisions/" + revision + "/inspection",
		"/api/v1/resources/source/mcpserver/hostile/revisions/" + revision + "/inspection/content",
		"/api/v1/resources/source/mcpserver/hostile/revisions/" + revision,
		"/api/v1/inspection/sha256/" + strings.TrimPrefix(projection.Manifest.ManifestDigest, "sha256:"),
		"/api/v1/content/sha256/" + strings.TrimPrefix(inspection.Digest(primary), "sha256:"),
	}
	for _, path := range paths {
		resp, err := http.Get(httpServer.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		data, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if readErr != nil {
			t.Fatal(readErr)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s status = %d, body = %s", path, resp.StatusCode, data)
		}
		assertNoMCPSecrets("API response "+path, data)
	}
	assertNoMCPSecrets("log values", logs.Bytes())
}

// spec: harness-compilation/gemini-marketplace-content-identity-stays-stable
func TestGeminiMCPHistoricalContentDigest(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "test", ".gemini")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	const settings = `{"mcpServers":{"demo":{"transport":"http","url":"https://gateway.example/demo/mcp","args":[],"env":{}}}}`
	if err := os.WriteFile(filepath.Join(root, "settings.json"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	registry := store.Registry{
		ID: "src", Slug: "source", Ref: "main", Origins: []string{"file://" + dir}, License: "MIT",
		Acquisition: store.AcquisitionIndexOnly, Roots: []store.RegistryRoot{{Path: "test", SourceHarness: "gemini"}},
	}
	rev, err := BuildRegistryRevision(t.Context(), testConfig(t, dir), "mp", registry, dir, "0123456789abcdef0123456789abcdef01234567")
	if err != nil {
		t.Fatal(err)
	}
	const attested = "sha256:86d95a5256264fd205736df0265b12599adae4a74afd0daac5798896a44aa253"
	if len(rev.Resources) != 1 || rev.Resources[0].ContentDigest != attested {
		t.Fatalf("rebuilt Gemini resource no longer matches the attested content: %v", rev.Resources)
	}
}

func TestBuildRegistryRevisionIndexOnly(t *testing.T) {
	ctx := context.Background()
	repoDir := createIngestRepo(t)
	commit, err := repoCommit(repoDir)
	if err != nil {
		t.Fatalf("repo commit: %v", err)
	}

	cfg := testConfig(t, repoDir)
	cfg.Policy.LicenseAllowlist = []string{"Apache-2.0"}
	source := store.Registry{
		ID:          store.RegistryID("src-test"),
		Slug:        "example-source",
		Ref:         "main",
		Origins:     []string{"file://" + repoDir},
		Acquisition: store.AcquisitionIndexOnly,
		License:     "MIT",
		Roots: []store.RegistryRoot{
			{Path: ".agents", SourceHarness: "factory"},
		},
	}

	rev, err := BuildRegistryRevision(ctx, cfg, store.MarketplaceID("mp-test"), source, repoDir, commit)
	if err != nil {
		t.Fatalf("BuildRegistryRevision: %v", err)
	}

	var skill *store.ResourceRevision
	for i := range rev.Resources {
		if rev.Resources[i].Coordinate.Kind == "skill" && rev.Resources[i].Coordinate.Name == "review" {
			skill = &rev.Resources[i]
			break
		}
	}
	if skill == nil {
		t.Fatalf("expected skill/review resource revision")
	}
	if skill.ArchiveDigest != "" {
		t.Fatalf("index-only resource should not have an archive digest")
	}
	key := "skill/review"
	if len(rev.ResourceArchives[key]) == 0 || rev.ResourceArchiveDigest[key] == "" {
		t.Fatalf("index-only revision should retain a local archive for consumer materialization")
	}
	if assessment := resourceAssessmentFor(t, rev.Assessments, "skill"); assessment.Decision != store.AssessmentDecisionReject {
		t.Fatalf("assessment decision = %q, want reject", assessment.Decision)
	}
}

func TestBuildRegistryRevisionCollection(t *testing.T) {
	ctx := context.Background()
	repoDir := createIngestRepo(t)
	commit, err := repoCommit(repoDir)
	if err != nil {
		t.Fatalf("repo commit: %v", err)
	}

	cfg := testConfig(t, repoDir)
	source := store.Registry{
		ID:          store.RegistryID("src-test"),
		Slug:        "example-source",
		Ref:         "main",
		Origins:     []string{"file://" + repoDir},
		Acquisition: store.AcquisitionMirror,
		License:     "MIT",
		Roots: []store.RegistryRoot{
			{Path: ".agents", SourceHarness: "factory"},
		},
	}

	rev, err := BuildRegistryRevision(ctx, cfg, store.MarketplaceID("mp-test"), source, repoDir, commit)
	if err != nil {
		t.Fatalf("BuildRegistryRevision: %v", err)
	}

	var collection *store.ResourceRevision
	var skill *store.ResourceRevision
	for i := range rev.Resources {
		r := &rev.Resources[i]
		if r.Coordinate.Kind == "collection" && r.Coordinate.Name == "defaults" {
			collection = r
		}
		if r.Coordinate.Kind == "skill" && r.Coordinate.Name == "review" {
			skill = r
		}
	}
	if skill == nil {
		t.Fatalf("expected skill/review resource revision")
	}
	if collection == nil {
		t.Fatalf("expected collection/defaults resource revision")
	}
	if collection.ContentDigest == "" {
		t.Fatalf("collection content digest should not be empty")
	}
	if collection.ArchiveDigest != "" {
		t.Fatalf("virtual collection must not have an archive digest: %q", collection.ArchiveDigest)
	}
	if collection.ContentDigest == "" || len(rev.CollectionManifests) != 1 {
		t.Fatalf("collection standalone publication = digest %q/archive %q, manifests %d", collection.ContentDigest, collection.ArchiveDigest, len(rev.CollectionManifests))
	}
	if len(rev.ExtraBlobs) != 3 || rev.ExtraBlobs[0].Digest == rev.CollectionManifests[0].Digest {
		t.Fatalf("collection publication should contain one leaf archive, its placeholder archive, and one standalone manifest: %#v", rev.ExtraBlobs)
	}
	if len(rev.CollectionManifests[0].Data) == 0 || rev.CollectionManifests[0].Data[0] != '{' || string(rev.CollectionManifests[0].Digest) != string(collection.ContentDigest) {
		t.Fatalf("collection manifest upload = digest %q/data prefix %q", rev.CollectionManifests[0].Digest, rev.CollectionManifests[0].Data)
	}
	if len(rev.Collections) != 1 || rev.Collections[0].ManifestDigest != collection.ContentDigest || len(rev.Collections[0].Members) != 1 {
		t.Fatalf("collection metadata = %#v", rev.Collections)
	}
	manifest, payload, err := marketplaceartifact.DecodeRegistryRevisionManifest(bytes.NewReader(rev.ManifestPayload))
	if err != nil {
		t.Fatalf("decode registry revision manifest: %v", err)
	}
	manifest.RevisionDigest = string(rev.ManifestDigest)
	if err := marketplaceartifact.VerifyRegistryRevisionManifest(manifest, payload); err != nil {
		t.Fatalf("verify registry revision manifest: %v", err)
	}
	for _, resource := range manifest.Resources {
		if resource.Kind == "collection" && resource.ArchiveDigest != "" {
			t.Fatalf("registry revision manifest exposed collection archive digest: %#v", resource)
		}
	}

	t.Run("resolved manifest validation failure is fatal", func(t *testing.T) {
		badSource := source
		badSource.ID = "not/a/route-token"
		_, err := BuildRegistryRevision(ctx, cfg, "mp-test", badSource, repoDir, commit)
		if err == nil || !strings.Contains(err.Error(), `build collection "defaults": validate collection manifest: leaves[0].registry_id`) {
			t.Fatalf("expected a fatal resolved manifest validation error, got %v", err)
		}
	})
	t.Run("projection failure is fatal", func(t *testing.T) {
		// The source files fit; the generated collection document does not.
		cfg.Policy.Limits.FileBytes = 256
		_, err := BuildRegistryRevision(ctx, cfg, "mp-test", source, repoDir, commit)
		if err == nil || !strings.Contains(err.Error(), `inspection projection for collection "defaults": primary content exceeds file limit`) {
			t.Fatalf("expected a fatal collection projection error, got %v", err)
		}
	})
}

func TestBuildRegistryRevisionNestedCollectionDeduplicatesLeavesAndRetainsPaths(t *testing.T) {
	repoDir := createIngestRepo(t)
	baseDir := filepath.Join(repoDir, ".agents", "collections", "base")
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "COLLECTION.yaml"), []byte(`name: base
resources:
  - name: review
    kind: skill
`), 0o644); err != nil {
		t.Fatal(err)
	}
	defaults := filepath.Join(repoDir, ".agents", "collections", "defaults", "COLLECTION.yaml")
	if err := os.WriteFile(defaults, []byte(`name: defaults
includes:
  - name: base
resources:
  - name: review
    kind: skill
`), 0o644); err != nil {
		t.Fatal(err)
	}
	commitAllIngestRepo(t, repoDir, "nested")

	source := store.Registry{ID: "src-test", Slug: "example-source", Ref: "main", Origins: []string{"file://" + repoDir}, Acquisition: store.AcquisitionMirror, License: "MIT", Roots: []store.RegistryRoot{{Path: ".agents", SourceHarness: "factory"}}}
	rev, err := BuildRegistryRevision(context.Background(), testConfig(t, repoDir), "mp-test", source, repoDir, mustRepoCommit(t, repoDir))
	if err != nil {
		t.Fatal(err)
	}
	if len(rev.Collections) != 2 {
		t.Fatalf("expected two collection revisions, got %#v", rev.Collections)
	}
	var rootDigest store.RevisionDigest
	for _, resource := range rev.Resources {
		if resource.Coordinate.Kind == "collection" && resource.Coordinate.Name == "defaults" {
			rootDigest = resource.ContentDigest
		}
	}
	if rootDigest == "" {
		t.Fatal("root collection revision missing")
	}
	var rootCollection store.CollectionRevision
	for _, collection := range rev.Collections {
		if collection.ID == string(rootDigest) {
			rootCollection = collection
			break
		}
	}
	if len(rootCollection.Includes) != 1 || rootCollection.Includes[0] != (store.ResourceCoordinate{
		Marketplace: "mp-test", Registry: "src-test", Kind: "collection", Name: "base",
	}) {
		t.Fatalf("collection revision direct includes = %#v, want base in the source registry", rootCollection.Includes)
	}
	var rootManifest []byte
	for _, upload := range rev.CollectionManifests {
		if store.RevisionDigest(upload.Digest) == rootDigest {
			rootManifest = upload.Data
		}
	}
	manifest, _, err := hccartifact.DecodeCollectionManifest(bytes.NewReader(rootManifest))
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.Includes) != 1 || manifest.Includes[0] != "base" {
		t.Fatalf("direct includes lost: %#v", manifest.Includes)
	}
	if len(manifest.Leaves) != 1 || len(manifest.Leaves[0].InclusionPaths) != 2 {
		t.Fatalf("deduplicated leaf paths = %#v", manifest.Leaves)
	}
}

// spec: marketplace-publication/reindex-publishes-valid-content-beside-invalid-resources
func TestBuildRegistryRevisionReportsInvalidCollectionsWithSafeDiagnostics(t *testing.T) {
	repoDir := createIngestRepo(t)
	for name, manifest := range map[string]string{
		"external-registry": "name: external-registry\nresources:\n  - name: review\n    registry: https://example.invalid/other.git\n",
		"external-ref":      "name: external-ref\nresources:\n  - name: review\n    ref: another-branch\n",
		"cycle-a":           "name: cycle-a\nincludes:\n  - name: cycle-b\n",
		"cycle-b":           "name: cycle-b\nincludes:\n  - name: cycle-a\n",
		"missing-member": `name: missing-member
resources:
  - name: absent-skill
`,
		"parent": `name: parent
includes:
  - name: missing-member
`,
	} {
		dir := filepath.Join(repoDir, ".agents", "collections", name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "COLLECTION.yaml"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	commitAllIngestRepo(t, repoDir, "invalid collections")

	source := store.Registry{
		ID:          "src-test",
		Slug:        "example-source",
		Ref:         "main",
		Origins:     []string{"file://" + repoDir},
		Acquisition: store.AcquisitionMirror,
		License:     "MIT",
		Roots:       []store.RegistryRoot{{Path: ".agents", SourceHarness: "factory"}},
	}
	rev, err := BuildRegistryRevision(context.Background(), testConfig(t, repoDir), "mp-test", source, repoDir, mustRepoCommit(t, repoDir))
	if err != nil {
		t.Fatalf("BuildRegistryRevision: %v", err)
	}
	want := map[string]bool{
		`Skipped collection "external-registry" at ".agents/collections/external-registry/COLLECTION.yaml": invalid collection: member references external registry/ref which is not supported`: false,
		`Skipped collection "external-ref" at ".agents/collections/external-ref/COLLECTION.yaml": invalid collection: member references external registry/ref which is not supported`:           false,
		`Skipped collection "cycle-a" at ".agents/collections/cycle-a/COLLECTION.yaml": invalid collection: cyclic collection reference`:                                                        false,
		`Skipped collection "cycle-b" at ".agents/collections/cycle-b/COLLECTION.yaml": invalid collection: cyclic collection reference`:                                                        false,
		`Skipped collection "missing-member" at ".agents/collections/missing-member/COLLECTION.yaml": invalid collection: member not found in registry`:                                         false,
		`Skipped collection "parent" at ".agents/collections/parent/COLLECTION.yaml": invalid collection: member not found in registry`:                                                         false,
	}
	for _, diagnostic := range rev.Diagnostics {
		if diagnostic.Code != invalidCollectionCode {
			continue
		}
		if diagnostic.Root != ".agents" || diagnostic.Error {
			t.Errorf("invalid collection diagnostic = %#v, want non-fatal .agents diagnostic", diagnostic)
			continue
		}
		if _, ok := want[diagnostic.Message]; !ok {
			t.Errorf("unexpected invalid collection diagnostic: %#v", diagnostic)
			continue
		}
		want[diagnostic.Message] = true
	}
	for message, found := range want {
		if !found {
			t.Errorf("missing invalid collection diagnostic %q", message)
		}
	}
	collection := resourceRevisionFor(t, rev.Resources, "collection")
	if len(rev.CollectionManifests) != 1 || len(rev.Collections) != 1 || collection.Coordinate.Name != "defaults" ||
		rev.Collections[0].ManifestDigest != collection.ContentDigest || rev.CollectionManifests[0].Digest != store.ArchiveDigest(collection.ContentDigest) {
		t.Fatalf("expected only the defaults collection and its manifest; got collections %+v and %d manifests", rev.Collections, len(rev.CollectionManifests))
	}
}

// spec: marketplace-publication/no-valid-resources-preserves-publication
func TestBuildRegistryRevisionWithOnlyInvalidCollectionsReturnsNoValidResources(t *testing.T) {
	repoDir := createIngestRepo(t)
	makeIngestRootCollectionOnly(t, repoDir)
	collectionPath := filepath.Join(repoDir, ".agents", "collections", "defaults", "COLLECTION.yaml")
	if err := os.WriteFile(collectionPath, []byte(`name: defaults
resources:
  - name: absent-skill
`), 0o644); err != nil {
		t.Fatal(err)
	}
	commitAllIngestRepo(t, repoDir, "only invalid collection")

	source := store.Registry{ID: "src-test", Slug: "example-source", Ref: "main", Origins: []string{"file://" + repoDir}, Acquisition: store.AcquisitionMirror, License: "MIT", Roots: []store.RegistryRoot{{Path: ".agents", SourceHarness: "factory"}}}
	_, err := BuildRegistryRevision(context.Background(), testConfig(t, repoDir), "mp-test", source, repoDir, mustRepoCommit(t, repoDir))
	if !errors.Is(err, ErrNoValidResources) {
		t.Fatalf("BuildRegistryRevision error = %v, want %v", err, ErrNoValidResources)
	}
}

// spec: marketplace-publication/ingest-cancellation-remains-fatal
func TestBuildRegistryRevisionCancellationRemainsFatalAfterInvalidManifestOmission(t *testing.T) {
	repoDir := createIngestRepo(t)
	makeIngestRootCollectionOnly(t, repoDir)
	collectionPath := filepath.Join(repoDir, ".agents", "collections", "defaults", "COLLECTION.yaml")
	if err := os.WriteFile(collectionPath, []byte("name: [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitAllIngestRepo(t, repoDir, "invalid collection manifest")

	source := store.Registry{ID: "src-test", Slug: "example-source", Ref: "main", Origins: []string{"file://" + repoDir}, Acquisition: store.AcquisitionMirror, License: "MIT", Roots: []store.RegistryRoot{{Path: ".agents", SourceHarness: "factory"}}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := BuildRegistryRevision(ctx, testConfig(t, repoDir), "mp-test", source, repoDir, mustRepoCommit(t, repoDir))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("BuildRegistryRevision error = %v, want context.Canceled", err)
	}
}

func makeIngestRootCollectionOnly(t *testing.T, repoDir string) {
	t.Helper()
	skillPath := filepath.Join(repoDir, ".agents", "skills", "review", "SKILL.md")
	if err := os.Remove(skillPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Dir(skillPath)); err != nil {
		t.Fatal(err)
	}
	pluginDir := filepath.Join(repoDir, ".agents", ".factory-plugin")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "plugin.json"), []byte(`{"name":"fixture","skills":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustRepoCommit(t *testing.T, repoDir string) string {
	t.Helper()
	commit, err := repoCommit(repoDir)
	if err != nil {
		t.Fatal(err)
	}
	return commit
}

func TestBuildRegistryRevisionLicenseRejection(t *testing.T) {
	ctx := context.Background()
	repoDir := createIngestRepo(t)
	commit, err := repoCommit(repoDir)
	if err != nil {
		t.Fatalf("repo commit: %v", err)
	}

	cfg := testConfig(t, repoDir)
	cfg.Policy.LicenseAllowlist = []string{"Apache-2.0"}

	source := store.Registry{
		ID:          store.RegistryID("src-test"),
		Slug:        "example-source",
		Ref:         "main",
		Origins:     []string{"file://" + repoDir},
		Acquisition: store.AcquisitionMirror,
		License:     "MIT",
		Roots: []store.RegistryRoot{
			{Path: ".agents", SourceHarness: "factory"},
		},
	}

	rev, err := BuildRegistryRevision(ctx, cfg, store.MarketplaceID("mp-test"), source, repoDir, commit)
	if err != nil {
		t.Fatalf("BuildRegistryRevision: %v", err)
	}

	var skill *store.ResourceRevision
	for i := range rev.Resources {
		if rev.Resources[i].Coordinate.Kind == "skill" {
			skill = &rev.Resources[i]
			break
		}
	}
	if skill == nil {
		t.Fatalf("expected skill resource revision")
	}
	if skill.ArchiveDigest == "" {
		t.Fatal("rejected assessment should not erase intrinsic archive identity")
	}
	assessment := resourceAssessmentFor(t, rev.Assessments, "skill")
	if len(assessment.Findings) == 0 || assessment.Decision != store.AssessmentDecisionReject {
		t.Fatalf("rejected resource assessment = %#v", assessment)
	}
}

func TestRegistryRevisionIdentityIgnoresPolicyAssessment(t *testing.T) {
	ctx := context.Background()
	repoDir := createIngestRepo(t)
	commit := mustRepoCommit(t, repoDir)
	source := store.Registry{ID: "src-test", Slug: "example-source", Ref: "main", Origins: []string{"file://" + repoDir}, Acquisition: store.AcquisitionMirror, License: "MIT", Roots: []store.RegistryRoot{{Path: ".agents", SourceHarness: "factory"}}}
	allowed, err := BuildRegistryRevision(ctx, testConfig(t, repoDir), "mp-test", source, repoDir, commit)
	if err != nil {
		t.Fatalf("allowed BuildRegistryRevision: %v", err)
	}
	blockedConfig := testConfig(t, repoDir)
	blockedConfig.Policy.LicenseAllowlist = []string{"Apache-2.0"}
	blocked, err := BuildRegistryRevision(ctx, blockedConfig, "mp-test", source, repoDir, commit)
	if err != nil {
		t.Fatalf("blocked BuildRegistryRevision: %v", err)
	}
	if allowed.ManifestDigest != blocked.ManifestDigest {
		t.Fatalf("source manifest digest changed with policy: %s != %s", allowed.ManifestDigest, blocked.ManifestDigest)
	}
	allowedSkill := resourceRevisionFor(t, allowed.Resources, "skill")
	blockedSkill := resourceRevisionFor(t, blocked.Resources, "skill")
	if allowedSkill.ArchiveDigest == "" || allowedSkill.ArchiveDigest != blockedSkill.ArchiveDigest {
		t.Fatalf("archive digest changed with policy: %s != %s", allowedSkill.ArchiveDigest, blockedSkill.ArchiveDigest)
	}
}

func resourceAssessmentFor(tb testing.TB, assessments []store.ResourceAssessment, kind string) store.ResourceAssessment {
	tb.Helper()
	for _, assessment := range assessments {
		if assessment.Coordinate.Kind == kind {
			return assessment
		}
	}
	tb.Fatalf("no %s resource assessment was built", kind)
	return store.ResourceAssessment{}
}

// resourceRevisionFor returns the built revision for a kind, so description
// assertions do not depend on resource ordering.
func resourceRevisionFor(tb testing.TB, revisions []store.ResourceRevision, kind string) store.ResourceRevision {
	tb.Helper()
	for _, revision := range revisions {
		if revision.Coordinate.Kind == kind {
			return revision
		}
	}
	tb.Fatalf("no %s resource revision was built", kind)
	return store.ResourceRevision{}
}

// spec: harness-compilation/mcp-server-description-propagates-to-catalog-without-breaking-native-mcp-compilation
// The description authored in the registry must survive ingestion all the way
// onto the persisted revision, for every kind that declares one.
func TestBuildRegistryRevisionCarriesDescriptions(t *testing.T) {
	ctx := context.Background()
	repoDir := createIngestRepo(t)
	agentsDir := filepath.Join(repoDir, ".agents")
	if err := os.WriteFile(filepath.Join(agentsDir, "mcp.json"), []byte(`{"mcpServers":{"described":{"command":"node","description":"Reads project documentation."},"undescribed":{"command":"python"}}}`), 0o644); err != nil {
		t.Fatalf("write MCP fixture: %v", err)
	}
	commit, err := repoCommit(repoDir)
	if err != nil {
		t.Fatalf("repo commit: %v", err)
	}

	loadedCatalog, err := catalog.Load(agentsDir, "factory")
	if err != nil {
		t.Fatalf("catalog.Load: %v", err)
	}
	catalogDescriptions := map[string]string{}
	for _, entry := range loadedCatalog.Entries {
		if entry.Kind == hccir.KindMcpServer {
			catalogDescriptions[entry.Name] = entry.Description
		}
	}
	if catalogDescriptions["described"] != "Reads project documentation." || catalogDescriptions["undescribed"] != "" {
		t.Fatalf("catalog MCP descriptions = %#v", catalogDescriptions)
	}

	source := store.Registry{
		ID:          store.RegistryID("src-test"),
		Slug:        "example-source",
		Ref:         "main",
		Origins:     []string{"file://" + repoDir},
		Acquisition: store.AcquisitionMirror,
		License:     "MIT",
		Roots:       []store.RegistryRoot{{Path: ".agents", SourceHarness: "factory"}},
	}

	rev, err := BuildRegistryRevision(ctx, testConfig(t, repoDir), store.MarketplaceID("mp-test"), source, repoDir, commit)
	if err != nil {
		t.Fatalf("BuildRegistryRevision: %v", err)
	}

	if got := resourceRevisionFor(t, rev.Resources, "skill").Description; got != "Review code" {
		t.Errorf("skill description = %q, want %q", got, "Review code")
	}
	if got := resourceRevisionFor(t, rev.Resources, "collection").Description; got != "Default collection" {
		t.Errorf("collection description = %q, want %q", got, "Default collection")
	}
	var describedMCP, undescribedMCP *store.ResourceRevision
	for i := range rev.Resources {
		resource := &rev.Resources[i]
		if resource.Coordinate.Kind != "mcpserver" {
			continue
		}
		switch resource.Coordinate.Name {
		case "described":
			describedMCP = resource
		case "undescribed":
			undescribedMCP = resource
		}
	}
	if describedMCP == nil || undescribedMCP == nil {
		t.Fatalf("MCP revisions missing: %#v", rev.Resources)
	}
	if describedMCP.Description != "Reads project documentation." || undescribedMCP.Description != "" {
		t.Fatalf("Marketplace MCP descriptions = %q and %q", describedMCP.Description, undescribedMCP.Description)
	}
}

// A policy-rejected resource stays listed for transparency, so it must keep
// its intrinsic metadata while its assessment blocks installation.
func TestBuildRegistryRevisionKeepsDescriptionWhenRejected(t *testing.T) {
	ctx := context.Background()
	repoDir := createIngestRepo(t)
	commit, err := repoCommit(repoDir)
	if err != nil {
		t.Fatalf("repo commit: %v", err)
	}

	cfg := testConfig(t, repoDir)
	cfg.Policy.LicenseAllowlist = []string{"Apache-2.0"}

	source := store.Registry{
		ID:          store.RegistryID("src-test"),
		Slug:        "example-source",
		Ref:         "main",
		Origins:     []string{"file://" + repoDir},
		Acquisition: store.AcquisitionMirror,
		License:     "MIT",
		Roots:       []store.RegistryRoot{{Path: ".agents", SourceHarness: "factory"}},
	}

	rev, err := BuildRegistryRevision(ctx, cfg, store.MarketplaceID("mp-test"), source, repoDir, commit)
	if err != nil {
		t.Fatalf("BuildRegistryRevision: %v", err)
	}

	skill := resourceRevisionFor(t, rev.Resources, "skill")
	if skill.ArchiveDigest == "" {
		t.Fatal("rejected assessment should retain intrinsic archive identity")
	}
	if assessment := resourceAssessmentFor(t, rev.Assessments, "skill"); assessment.Decision != store.AssessmentDecisionReject {
		t.Fatalf("assessment decision = %q, want reject", assessment.Decision)
	}
	if skill.Description != "Review code" {
		t.Fatalf("rejected resource lost its description: %q", skill.Description)
	}
}

func TestSupportFilePathSafety(t *testing.T) {
	for _, name := range []string{"../escape", "nested/../escape", "./notes", "nested//notes", ""} {
		if _, err := validateSupportRelativePath(name); err == nil {
			t.Fatalf("unsafe support path accepted: %q", name)
		}
	}
	root := t.TempDir()
	target := filepath.Join(root, "link.txt")
	if err := os.WriteFile(filepath.Join(root, "real.txt"), []byte("safe"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real.txt", target); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := rejectSymlinkPath(root, target); err == nil {
		t.Fatal("symlink support file accepted")
	}
}

func createIngestRepo(tb testing.TB) string {
	tb.Helper()
	return createIngestRepoWithSkillLicense(tb, "MIT")
}

// createIngestRepoWithSkillLicense builds the shared fixture repository. An
// empty license omits the frontmatter key entirely, which is how a resource
// that declares no license at all reaches ingest.
func createIngestRepoWithSkillLicense(tb testing.TB, license string) string {
	tb.Helper()
	dir := tb.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		tb.Fatalf("mkdir repo: %v", err)
	}

	skillDir := filepath.Join(repo, ".agents", "skills", "review")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		tb.Fatalf("mkdir skill: %v", err)
	}
	frontmatter := "---\nname: review\ndescription: Review code\n"
	if license != "" {
		frontmatter += "license: " + license + "\n"
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(frontmatter+"---\nReview the code carefully.\n"), 0o644); err != nil {
		tb.Fatalf("write skill: %v", err)
	}

	collectionDir := filepath.Join(repo, ".agents", "collections", "defaults")
	if err := os.MkdirAll(collectionDir, 0o755); err != nil {
		tb.Fatalf("mkdir collection: %v", err)
	}
	collectionYAML := `name: defaults
version: 1.0.0
description: Default collection
resources:
  - name: review
    kind: skill
`
	if err := os.WriteFile(filepath.Join(collectionDir, "COLLECTION.yaml"), []byte(collectionYAML), 0o644); err != nil {
		tb.Fatalf("write collection: %v", err)
	}

	cmds := [][]string{
		{"git", "init", "-q", "--initial-branch=main"},
		{"git", "config", "user.email", "test@example.com"},
		{"git", "config", "user.name", "Test"},
		{"git", "add", "."},
		{"git", "commit", "-q", "-m", "initial"},
	}
	for _, c := range cmds {
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			tb.Fatalf("%v: %v\n%s", c, err, out)
		}
	}
	return repo
}

func commitAllIngestRepo(tb testing.TB, repo, message string) {
	tb.Helper()
	cmd := exec.Command("git", "add", ".")
	cmd.Dir = repo
	if out, err := cmd.CombinedOutput(); err != nil {
		tb.Fatalf("git add: %v: %s", err, out)
	}
	cmd = exec.Command("git", "commit", "-q", "-m", message)
	cmd.Dir = repo
	if out, err := cmd.CombinedOutput(); err != nil {
		tb.Fatalf("git commit: %v: %s", err, out)
	}
}

func TestEffectivePolicyHiddenContentOverride(t *testing.T) {
	for _, tc := range []struct {
		outcome string
		want    string
	}{
		{outcome: "warn", want: analyze.OutcomeWarn},
		{outcome: "reject", want: analyze.OutcomeReject},
	} {
		policy := effectivePolicy(config.Config{Policy: config.Policy{HiddenContent: tc.outcome}}, nil)
		if got := policy.OutcomeFor(analyze.FindingHTMLComment); got != tc.want {
			t.Errorf("hidden_content %q outcome = %q, want %q", tc.outcome, got, tc.want)
		}
	}
}

func repoCommit(repoDir string) (string, error) {
	cmd := exec.Command("git", "rev-parse", "HEAD")
	cmd.Dir = repoDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", err
	}
	return string(out[:40]), nil
}

func testConfig(tb testing.TB, repoDir string) config.Config {
	tb.Helper()
	return config.Config{
		APIVersion:         "agent-marketplace.io/marketplace/v1",
		AcquisitionDefault: "mirror",
		Refresh:            config.Refresh{Interval: config.Duration(30 * time.Minute)},
		Policy: config.Policy{
			HiddenContent:    "reject",
			LicenseAllowlist: []string{"MIT", "Apache-2.0", "BSD-2-Clause", "BSD-3-Clause"},
			Limits: config.Limits{
				RepositoryBytes:   100 * 1024 * 1024,
				FileCount:         1024,
				FileBytes:         2 * 1024 * 1024,
				ArtifactBytes:     16 * 1024 * 1024,
				CloneDuration:     config.Duration(5 * time.Minute),
				IngestionDuration: config.Duration(2 * time.Minute),
			},
		},
	}
}

// A single-skill plugin repository whose SKILL.md lives at the root (the
// github.com/blader/humanizer shape) must ingest its root skill instead of
// silently producing an empty revision.
func TestBuildRegistryRevisionIngestsRootSkillPluginManifest(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		".claude-plugin/plugin.json": `{"name":"humanizer","version":"3.0.0","skills":["./"]}`,
		"SKILL.md":                   "---\nname: humanizer\ndescription: Rewrite AI-sounding text\nlicense: MIT\n---\nBody\n",
		"agents/openai.yaml":         "mode: overwrite\n",
		"README.md":                  "# Humanizer\n",
	}
	for name, body := range files {
		if err := os.MkdirAll(filepath.Join(repo, filepath.Dir(name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range [][]string{
		{"git", "init", "-q", "--initial-branch=main"},
		{"git", "config", "user.email", "test@example.com"},
		{"git", "config", "user.name", "Test"},
		{"git", "add", "."},
		{"git", "commit", "-q", "-m", "initial"},
	} {
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", c, err, out)
		}
	}
	commit, err := repoCommit(repo)
	if err != nil {
		t.Fatalf("repo commit: %v", err)
	}
	source := store.Registry{
		ID:          "src-test",
		Slug:        "humanizer-source",
		Ref:         "main",
		Origins:     []string{"file://" + repo},
		Acquisition: store.AcquisitionMirror,
		License:     "MIT",
		Roots:       []store.RegistryRoot{{Path: "."}},
	}

	rev, err := BuildRegistryRevision(context.Background(), testConfig(t, repo), "mp-test", source, repo, commit)
	if err != nil {
		t.Fatalf("BuildRegistryRevision: %v", err)
	}
	if len(rev.Resources) != 1 {
		t.Fatalf("resources = %d, want 1: %#v", len(rev.Resources), rev.Resources)
	}
	skill := resourceRevisionFor(t, rev.Resources, "skill")
	if skill.Coordinate.Name != "humanizer" {
		t.Fatalf("skill name = %q, want humanizer", skill.Coordinate.Name)
	}
	for _, occurrence := range rev.ResourceOccurrences {
		if occurrence.Coordinate.Kind != "skill" || occurrence.SourcePath != "SKILL.md" {
			t.Errorf("skill source path = %q, want SKILL.md", occurrence.SourcePath)
		}
	}
	// The root skill's support files are the repository files alongside
	// SKILL.md, never VCS internals.
	manifest := string(rev.ManifestPayload)
	if !strings.Contains(manifest, "README.md") {
		t.Errorf("root skill support files did not include README.md: %s", manifest)
	}
	if strings.Contains(manifest, ".git") {
		t.Errorf("root skill support files leaked VCS internals: %s", manifest)
	}
}
