package e2e_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A source hook whose handler spells a modeled field twice in different
// letter case is ambiguous. The registry fails to load with
// json.duplicate-key, so sync and check refuse before materializing anything:
// no payload is quoted and every installed hook file, including the hook the
// registry installed before the ambiguity and a hook from another registry,
// keeps its bytes. Correcting the source installs the corrected hook.
// spec: hook-resources/ambiguous-hook-sources-refuse-without-changing-output
func TestHookInvariantAmbiguousSourceAliasRefusesWithoutChangingOutput(t *testing.T) {
	const (
		original  = "echo am-alias-original"
		sibling   = "echo am-alias-sibling"
		corrected = "echo am-alias-corrected"
	)
	for _, target := range hookInvariantNativeTargets {
		t.Run(target, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			ambiguous := hookInvariantRegistry(e, "ambiguous", hookInvariantDocument(hookInvariantGroup("Bash", original)))
			// The sibling selects its second handler, so its hook name differs
			// from the ambiguous registry's even on OpenCode (#806).
			other := hookInvariantRegistry(e, "sibling", hookInvariantDocument(hookInvariantGroup("Bash", "echo am-alias-unselected"), hookInvariantGroup("Bash", sibling)))
			e.WriteRepoConfig("apiVersion: agent-marketplace/v4\nharnesses: [" + target + "]\nsources:\n  ambiguous: {directory: '" + ambiguous + "'}\n  sibling: {directory: '" + other + "'}\nresources:\n  ambiguous: {include: [hook/PreToolUse-command]}\n  sibling: {include: [hook/PreToolUse-command-2]}\n")
			e.InitGitRepo()
			e.MustRunAM("sync")
			for _, command := range []string{original, sibling} {
				if got := hookInvariantLoadedCount(t, target, e.workspace, false, command); got != 1 {
					t.Fatalf("before the ambiguity %q loads %d times, want 1", command, got)
				}
			}
			roots := []string{filepath.Join(e.workspace, "."+target), filepath.Join(e.workspace, ".devin"), filepath.Join(e.workspace, ".agents")}
			before := map[string]string{}
			for _, root := range roots {
				if fingerprint, err := pathFingerprint(root); err == nil {
					before[root] = fingerprint
				}
			}

			e.WriteFile("/repos/ambiguous/hooks/hooks.json", `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"echo am-alias-lower","Command":"echo am-alias-upper"}]}]}}`)
			for _, args := range [][]string{{"sync"}, {"sync", "--check"}} {
				r := e.RunAM(args...)
				if r.ExitCode == 0 || !strings.Contains(r.Combined, "json.duplicate-key") {
					t.Fatalf("%v exited %d without json.duplicate-key:\n%s", args, r.ExitCode, r.Combined)
				}
				outside := hookInvariantOutsideReview(r.Combined)
				for _, payload := range []string{"am-alias-lower", "am-alias-upper", original, sibling} {
					if strings.Contains(outside, payload) {
						t.Fatalf("%v quotes %q outside the hook review:\n%s", args, payload, outside)
					}
				}
				for root, want := range before {
					if got, err := pathFingerprint(root); err != nil || got != want {
						t.Fatalf("%v changed %s: %v", args, root, err)
					}
				}
			}

			e.WriteFile("/repos/ambiguous/hooks/hooks.json", hookInvariantDocument(hookInvariantGroup("Bash", corrected)))
			e.MustRunAM("sync")
			for command, want := range map[string]int{original: 0, corrected: 1, sibling: 1} {
				if got := hookInvariantLoadedCount(t, target, e.workspace, false, command); got != want {
					t.Fatalf("after correction %q loads %d times, want %d", command, got, want)
				}
			}
		})
	}
}

