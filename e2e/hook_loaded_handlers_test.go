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
	// OpenCode reads one declaration file per hook instead of one shared file;
	// see TestHookInvariantOpenCodeSameNamedProvidersBothInstall.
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

// OpenCode installs one declaration file per hook. Two registries that name
// different hooks alike both get a file, equal hooks install once, and each
// provider's removal takes only its own hook.
// spec: opencode-hooks/same-named-hooks-from-two-registries-both-install
// spec: opencode-hooks/equal-hooks-from-two-registries-install-once
// spec: opencode-hooks/removing-one-provider-keeps-the-other-hook
// spec: opencode-hooks/a-refused-provider-leaves-both-installed-hooks
func TestHookInvariantOpenCodeSameNamedProvidersBothInstall(t *testing.T) {
	const (
		shared   = "echo am-same-name-shared"
		inserted = "echo am-same-name-inserted"
		refused  = "echo am-same-name-refused"
	)
	for _, mode := range []string{"file", "symlink"} {
		for _, machine := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/machine-%v", mode, machine), func(t *testing.T) {
				t.Parallel()
				e := newEnv(t)
				a := hookInvariantRegistry(e, "provider-a", hookInvariantDocument(hookInvariantGroup("Bash", shared)))
				b := hookInvariantRegistry(e, "provider-b", hookInvariantDocument(hookInvariantGroup("Bash", shared)))
				root, write := e.workspace, e.WriteRepoConfig
				if machine {
					root, write = e.home, e.WriteGlobalConfig
					e.WriteRepoConfig("apiVersion: agent-marketplace/v4\nharnesses: [opencode]\n")
				}
				config := func(providers ...string) string {
					body := fmt.Sprintf("apiVersion: agent-marketplace/v4\nharnesses: [opencode]\nmaterialization: {mode: %s}\nsources:\n  a: {directory: '%s'}\n  b: {directory: '%s'}\n", mode, a, b)
					if len(providers) > 0 {
						body += "resources:\n"
						for _, provider := range providers {
							body += "  " + provider + ": {include: [hook/PreToolUse-command]}\n"
						}
					}
					return body
				}
				sync := func(phase string, wantShared, wantInserted int) {
					t.Helper()
					e.MustRunAM("sync")
					for command, want := range map[string]int{shared: wantShared, inserted: wantInserted} {
						if got := hookInvariantLoadedCount(t, "opencode", root, machine, command); got != want {
							t.Fatalf("%s: %q loads %d times, want %d", phase, command, got, want)
						}
					}
					e.MustRunAM("sync", "--check")
				}
				e.InitGitRepo()
				write(config("a", "b"))
				sync("equal hooks", 1, 0)
				e.WriteFile("/repos/provider-a/hooks/hooks.json", hookInvariantDocument(hookInvariantGroup("Bash", inserted), hookInvariantGroup("Bash", shared)))
				sync("different hooks", 1, 1)
				// OpenCode refuses Edit alone. The refused hook keeps its
				// installed declaration, and the other provider keeps its own.
				e.WriteFile("/repos/provider-a/hooks/hooks.json", hookInvariantDocument(hookInvariantGroup("Edit", refused)))
				if r := e.RunAM("sync"); r.ExitCode == 0 || !hookInvariantErrorMentions(r.Combined, "opencode", "hook.") {
					t.Fatalf("refused hook: sync exited %d without a hook error:\n%s", r.ExitCode, r.Combined)
				}
				for command, want := range map[string]int{shared: 1, inserted: 1, refused: 0} {
					if got := hookInvariantLoadedCount(t, "opencode", root, machine, command); got != want {
						t.Fatalf("refused hook: %q loads %d times, want %d", command, got, want)
					}
				}
				e.WriteFile("/repos/provider-a/hooks/hooks.json", hookInvariantDocument(hookInvariantGroup("Bash", inserted)))
				write(config("b"))
				sync("provider a removed", 1, 0)
				write(config("a", "b"))
				sync("provider a selected again", 1, 1)
				write(config("a"))
				sync("provider b removed", 0, 1)
				write(config())
				sync("no providers", 0, 0)
			})
		}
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
