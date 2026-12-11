package main

import (
	"os"
	"path/filepath"
	"testing"
)

// writeSkillAt writes a skill into a subdirectory within the repo working tree.
// Unlike writeSkill, the skill name in the metadata is just the basename, and
// the skill is placed under repoDir/subPath/skills/name/ to form a valid
// HCC-recognizable bundle layout.
//
// It lived next to the identity/team-profile tests until those surfaces were
// removed in the v3 cutover; this is now its only caller.
func writeSkillAt(t *testing.T, repoDir, subPath, name, description string) {
	t.Helper()
	skillDir := filepath.Join(repoDir, subPath, "skills", name)
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatalf("mkdir %q: %v", skillDir, err)
	}
	content := "---\nname: " + name + "\ndescription: " + description + "\n---\n\n# " + name + "\n"
	writeFile(t, filepath.Join(skillDir, "SKILL.md"), content)
}
