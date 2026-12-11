package harnesscompile

import (
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"io/fs"
	"testing"
	"testing/fstest"
)

func ingestedHooks(t *testing.T, src fs.FS, from Harness) []*ir.Hook {
	t.Helper()
	b, err := IngestBundle(src, from)
	if err != nil {
		t.Fatalf("IngestBundle(%s): %v", from, err)
	}
	var hooks []*ir.Hook
	for _, r := range b.Resources {
		if h, ok := r.(*ir.Hook); ok {
			hooks = append(hooks, h)
		}
	}
	return hooks
}

func ingestedOneHook(t *testing.T, src fs.FS, from Harness) *ir.Hook {
	t.Helper()
	hooks := ingestedHooks(t, src, from)
	if len(hooks) != 1 {
		t.Fatalf("want exactly one ingested hook, got %d", len(hooks))
	}
	return hooks[0]
}

// spec: hook-resources/claude-settings-hooks-are-ingested
func TestNativeHookIngestClaudeSettings(t *testing.T) {
	src := fstest.MapFS{
		".claude/settings.json": &fstest.MapFile{Data: []byte(`{
			"permissions": {"allow": ["Bash(ls)"]},
			"model": "opus",
			"hooks": {
				"PreToolUse": [
					{"matcher": "Bash", "hooks": [{"type": "command", "command": "echo ac61-settings"}]}
				]
			}
		}`)},
	}
	b, err := IngestBundle(src, HarnessClaude)
	if err != nil {
		t.Fatalf("IngestBundle: %v", err)
	}
	var hooks []*ir.Hook
	for _, r := range b.Resources {
		if h, ok := r.(*ir.Hook); ok {
			hooks = append(hooks, h)
			continue
		}
		t.Fatalf("settings members other than hooks must not become resources, got %T", r)
	}
	if len(hooks) != 1 {
		t.Fatalf("want exactly one hook per handler, got %d", len(hooks))
	}
	h := hooks[0]
	if h.Event != "PreToolUse" || h.Matcher != "Bash" || h.Command != "echo ac61-settings" {
		t.Fatalf("hook = {event:%q matcher:%q command:%q}, want the authored native values", h.Event, h.Matcher, h.Command)
	}
	if h.HookSource != "claude" {
		t.Fatalf("HookSource = %q, want claude", h.HookSource)
	}
}

// spec: hook-resources/cursor-native-hooks-retain-native-events-on-ingestion
func TestNativeHookIngestCursorVersionedEnvelope(t *testing.T) {
	src := fstest.MapFS{
		".cursor/hooks.json": &fstest.MapFile{Data: []byte(`{
			"version": 1,
			"hooks": {
				"beforeSubmitPrompt": [{"type": "command", "command": "echo ac62-cursor"}]
			}
		}`)},
	}
	h := ingestedOneHook(t, src, HarnessCursor)
	if h.Event != "beforeSubmitPrompt" || h.Command != "echo ac62-cursor" {
		t.Fatalf("hook = {event:%q command:%q}, want the authored native values", h.Event, h.Command)
	}
	if h.HookSource != "cursor" {
		t.Fatalf("HookSource = %q, want cursor", h.HookSource)
	}
	if got := compileHook(t, TargetCursor, h); got.event != "beforeSubmitPrompt" || got.command != "echo ac62-cursor" {
		t.Fatalf("cursor roundtrip = {event:%q command:%q}", got.event, got.command)
	}
	if got := compileHook(t, TargetClaude, h); got.event != "UserPromptSubmit" || got.command != "echo ac62-cursor" {
		t.Fatalf("claude translation = {event:%q command:%q}, want UserPromptSubmit", got.event, got.command)
	}
}

// spec: hook-resources/devin-desktop-workspace-hooks-are-ingested-for-windsurf
func TestNativeHookIngestWindsurfOnlyEvent(t *testing.T) {
	// post_setup_worktree is documented only by Windsurf: it has no canonical
	// event, so it must survive a same-harness round trip and be suppressed
	// with the target's event-unmappable code everywhere else.
	src := fstest.MapFS{".devin/hooks.json": &fstest.MapFile{Data: []byte(
		`{"hooks": {"post_setup_worktree": [{"type": "command", "command": "echo ws-only"}]}}`)}}
	h := ingestedOneHook(t, src, HarnessWindsurf)
	if h.Event != "post_setup_worktree" || h.Command != "echo ws-only" || h.HookSource != "windsurf" {
		t.Fatalf("ingested hook = {event:%q command:%q source:%q}, want windsurf post_setup_worktree", h.Event, h.Command, h.HookSource)
	}
	got := compileHook(t, TargetWindsurf, h)
	if got.event != "post_setup_worktree" || got.hasMatcher || got.command != "echo ws-only" {
		t.Fatalf("windsurf roundtrip = {event:%q matcher:%q command:%q}, want post_setup_worktree preserved", got.event, got.matcher, got.command)
	}
	refuseHook(t, TargetClaude, h, "hook.event-unmappable")
}
