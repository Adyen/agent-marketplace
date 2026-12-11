package sourcerevision

import (
	"errors"
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"os"
	"path/filepath"
	"testing"
)

// spec: registry-symlink-containment/source-revision-hashing-refuses-post-ingest-unsafe-payloads
func TestBuildSourceHashRefusesPostIngestHardLink(t *testing.T) {
	snapshot := t.TempDir()
	primary := filepath.Join(snapshot, "skills", "hash-probe", "SKILL.md")
	writeFixture(t, primary, "---\nname: hash-probe\ndescription: hash control\n---\n\ninert primary body\n")
	before, err := os.Stat(primary)
	if err != nil {
		t.Fatal(err)
	}
	hit := false
	result, err := Build(Input{SnapshotRoot: snapshot, SourceHarness: "claude", beforeHash: func(root string) {
		hit = true
		if err := os.Link(primary, filepath.Join(root, "retained-primary.md")); err != nil {
			t.Fatal(err)
		}
	}})
	if !hit {
		t.Fatal("source revision did not reach actual hash phase")
	}
	if !errors.Is(err, fsboundary.ErrUnsafeFile) {
		t.Fatalf("unsafe hash payload did not refuse: %+v %v", result, err)
	}
	if len(result.Payload) != 0 || len(result.Manifest.Resources) != 0 {
		t.Fatalf("unsafe hash published a manifest: %+v", result)
	}
	if after, err := os.Stat(primary); err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) {
		t.Fatalf("unsafe hash changed primary payload: %v", err)
	}
}
