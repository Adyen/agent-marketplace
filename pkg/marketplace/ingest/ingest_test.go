package ingest

import (
	"github.com/Adyen/agent-marketplace/pkg/marketplace/config"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func mustRepoCommit(t *testing.T, repoDir string) string {
	t.Helper()
	commit, err := repoCommit(repoDir)
	if err != nil {
		t.Fatal(err)
	}
	return commit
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
