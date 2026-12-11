package cursor

import (
	"testing/fstest"
)

var cursorWorkspaceFS = fstest.MapFS{
	".cursor/skills/my-skill/SKILL.md": &fstest.MapFile{
		Data: []byte("---\nname: my-skill\ndescription: A test skill\n---\nDo the thing"),
	},
	".cursor/commands/my-cmd.md": &fstest.MapFile{
		Data: []byte("---\nname: my-cmd\ndescription: A test command\n---\necho hello"),
	},
	".cursor/agents/my-agent.md": &fstest.MapFile{
		Data: []byte("---\nname: my-agent\ndescription: A test agent\nmodel: claude-sonnet-4-5-20250929\ntools:\n  - Read\n  - Write\n---\nYou are an agent"),
	},
	".cursor/hooks/hooks.json": &fstest.MapFile{
		Data: []byte(`{"hooks":{"PreToolUse":[{"type":"command","command":"${CURSOR_PLUGIN_ROOT}/scripts/check.sh","matcher":"Read"}]}}`),
	},
	".cursor/mcp.json": &fstest.MapFile{
		Data: []byte(`{"mcpServers":{"my-server":{"command":"npx","args":["-y","my-mcp"]}}}`),
	},
}