// A target whose only hook is refused gets no hook file, so the next check has
// no unowned file to warn about. Correcting the source installs the hook.
// spec: hook-resources/a-fully-refused-target-gets-no-hook-file
func TestHookInvariantRefusedOnlyHookCreatesNoFile(t *testing.T) {
	const command = "echo am-refused-only"
	for _, target := range hookInvariantNativeTargets {
		if target == "claude" {
			continue // The registry uses the Claude layout, so its regex matcher is native there.
		}
		for _, machine := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/machine-%v", target, machine), func(t *testing.T) {
				t.Parallel()
				e := newEnv(t)
				registry := hookInvariantRegistry(e, "refused", hookInvariantDocument(hookInvariantGroup("Bash.*", command)))
				root := e.workspace
				if machine {
					root = e.home
					e.WriteRepoConfig("apiVersion: agent-marketplace/v4\nharnesses: [" + target + "]\n")
					e.WriteGlobalConfig(hookInvariantV4Config(target, registry, "hook/PreToolUse-command"))
				} else {
					e.WriteRepoConfig(hookInvariantV4Config(target, registry, "hook/PreToolUse-command"))
				}
				e.InitGitRepo()
				for _, args := range [][]string{{"sync"}, {"sync", "--check"}} {
					r := e.RunAM(args...)
					if r.ExitCode == 0 || !hookInvariantErrorMentions(r.Combined, target, "hook.") {
						t.Fatalf("%v exited %d without a hook refusal:\n%s", args, r.ExitCode, r.Combined)
					}
					if strings.Contains(r.Combined, "ownership.state-missing") {
						t.Fatalf("%v reports missing ownership after a refusal:\n%s", args, r.Combined)
					}
					for _, file := range hookInvariantHookFiles(target, machine) {
						if data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file))); !os.IsNotExist(err) {
							t.Fatalf("%v left %s after refusing the only hook: %v\n%s", args, file, err, data)
						}
					}
				}
				e.WriteFile("/repos/refused/hooks/hooks.json", hookInvariantDocument(hookInvariantGroup("Bash", command)))
				e.MustRunAM("sync")
				if got := hookInvariantLoadedCount(t, target, root, machine, command); got != 1 {
					t.Fatalf("corrected hook loads %d times, want 1", got)
				}
			})
		}
	}
}

// hookInvariantErrorMentions reports whether an error diagnostic in output, a
// top-level "error:" line or an indented line grouped beneath one, contains
// token and every given code.
func hookInvariantErrorMentions(output, token string, codes ...string) bool {
	inError := false
	for _, line := range strings.Split(output, "\n") {
		head := strings.TrimPrefix(line, "Error: ")
		switch {
		case strings.HasPrefix(head, "error: "):
			inError = true
		case strings.HasPrefix(line, "  ") && inError:
		default:
			inError = false
			continue
		}
		matched := strings.Contains(line, token)
		for _, code := range codes {
			matched = matched && strings.Contains(line, code)
		}
		if matched {
			return true
		}
	}
	return false
}

