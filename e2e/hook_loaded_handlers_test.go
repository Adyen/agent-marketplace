package e2e_test

import (
	"fmt"
	"strings"
	"testing"
)

func hookInvariantDocument(groups ...string) string {
	return `{"hooks":{"PreToolUse":[` + strings.Join(groups, ",") + `]}}`
}

func hookInvariantGroup(matcher, command string) string {
	return fmt.Sprintf(`{"matcher":%q,"hooks":[{"type":"command","command":%q}]}`, matcher, command)
}

// Two registries that ship byte-identical hooks under the same name must run
// the hook once, as one entry both providers contribute. When one provider
// inserts a handler ahead of the shared one, its positional selection now
// names the inserted handler: that handler is added for review, while the
// shared entry stays, untouched, for the other provider alone, so removing
// that provider removes it. A handwritten copy of the shared hook satisfies
// the selection without a duplicate, is never claimed, and survives
// deselection.
// spec: hook-resources/same-named-hooks-from-two-registries-both-install
func TestHookInvariantEqualHooksFromDistinctProviders(t *testing.T) {
	const (
		shared   = "echo am-equal-shared"
		inserted = "echo am-equal-inserted"
	)
	// OpenCode is excluded until same-named hooks from two providers stop
	// overwriting one declaration file (#806); see
	// TestHookInvariantOpenCodeSameNamedProvidersBothInstall.
	for _, target := range hookInvariantTargets {
		t.Run(target, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			a := hookInvariantRegistry(e, "provider-a", hookInvariantDocument(hookInvariantGroup("Bash", shared)))
			b := hookInvariantRegistry(e, "provider-b", hookInvariantDocument(hookInvariantGroup("Bash", shared)))
			config := func(providers ...string) string {
				body := fmt.Sprintf("apiVersion: agent-marketplace/v4\nharnesses: [%s]\nsources:\n  a: {directory: '%s'}\n  b: {directory: '%s'}\n", target, a, b)
				if len(providers) > 0 {
					body += "resources:\n"
					for _, provider := range providers {
						body += "  " + provider + ": {include: [hook/PreToolUse-command]}\n"
					}
				}
				return body
			}
			runs := func(phase, command string, want int) {
				t.Helper()
				if got := hookInvariantLoadedCount(t, target, e.workspace, false, command); got != want {
					t.Fatalf("%s: %q runs %d times, want %d; loaded %q", phase, command, got, want, hookInvariantLoadedCommands(t, target, e.workspace, false))
				}
			}
			e.WriteRepoConfig(config("a", "b"))
			e.InitGitRepo()
			e.MustRunAM("sync")
			runs("both providers", shared, 1)
			loaded := hookInvariantLoadedFile(t, target)
			twin := e.ReadFile("/workspace/" + loaded)
			if strings.Contains(twin, "_managed_by") {
				t.Fatalf("%s carries an in-file ownership marker:\n%s", loaded, twin)
			}

			e.WriteFile("/repos/provider-a/hooks/hooks.json", hookInvariantDocument(hookInvariantGroup("Bash", inserted), hookInvariantGroup("Bash", shared)))
			r := e.MustRunAM("sync")
			runs("after insertion", shared, 1)
			runs("after insertion", inserted, 1)
			if !strings.Contains(r.Combined, `+ command: "`+inserted+`"`) || strings.Contains(r.Combined, `- command: "`+shared+`"`) {
				t.Fatalf("insertion review must add only the inserted handler:\n%s", r.Combined)
			}

			e.WriteRepoConfig(config("a"))
			e.MustRunAM("sync")
			runs("provider b removed", shared, 0)
			runs("provider b removed", inserted, 1)

			e.WriteRepoConfig(config())
			e.MustRunAM("sync")
			runs("no providers", inserted, 0)
			e.WriteFile("/workspace/"+loaded, twin)
			runs("handwritten twin", shared, 1)
			e.WriteRepoConfig(config("b"))
			r = e.MustRunAM("sync")
			runs("twin satisfies provider b", shared, 1)
			if !strings.Contains(r.Combined, "satisfied-by-unmanaged") {
				t.Fatalf("handwritten twin did not report satisfaction:\n%s", r.Combined)
			}
			e.WriteRepoConfig(config())
			e.MustRunAM("sync")
			runs("twin after deselection", shared, 1)
		})
	}
}

// hookInvariantLoadedFile names the repository file whose handlers
// hookInvariantLoadedCommands reads for a single-file target.
func hookInvariantLoadedFile(t *testing.T, target string) string {
	t.Helper()
	return hookInvariantLoadedFileForScope(t, target, false)
}

func hookInvariantLoadedFileForScope(t *testing.T, target string, machine bool) string {
	t.Helper()
	switch target {
	case "claude":
		return ".claude/settings.json"
	case "factory":
		if machine {
			return ".factory/settings.local.json"
		}
		return ".factory/hooks.json"
	case "cursor":
		return ".cursor/hooks.json"
	case "gemini":
		return ".gemini/settings.json"
	case "windsurf":
		if machine {
			return ".codeium/windsurf/hooks.json"
		}
		return ".devin/hooks.json"
	case "devin":
		if machine {
			return ".config/devin/config.json"
		}
		return ".devin/hooks.v1.json"
	case "codex":
		return ".codex/hooks.json"
	}
	t.Fatalf("hookInvariantLoadedFileForScope: %s has no single loaded file", target)
	return ""
}
