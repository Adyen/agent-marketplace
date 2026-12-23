package e2e_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// checkoutUmasks are common defaults: macOS and Debian root (022), Ubuntu and
// Fedora users (002), and hardened hosts (077). Git restores only the
// executable bit, so each one leaves different permissions on the same commit.
var checkoutUmasks = []string{"022", "002", "077"}

// publishUmaskRegistry commits one version of a registry with loose resources
// and a plugin package, and returns its URL.
func publishUmaskRegistry(e *Env, version string) string {
	e.t.Helper()
	files := map[string]string{
		"loose/skills/demo/SKILL.md":                     "---\nname: demo\ndescription: Demo\n---\nskill " + version + "\n",
		"loose/agents/reviewer.md":                       "---\nname: reviewer\ndescription: Reviewer\n---\nagent " + version + "\n",
		"loose/hooks/hooks.json":                         `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"${CLAUDE_PLUGIN_ROOT}/hooks/scripts/guard.sh"}]}]}}`,
		"loose/hooks/scripts/guard.sh":                   "#!/bin/sh\necho guard " + version + "\n",
		"packages/.claude-plugin/marketplace.json":       `{"name":"team","plugins":[{"name":"kit","source":"./kit"}]}`,
		"packages/kit/.claude-plugin/plugin.json":        `{"name":"kit","description":"Kit"}`,
		"packages/kit/skills/plugin-review/SKILL.md":     "---\nname: plugin-review\ndescription: Review\n---\nplugin " + version + "\n",
		"packages/kit/skills/plugin-review/reference.md": "reference " + version + "\n",
	}
	for name, content := range files {
		file := filepath.Join(e.repos, "umask-registry", filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			e.t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			e.t.Fatal(err)
		}
	}
	registry := filepath.Join(e.repos, "umask-registry")
	e.MustRun(fmt.Sprintf(`set -e
cd %q
git init -q
git checkout -q -B main
chmod +x loose/hooks/scripts/guard.sh
git add -A
git -c user.name='E2E Test' -c user.email='e2e@test.local' commit -q -m %q`, registry, version))
	return "file://" + registry
}

func umaskConfig(registry, mode string, plugin bool) string {
	config := fmt.Sprintf(`
harnesses: [claude]
materialization: {mode: %s}
sources:
  loose: {git: %q, ref: main, path: loose}
  team: {git: %q, ref: main, path: packages, format: claude-marketplace}
resources:
  loose: {all: true}
`, mode, registry, registry)
	if plugin {
		config += "  team: [plugin/kit]\n"
	}
	return config
}

// umaskOutputVersions returns the registry version each regular output holds.
func umaskOutputVersions(t *testing.T, root string) map[string]string {
	t.Helper()
	versions := make(map[string]string)
	err := filepath.WalkDir(filepath.Join(root, ".claude"), func(path string, entry os.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, version := range []string{"v1", "v2"} {
			if strings.HasSuffix(strings.TrimSpace(string(data)), " "+version) {
				versions[filepath.Base(filepath.Dir(path))+"/"+entry.Name()] = version
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return versions
}

// spec: materialization/updates-apply-after-a-checkout-under-another-umask
func TestCommittedOutputUpdatesAfterCheckoutUnderAnotherUmask(t *testing.T) {
	for _, mode := range []string{"symlink", "file"} {
		for _, umask := range checkoutUmasks {
			t.Run(mode+"/"+umask, func(t *testing.T) {
				e := newEnv(t)
				registry := publishUmaskRegistry(e, "v1")
				e.WriteRepoConfig(umaskConfig(registry, mode, true))
				e.InitGitRepo()
				e.MustRun("git checkout -q -b tools")
				e.MustRunAM("sync")
				hookInvariantCommitAll(e, "sync shared tools")
				installed := umaskOutputVersions(t, e.workspace)
				// Symlink mode still copies hook support and plugin files.
				want := map[string]int{"symlink": 3, "file": 5}[mode]
				if len(installed) != want {
					t.Fatalf("installed %d versioned regular outputs, want %d: %v", len(installed), want, installed)
				}

				e.MustRun("umask " + umask + " && git checkout -q - && git checkout -q tools")
				check := e.RunAM("sync", "--check")
				e.AssertExitCode(check, 0)
				e.AssertOutputNotContains(check, "materialize.collision.user-owned")
				if status := e.MustRun("git status --porcelain"); strings.TrimSpace(status.Stdout) != "" {
					t.Errorf("checking a clean checkout changed tracked files:\n%s", status.Stdout)
				}

				publishUmaskRegistry(e, "v2")
				update := e.RunAM("update")
				e.AssertExitCode(update, 0)
				e.AssertOutputNotContains(update, "materialize.collision.user-owned")
				updated := umaskOutputVersions(t, e.workspace)
				for name := range installed {
					if updated[name] != "v2" {
						t.Errorf("%s holds %q after update, want v2", name, updated[name])
					}
				}

				hookInvariantCommitAll(e, "update shared tools")
				e.MustRun("umask " + umask + " && git checkout -q HEAD~2 && git checkout -q tools")
				e.WriteRepoConfig("harnesses: [claude]\nmaterialization: {mode: " + mode + "}\n")
				deselect := e.RunAM("sync")
				e.AssertExitCode(deselect, 0)
				if left := umaskOutputVersions(t, e.workspace); len(left) != 0 {
					t.Errorf("deselection left owned outputs behind: %v\n%s", left, deselect.Combined)
				}
			})
		}
	}
}

// spec: materialization/teammates-with-different-umasks-share-one-manifest
func TestTeammatesWithDifferentUmasksKeepManifestUnchanged(t *testing.T) {
	for _, umask := range checkoutUmasks {
		for _, committed := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/manifest-committed=%v", umask, committed), func(t *testing.T) {
				e := newEnv(t)
				registry := publishUmaskRegistry(e, "v1")
				mode := "file"
				if !committed {
					// Without a manifest, only hook support can be recognized.
					mode = "symlink"
					e.WriteFile("/workspace/.gitignore", ".agents/materialization-manifest.yaml\n.claude/skills/\n.claude/agents/\n")
				}
				e.WriteRepoConfig(umaskConfig(registry, mode, false))
				e.InitGitRepo()
				e.MustRunAM("sync")
				hookInvariantCommitAll(e, "first teammate syncs")

				home := filepath.Join(filepath.Dir(e.home), "teammate-home")
				checkout := filepath.Join(filepath.Dir(e.home), "teammate", "repo")
				if err := os.MkdirAll(home, 0o755); err != nil {
					t.Fatal(err)
				}
				e.MustRun(fmt.Sprintf("umask %s && git clone -q %q %q", umask, e.workspace, checkout))
				result := hookInvariantRunAs(e, home, checkout, "sync")
				e.AssertExitCode(result, 0)
				e.AssertOutputNotContains(result, "materialize.collision.user-owned")
				if status := e.MustRun(fmt.Sprintf("git -C %q status --porcelain", checkout)); strings.TrimSpace(status.Stdout) != "" {
					t.Errorf("teammate's sync of an unchanged tree changed tracked files:\n%s", status.Stdout)
				}
			})
		}
	}
}