// hookInvariantOutsideReview drops the "Hook changes" listing, whose rows may
// legitimately quote reviewed commands, from rendered output.
func hookInvariantOutsideReview(output string) string {
	var kept []string
	inReview := false
	for _, line := range strings.Split(output, "\n") {
		switch {
		case strings.HasPrefix(line, "Hook changes"):
			inReview = true
		case inReview && strings.HasPrefix(line, "  "):
		default:
			inReview = false
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

// When a registry fails to load, sync refuses without pruning its hooks, so
// sync --check must not predict that a later sync removes them.
// spec: hook-sync-diagnostics/unloadable-hook-source-refuses-without-pending-changes
// spec: hook-sync-diagnostics/loadable-hook-sources-retain-genuine-drift-reports
func TestHookInvariantCheckPredictsNoRemovalForAnUnloadableRegistry(t *testing.T) {
	for _, target := range []string{"factory", "codex"} {
		for _, scope := range []string{"repo", "user"} {
			t.Run(target+"/"+scope, func(t *testing.T) {
				t.Parallel()
				e := newEnv(t)
				const installed, updated = "echo am-unloadable-installed", "echo am-unloadable-updated"
				registry := hookInvariantRegistry(e, "unloadable", hookInvariantDocument(hookInvariantGroup("Bash", installed)))
				base := "apiVersion: agent-marketplace/v4\nharnesses: [" + target + "]\n"
				machine := scope == "user"
				root := e.workspace
				write := e.WriteRepoConfig
				if machine {
					root = e.home
					write = e.WriteGlobalConfig
					e.WriteRepoConfig(base)
				} else {
					e.WriteGlobalConfig(base)
				}
				write(hookInvariantV4Config(target, registry, "hook/PreToolUse-command"))
				e.InitGitRepo()
				e.MustRunAM("sync")
				e.MustRunAM("sync", "--check")
				if got := hookInvariantLoadedCount(t, target, root, machine, installed); got != 1 {
					t.Fatalf("installed hook loads %d times, want 1", got)
				}

				paths := []string{
					filepath.Join(root, filepath.FromSlash(hookInvariantLoadedFileForScope(t, target, machine))),
					filepath.Join(e.workspace, ".agents"),
					filepath.Join(e.home, ".agents"),
				}
				if target == "codex" {
					paths = append(paths, filepath.Join(e.home, ".local", "state", "agent-marketplace", "ownership"))
				}
				snapshot := func() map[string]string {
					state := make(map[string]string, len(paths))
					for _, path := range paths {
						fingerprint, err := pathFingerprint(path)
						if err != nil {
							t.Fatal(err)
						}
						state[path] = fingerprint
					}
					return state
				}
				unchanged := func(before map[string]string) {
					t.Helper()
					for path, want := range before {
						if got, err := pathFingerprint(path); err != nil || got != want {
							t.Fatalf("command changed bytes or metadata of %s: %v", path, err)
						}
					}
				}
				before := snapshot()
				e.WriteFile("/repos/unloadable/hooks/hooks.json", `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"echo x","Command":"echo y"}]}]}}`)
				for _, args := range [][]string{{"sync", "--check"}, {"sync"}} {
					result := e.RunAM(args...)
					if result.ExitCode != 1 || !hookInvariantErrorMentions(result.Combined, "json.duplicate-key") {
						t.Fatalf("%v did not report the load refusal (exit %d):\n%s", args, result.ExitCode, result.Combined)
					}
					for _, forbidden := range []string{"Hook changes", "Deselecting hooks removes", "out of sync", "materialize.hook.review-pending", installed} {
						if strings.Contains(result.Combined, forbidden) {
							t.Errorf("%v predicts changes after a load refusal (%q):\n%s", args, forbidden, result.Combined)
						}
					}
					unchanged(before)
					if got := hookInvariantLoadedCount(t, target, root, machine, installed); got != 1 {
						t.Fatalf("%v left %d loaded copies, want 1", args, got)
					}
				}

				// A valid source must still produce a real replacement review.
				e.WriteFile("/repos/unloadable/hooks/hooks.json", hookInvariantDocument(hookInvariantGroup("Bash", updated)))
				check := e.RunAM("sync", "--check")
				for _, want := range []string{"Hook changes (pending, not written):", " replace ", updated, "out of sync"} {
					if check.ExitCode != 1 || !strings.Contains(check.Combined, want) {
						t.Fatalf("valid replacement lacks %q (exit %d):\n%s", want, check.ExitCode, check.Combined)
					}
				}
				unchanged(before)
				e.MustRunAM("sync")
				if got := hookInvariantLoadedCount(t, target, root, machine, updated); got != 1 {
					t.Fatalf("replacement loads %d updated copies, want 1", got)
				}
				if got := hookInvariantLoadedCount(t, target, root, machine, installed); got != 0 {
					t.Fatalf("replacement left %d old copies, want 0", got)
				}

				// Deselecting a loadable source must still report and apply removal.
				write(base)
				before = snapshot()
				check = e.RunAM("sync", "--check")
				for _, want := range []string{"Hook changes (pending, not written):", " remove ", updated, "Deselecting hooks removes", "out of sync"} {
					if check.ExitCode != 1 || !strings.Contains(check.Combined, want) {
						t.Fatalf("valid removal lacks %q (exit %d):\n%s", want, check.ExitCode, check.Combined)
					}
				}
				unchanged(before)
				e.MustRunAM("sync")
				if got := hookInvariantLoadedCount(t, target, root, machine, updated); got != 0 {
					t.Fatalf("deselection left %d loaded copies, want 0", got)
				}
				e.MustRunAM("sync", "--check")
			})
		}
	}
}
