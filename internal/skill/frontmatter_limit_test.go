package skill

import (
	"errors"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/bundle"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// spec: catalog-discovery/oversized-skill-frontmatter-is-reported-as-malformed
func TestDiscoverSkillsReportsOversizedStandaloneSkill(t *testing.T) {
	root := t.TempDir()
	header := "name: loose\ndescription: oversized\npad: "
	content := "---\n" + header + strings.Repeat("x", 64<<10+1-len(header)) + "\n---\nbody\n"
	if err := os.WriteFile(filepath.Join(root, "loose.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("# readme\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, malformed, err := DiscoverSkills(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(malformed) != 1 || !errors.Is(malformed[0].Error, bundle.ErrFrontmatterTooLarge) {
		t.Fatalf("malformed = %+v, want only the oversized standalone skill", malformed)
	}
}
