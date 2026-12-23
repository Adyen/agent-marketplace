package e2e_test

import (
	"os"
	"path/filepath"
	"testing"
)

// spec: materialization/contained-root-and-scope-aliases-remain-usable
// A home directory below a symlink is an ordinary setup, for example where
// /home links to /var/home. Hooks use durable ownership state, so they also need
// the state directory to be usable through that link.
func TestHooksInstallWhenHomeIsBelowASymlink(t *testing.T) {
	const token = "home-alias-guard"
	for _, target := range hookInvariantNativeTargets {
		for _, scope := range []string{"user", "repo"} {
			t.Run(target+"/"+scope, func(t *testing.T) {
				t.Parallel()
				e := newEnv(t)
				homes := filepath.Join(filepath.Dir(e.home), "homes")
				if err := os.Symlink(filepath.Dir(e.home), homes); err != nil {
					t.Fatal(err)
				}
				home := filepath.Join(homes, filepath.Base(e.home))
				// Repository runs name the state directory through the link;
				// user runs leave it at its default below HOME.
				stateHome := ""
				if scope == "repo" {
					stateHome = filepath.Join(home, ".local", "state")
				}
				env := map[string]string{
					"HOME":            home,
					"XDG_STATE_HOME":  stateHome,
					"XDG_CONFIG_HOME": filepath.Join(home, ".config"),
					"XDG_CACHE_HOME":  filepath.Join(home, ".cache"),
					"CODEX_HOME":      filepath.Join(home, ".codex"),
				}

				registry := hookInvariantRegistry(e, "home-alias", `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"echo `+token+`"}]}]}}`)
				selected := hookInvariantV4Config(target, registry, "hook/PreToolUse-command")
				deselected := hookInvariantV4Config(target, registry)
				write, root := e.WriteRepoConfig, e.workspace
				if scope == "user" {
					write, root = e.WriteGlobalConfig, e.home
				}
				write(selected)
				e.InitGitRepo()

				e.AssertExitCode(e.RunAMWithEnv(env, "sync"), 0)
				if got := hookInvariantLoadedCount(t, target, root, scope == "user", token); got != 1 {
					t.Fatalf("installed %d loaded hook handlers, want 1", got)
				}
				e.AssertExitCode(e.RunAMWithEnv(env, "sync", "--check"), 0)

				write(deselected)
				e.AssertExitCode(e.RunAMWithEnv(env, "sync"), 0)
				if got := hookInvariantLoadedCount(t, target, root, scope == "user", token); got != 0 {
					t.Errorf("deselection left %d loaded hook handlers, want 0", got)
				}
			})
		}
	}
}
