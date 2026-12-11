package ingest_test

import (
	"testing/fstest"
)

const devinSkill = "---\nname: demo-skill\ndescription: Demo skill\n---\nDo the thing\n"

// competingLayouts is every marker autodetection would otherwise honor. Each one
// is a compatibility layout Devin itself can read, or a sibling harness's own
// layout, so none of them may beat a canonical `.devin` marker.
var competingLayouts = map[string]fstest.MapFS{
	"claude plugin manifest": {
		".claude-plugin/plugin.json": &fstest.MapFile{Data: []byte(`{"name":"demo"}`)},
		"skills/demo-skill/SKILL.md": &fstest.MapFile{Data: []byte(devinSkill)},
	},
	"factory plugin manifest": {
		".factory-plugin/plugin.json": &fstest.MapFile{Data: []byte(`{"skills":[{"name":"demo-skill","description":""}]}`)},
	},
	"cursor plugin manifest": {
		".cursor-plugin/plugin.json": &fstest.MapFile{Data: []byte(`{"name":"demo"}`)},
	},
	"gemini extension manifest": {
		"gemini-extension.json": &fstest.MapFile{Data: []byte(`{"name":"demo","version":"1.0.0"}`)},
	},
	"claude workspace": {
		".claude/skills/demo-skill/SKILL.md": &fstest.MapFile{Data: []byte(devinSkill)},
	},
	"factory workspace": {
		".factory/skills/demo-skill/SKILL.md": &fstest.MapFile{Data: []byte(devinSkill)},
	},
	"cursor workspace": {
		".cursor/rules/demo.mdc": &fstest.MapFile{Data: []byte("---\ndescription: d\nalwaysApply: true\n---\nBody\n")},
	},
	"gemini workspace": {
		".gemini/skills/demo-skill/SKILL.md": &fstest.MapFile{Data: []byte(devinSkill)},
	},
	"windsurf workspace": {
		".windsurf/rules/demo.md": &fstest.MapFile{Data: []byte("---\ntrigger: always_on\n---\nBody\n")},
	},
	"agents compatibility skills": {
		".agents/skills/demo-skill/SKILL.md": &fstest.MapFile{Data: []byte(devinSkill)},
	},
	"bare skills directory": {
		"demo-skill/SKILL.md": &fstest.MapFile{Data: []byte(devinSkill)},
	},
}
