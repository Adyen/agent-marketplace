package sourcerevision

import (
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"os"
	"path/filepath"
	"testing"
)

// spec: registry-symlink-containment/contained-primary-file-aliases-retain-authored-content
func TestCursorWorkspaceContainedPrimaryAliasRetainsLegacyOmission(t *testing.T) {
	root, files := cursorRevisionFixture(t, ".cursor")
	primary := filepath.Join(root, ".cursor", "skills", "cursor-probe", "SKILL.md")
	authored := filepath.Join(root, "authored-cursor-skill.md")
	if err := os.Rename(primary, authored); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../../authored-cursor-skill.md", primary); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(authored)
	if err != nil {
		t.Fatal(err)
	}
	cat, err := catalog.Load(root, "cursor")
	if err != nil || len(cat.Entries) != 4 || cat.SourceRefusal() != nil {
		t.Fatalf("contained Cursor primary alias native admission control failed: %+v %v", cat, err)
	}
	for _, version := range []string{"v1", "v2", "v3", "v4"} {
		built, err := Build(Input{SnapshotRoot: root, SourceHarness: "cursor", RevisionSchema: version})
		if err != nil || len(built.Manifest.Resources) != 0 || len(built.Warnings) != 4 {
			t.Fatalf("contained Cursor alias changed historical %s omission: %+v %v", version, built, err)
		}
	}
	if data, err := os.ReadFile(authored); err != nil || string(data) != files["skills/cursor-probe/SKILL.md"] {
		t.Fatalf("Cursor alias validation changed authored bytes: %q %v", data, err)
	}
	if after, err := os.Stat(authored); err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) {
		t.Fatalf("Cursor alias validation changed authored metadata: %v", err)
	}
}

func cursorRevisionFixture(t *testing.T, prefix string) (string, map[string]string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"skills/cursor-probe/SKILL.md": "---\nname: cursor-probe\ndescription: Cursor control\n---\nInert skill\n",
		"commands/review.md":           "---\nname: review\ndescription: Review control\n---\nInert review\n",
		"hooks/hooks.json":             `{"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"echo inert"}]}]}}`,
		"mcp.json":                     `{"mcpServers":{"probe":{"command":"inert"}}}`,
	}
	for name, data := range files {
		writeFixture(t, filepath.Join(root, prefix, filepath.FromSlash(name)), data)
	}
	return root, files
}
