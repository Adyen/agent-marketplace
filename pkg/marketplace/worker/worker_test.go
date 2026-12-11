package worker

import (
	"context"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/config"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/fsblob"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/sqlite"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func createTestRepo(tb testing.TB) (string, func()) {
	tb.Helper()
	dir := tb.TempDir()
	subdir := filepath.Join(dir, "repo")
	if err := os.MkdirAll(subdir, 0o755); err != nil {
		tb.Fatalf("mkdir repo: %v", err)
	}

	write := func(path, content string) {
		full := filepath.Join(subdir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			tb.Fatalf("mkdir %q: %v", filepath.Dir(full), err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			tb.Fatalf("write %q: %v", path, err)
		}
	}

	write(".agents/skills/review/SKILL.md", "---\nname: review\ndescription: Review code carefully\nlicense: MIT\n---\nReview the code carefully.\n")
	write(".agents/commands/lint.md", "---\nname: lint\ndescription: Run the linter\nlicense: MIT\n---\nRun the linter.\n")
	write(".agents/droids/reviewer.md", "---\nname: reviewer\ndescription: Code reviewer subagent\nmodel: sonnet\nlicense: MIT\n---\nReview code.\n")
	write(".agents/hooks/hooks.json", `{"PreToolUse":[{"matcher":"Read","hooks":[{"type":"command","command":"${DROID_PLUGIN_ROOT}/check.sh"}]}]}`)
	write(".agents/mcp.json", `{"mcpServers":{"docs":{"command":"npx","args":["-y","docs-server"]}}}`)
	write(".agents/collections/default/COLLECTION.yaml", "name: default\ndescription: Default collection\nresources:\n  - name: review\n    kind: skill\n  - name: lint\n    kind: command\n")
	cmds := [][]string{
		{"git", "init", "-q", "--initial-branch=main"},
		{"git", "config", "user.email", "test@example.com"},
		{"git", "config", "user.name", "Test"},
		{"git", "add", "."},
		{"git", "commit", "-q", "-m", "initial"},
	}
	for _, c := range cmds {
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Dir = subdir
		out, err := cmd.CombinedOutput()
		if err != nil {
			tb.Fatalf("%v in %q: %v\n%s", c, subdir, err, out)
		}
	}

	return subdir, func() { _ = os.RemoveAll(dir) }
}

func createTestConfig(tb testing.TB, repoDir string) config.Config {
	tb.Helper()
	return config.Config{
		APIVersion: "agent-marketplace.io/marketplace/v1",
		Instance: config.Instance{
			ID:           "test-mp",
			Name:         "Test Marketplace",
			CanonicalURL: "https://marketplace.test",
		},
		Listen:             "127.0.0.1:8080",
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
		Registries: []config.Registry{
			{
				ID:          "src-test",
				Slug:        "example-registry",
				Origin:      "file://" + repoDir,
				Ref:         "main",
				Acquisition: "mirror",
				Publisher:   config.Publisher{Name: "Test Publisher"},
				License:     "MIT",
				Roots: []config.RegistryRoot{
					{Path: ".agents", SourceHarness: "factory"},
				},
			},
		},
	}
}

func openTestStores(tb testing.TB) (*sqlite.Store, *fsblob.Store) {
	tb.Helper()
	dir := tb.TempDir()
	meta := sqlite.New(filepath.Join(dir, "marketplace.db"))
	if err := meta.Open(context.Background()); err != nil {
		tb.Fatalf("Open metadata: %v", err)
	}
	blobs := fsblob.New(filepath.Join(dir, "blobs"))
	return meta, blobs
}

func getRevision(tb testing.TB, ctx context.Context, meta store.MetadataStore, coord store.ResourceCoordinate) store.AssessedResourceRevision {
	tb.Helper()
	revs, err := meta.ListResourceRevisions(ctx, coord)
	if err != nil {
		tb.Fatalf("ListResourceRevisions %s/%s: %v", coord.Kind, coord.Name, err)
	}
	if len(revs) == 0 {
		tb.Fatalf("no revisions for %s/%s", coord.Kind, coord.Name)
	}
	return revs[0]
}
