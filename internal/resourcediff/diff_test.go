package resourcediff

import (
	"strings"
	"testing"
)

// spec: update-output/supporting-file-changes-are-not-hidden-by-an-unchanged-definition
func TestUnifiedDiffRendersDeterministicHunks(t *testing.T) {
	oldText := "line one\nline two\nline three\nline four\n"
	newText := "line one\nline two changed\nline three\nline four\nline five\n"
	out := Unified("SKILL.md", "SKILL.md", []byte(oldText), []byte(newText))
	for _, want := range []string{
		"--- a/SKILL.md",
		"+++ b/SKILL.md",
		"@@ -1,4 +1,5 @@",
		"-line two",
		"+line two changed",
		"+line five",
		" line one",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("unified diff missing %q:\n%s", want, out)
		}
	}
	if out != Unified("SKILL.md", "SKILL.md", []byte(oldText), []byte(newText)) {
		t.Fatalf("unified diff must be deterministic for identical input")
	}
}

// spec: update-output/evidence-only-updates-do-not-invent-content-changes
func TestUnifiedDiffIdenticalInputIsEmpty(t *testing.T) {
	out := Unified("SKILL.md", "SKILL.md", []byte("same\ncontent\n"), []byte("same\ncontent\n"))
	if out != "" {
		t.Fatalf("identical content must produce no diff, got:\n%s", out)
	}
}
