package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// spec: model-catalog-audit/nightly-proposals-require-catalog-changes
// spec: model-catalog-audit/invalid-proposal-or-failed-publication
// spec: model-catalog-audit/closed-or-merged-review-leaves-a-branch
// spec: model-catalog-audit/active-review-changes-ownership
// spec: model-catalog-audit/publication-validates-conversion-and-uses-the-proposal-title
func TestNightlyProposalRequiresCatalogChanges(t *testing.T) {
	var script string
	for _, step := range nightlyWorkflowSteps(t, "model-catalog-drift-pr") {
		if strings.Contains(step.Run, "./tools/model-catalog-audit propose") {
			script = step.Run
		}
	}
	if script == "" {
		t.Fatal("proposal workflow script missing")
	}
	bin := t.TempDir()
	toolDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	// Reuse the modules already needed by go test, but share a private build cache across rows.
	modCache, err := exec.CommandContext(t.Context(), goBin, "env", "GOMODCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOMODCACHE", strings.TrimSpace(string(modCache)))
	t.Setenv("GOCACHE", t.TempDir())
	t.Setenv("GOENV", "off")
	for name, content := range map[string]string{
		"make": `#!/bin/sh
[ "$1" = model-catalog-check ] || exit 1
if [ "${FAIL_CHECK:-0}" = 1 ]; then echo 'fixture: offline checks failed'; exit 1; fi
`,
		"go": `#!/bin/sh
set -eu
case "$1" in
  run) "$GO_BIN" -C "$AUDIT_TOOL_DIR" run . propose --root "$PWD"
       if [ "$INJECT_BASELINE_EDIT" = 1 ]; then
         printf '\n' >> tools/model-catalog-audit/baselines.json
       fi ;;
  test) exit 0 ;;
  *) exit 1 ;;
esac
`,
		"gh": `#!/bin/sh
printf '%s\n' "$*" >> "$GH_CALLS"
case "$1 $2" in
  'api --paginate') printf '%s\n' "$REVIEWS" ;;
  'pr list') printf '%s' "$EXISTING_PR" ;;
  'pr create'|'pr edit') [ "$FAIL_PUBLICATION" != 1 ] ;;
  *) exit 1 ;;
esac
`,
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	const claudeCatalog = "schema: 1\nharness: claude\nsurfaces:\n  subagent:\n    model_field: model\nmodels:\n  anthropic/claude-opus-5:\n    model: claude-opus-5\n"
	for _, tt := range []struct {
		name         string
		domain       string
		model        string
		baselineEdit string
		existingPR   string
		wantPR       bool
		stale        string
		human        bool
		failCheck    bool
		failPublish  bool
		race         bool
	}{
		{name: "model documentation"},
		{name: "hook documentation", domain: "hookpolicy"},
		{name: "tool documentation", domain: "toolpolicy"},
		{name: "manual candidate and evidence drift", model: "gemma-4-31b-it"},
		{name: "ambiguous provider mapping", model: "shared-model"},
		{name: "baseline-only defense", baselineEdit: "1"},
		{name: "existing hash-only PR is left untouched", existingPR: "797"},
		{name: "actual catalog addition", model: "claude-sonnet-5-5", wantPR: true},
		{name: "existing PR gets catalog addition", model: "claude-sonnet-5-5", existingPR: "797", wantPR: true},
		{name: "closed human-edited branch", model: "claude-sonnet-5-5", stale: "closed", human: true, wantPR: true},
		{name: "merged bot branch", model: "claude-sonnet-5-5", stale: "merged", wantPR: true},
		{name: "open human-edited branch", model: "claude-sonnet-5-5", existingPR: "797", human: true},
		{name: "invalid proposal", model: "claude-sonnet-5-5", failCheck: true},
		{name: "failed publication", model: "claude-sonnet-5-5", failPublish: true, wantPR: true},
		{name: "head changes during publication", model: "claude-sonnet-5-5", existingPR: "797", race: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			catalogs := map[string]string{"claude": claudeCatalog}
			if tt.model == "shared-model" {
				catalogs["codex"] = "schema: 1\nharness: codex\nmodels: {first/shared-model: {model: shared-model}}\n"
				catalogs["factory"] = "schema: 1\nharness: factory\nmodels: {second/shared-model: {model: shared-model}}\n"
			}
			root := writeProposeTree(t, catalogs)
			before := readProposeFile(t, root, baselinesPath)
			temp := t.TempDir()
			t.Setenv("HOME", t.TempDir())
			calls := filepath.Join(temp, "gh-calls")
			summary := filepath.Join(temp, "summary")
			for _, path := range []string{calls, summary} {
				if err := os.WriteFile(path, nil, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			findings := []finding{{Code: "source.evidence-changed"}}
			if tt.model != "" {
				findings = append(findings, finding{Code: "catalog.model-missing", Model: tt.model})
			}
			r := proposeReport(sourceReport{Name: "claude-models", Harness: "claude", CatalogDomain: tt.domain, URL: proposeSourceURL, Status: "drift", ObservedSHA256: digest([]byte("changed evidence")), Findings: findings})
			if err := os.WriteFile(filepath.Join(temp, "report.json"), []byte(mustJSON(t, r)), 0o644); err != nil {
				t.Fatal(err)
			}
			env := []string{}
			for _, value := range os.Environ() {
				if !strings.HasPrefix(value, "GIT_") {
					env = append(env, value)
				}
			}
			env = append(env, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
				"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
				"GIT_CONFIG_COUNT=2", "GIT_CONFIG_KEY_0=core.hooksPath", "GIT_CONFIG_VALUE_0=/dev/null",
				"GIT_CONFIG_KEY_1=commit.gpgsign", "GIT_CONFIG_VALUE_1=false",
				"GIT_AUTHOR_NAME=github-actions[bot]", "GIT_COMMITTER_NAME=github-actions[bot]",
				"GIT_AUTHOR_EMAIL=41898282+github-actions[bot]@users.noreply.github.com",
				"GIT_COMMITTER_EMAIL=41898282+github-actions[bot]@users.noreply.github.com",
				"GO_BIN="+goBin, "AUDIT_TOOL_DIR="+toolDir, "INJECT_BASELINE_EDIT="+tt.baselineEdit, "GH_CALLS="+calls, "EXISTING_PR="+tt.existingPR,
				"RUNNER_TEMP="+temp, "REPORT_DIR="+temp, "GITHUB_STEP_SUMMARY="+summary,
				"DEFAULT_BRANCH=main", "RUN_ID=123", "RUN_ATTEMPT=1", "GITHUB_REPOSITORY=Adyen/agent-marketplace")
			if tt.failCheck {
				env = append(env, "FAIL_CHECK=1")
			}
			if tt.failPublish {
				env = append(env, "FAIL_PUBLICATION=1")
			}
			run := func(command string, args ...string) string {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
				defer cancel()
				cmd := exec.CommandContext(ctx, command, args...)
				cmd.Dir, cmd.Env = root, env
				output, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("%s %v: %v\n%s", command, args, err, output)
				}
				return string(output)
			}
			remote := filepath.Join(temp, "remote.git")
			run("git", "init", "--bare", remote)
			run("git", "init", "-b", "main")
			run("git", "add", ".")
			run("git", "commit", "-m", "fixture")
			run("git", "remote", "add", "origin", remote)
			var remoteBaselinesBefore string
			const branch = "automation/model-catalog-drift"
			var oldSHA string
			if tt.existingPR != "" || tt.stale != "" {
				run("git", "switch", "-c", "automation/model-catalog-drift")
				existingBaselines := strings.Replace(before, `"checked": "2026-09-23"`, `"checked": "2026-10-18"`, 1)
				if err := os.WriteFile(filepath.Join(root, baselinesPath), []byte(existingBaselines), 0o644); err != nil {
					t.Fatal(err)
				}
				run("git", "add", baselinesPath)
				if tt.human {
					run("git", "commit", "--author=Human <human@example.org>", "-m", "human baseline review")
				} else {
					run("git", "commit", "-m", "existing baseline-only proposal")
				}
				oldSHA = strings.TrimSpace(run("git", "rev-parse", "HEAD"))
				run("git", "push", "origin", "HEAD:refs/heads/automation/model-catalog-drift")
				remoteBaselinesBefore = run("git", "--git-dir", remote, "show", "refs/heads/automation/model-catalog-drift:"+baselinesPath)
				if remoteBaselinesBefore == before {
					t.Fatal("existing proposal must have distinct baseline content")
				}
				run("git", "switch", "main")
			}
			remoteBefore := run("git", "ls-remote", "--heads", "origin")
			reviews := "[[]]"
			if tt.existingPR != "" {
				reviews = `[[{"number":797,"state":"open","user":{"id":41898282},"head":{"ref":"` + branch + `","sha":"` + oldSHA + `","repo":{"id":1}},"base":{"ref":"main","repo":{"id":1}}}]]`
			}
			env = append(env, "REVIEWS="+reviews)
			if tt.race {
				hook := "#!/bin/sh\nset -eu\ngit --git-dir=\"$2\" update-ref refs/heads/" + branch + " \"$(git rev-parse HEAD^)\"\n"
				hooks := t.TempDir()
				if err := os.WriteFile(filepath.Join(hooks, "pre-push"), []byte(hook), 0o755); err != nil {
					t.Fatal(err)
				}
				env = append(env, "GIT_CONFIG_KEY_0=core.hooksPath", "GIT_CONFIG_VALUE_0="+hooks)
			}
			cmd := exec.CommandContext(t.Context(), "bash", "-c", script)
			cmd.Dir, cmd.Env = root, env
			output, workflowErr := cmd.CombinedOutput()
			if (workflowErr != nil) != (tt.failCheck || tt.failPublish || tt.race) {
				t.Fatalf("workflow error = %v\n%s", workflowErr, output)
			}
			ghCalls, err := os.ReadFile(calls)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(string(ghCalls), "pr create "); got != (tt.wantPR && tt.existingPR == "") {
				t.Fatalf("created PR = %t, want %t:\n%s", got, tt.wantPR, ghCalls)
			}
			if got := strings.Contains(string(ghCalls), "pr edit "); got != (tt.wantPR && tt.existingPR != "") {
				t.Fatalf("edited PR = %t, want %t:\n%s", got, tt.wantPR, ghCalls)
			}
			if tt.wantPR && !strings.Contains(string(ghCalls), "--title Add "+tt.model+" to Claude") {
				t.Fatalf("missing model-specific review title: %s", ghCalls)
			}
			if strings.Contains(string(ghCalls), "pr close ") {
				t.Fatal("proposal must not automatically close an existing PR")
			}
			if tt.race {
				if !strings.Contains(string(output), "failed to push some refs") {
					t.Fatalf("expected the raced push to be refused:\n%s", output)
				}
				if got := run("git", "ls-remote", "--heads", "origin", branch); !strings.HasPrefix(got, strings.TrimSpace(run("git", "rev-parse", "HEAD^"))+"\t") {
					t.Fatalf("concurrent remote head was not preserved: %s", got)
				}
				return
			}
			remoteAfter := run("git", "ls-remote", "--heads", "origin")
			published := remoteAfter != remoteBefore
			if published != tt.wantPR {
				t.Fatalf("published branch = %t, want %t", published, tt.wantPR)
			}
			if tt.baselineEdit == "" && readProposeFile(t, root, baselinesPath) != before {
				t.Fatal("workflow changed reviewed baselines")
			}
			if tt.wantPR {
				if tt.stale != "" && !strings.Contains(remoteAfter, remoteBefore) {
					t.Fatalf("stale review branch changed:\nbefore %s\nafter %s", remoteBefore, remoteAfter)
				}
				if tt.existingPR != "" && !strings.HasSuffix(strings.TrimSpace(remoteAfter), "refs/heads/"+branch) {
					t.Fatalf("proposal did not reuse the current review branch:\n%s", remoteAfter)
				}
				if got := run("git", "show", "--format=", "--name-only", "HEAD"); strings.TrimSpace(got) != catalogPath("claude") {
					t.Fatalf("proposal committed unexpected files:\n%s", got)
				}
			} else if tt.human && tt.existingPR != "" {
				alert, err := os.ReadFile(summary)
				if err != nil || !strings.Contains(strings.ToLower(string(alert)), "human") {
					t.Fatalf("missing human handoff: %v\n%s", err, alert)
				}
			} else if tt.failCheck {
				if !strings.Contains(string(output), "offline checks failed") {
					t.Fatalf("validation failure not reported:\n%s", output)
				}
			} else {
				alert, err := os.ReadFile(summary)
				if err != nil || !strings.Contains(string(alert), "Evidence drift requiring review") || !strings.Contains(string(alert), "No catalog changes proposed") {
					t.Fatalf("missing evidence-only alert: %v\n%s", err, alert)
				}
				if tt.model != "" && (!strings.Contains(string(alert), "Needs a manual catalog entry") || !strings.Contains(string(alert), tt.model)) {
					t.Fatalf("missing manual review candidate %s:\n%s", tt.model, alert)
				}
				if readProposeFile(t, root, catalogPath("claude")) != claudeCatalog {
					t.Fatal("non-actionable proposal edited the catalog")
				}
				if tt.existingPR != "" {
					if got := run("git", "--git-dir", remote, "show", "refs/heads/automation/model-catalog-drift:"+baselinesPath); got != remoteBaselinesBefore {
						t.Fatal("no-change workflow rewrote existing proposal baselines")
					}
					if got := run("git", "--git-dir", remote, "show", "refs/heads/automation/model-catalog-drift:"+catalogPath("claude")); got != claudeCatalog {
						t.Fatal("no-change workflow rewrote the remote catalog")
					}
				}
			}
		})
	}
}
