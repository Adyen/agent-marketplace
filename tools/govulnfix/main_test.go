package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestBuildPlan(t *testing.T) {
	t.Parallel()

	const mainMod = "github.com/Adyen/agent-marketplace"

	tests := []struct {
		name         string
		currentGo    string
		input        string
		wantResult   string
		wantGoBump   *goBumpPlan
		wantModules  []moduleBumpPlan
		wantManual   []manualItem
		wantErrMatch string
	}{
		{
			name:         "missing config fails closed",
			currentGo:    "1.27.4",
			input:        `{"progress":{"message":"scanning"}}`,
			wantErrMatch: "no govulncheck config message",
		},
		{
			name:         "invalid json fails closed",
			currentGo:    "1.27.4",
			input:        `{"config":`,
			wantErrMatch: "decode govulncheck JSON",
		},
		{
			name:       "clean scan with no findings",
			currentGo:  "1.27.5",
			input:      `{"config":{"protocol_version":"v1.0.0","scan_level":"symbol","go_version":"go1.27.5"}}`,
			wantResult: resultClean,
		},
		{
			name:      "ignores uncalled module and package findings in symbol scan mode",
			currentGo: "1.27.4",
			input: strings.Join([]string{
				`{"config":{"protocol_version":"v1.0.0","scan_level":"symbol"}}`,
				`{"finding":{"osv":"GO-2026-0001","fixed_version":"v0.64.0","trace":[{"module":"golang.org/x/net","version":"v0.62.0"}]}}`,
				`{"finding":{"osv":"GO-2026-0001","fixed_version":"v0.64.0","trace":[{"module":"golang.org/x/net","version":"v0.62.0","package":"golang.org/x/net/http2"}]}}`,
			}, "\n"),
			wantResult: resultClean,
		},
		{
			name:      "honors package scan level",
			currentGo: "1.27.4",
			input: strings.Join([]string{
				`{"config":{"protocol_version":"v1.0.0","scan_level":"package"}}`,
				`{"finding":{"osv":"GO-2026-0001","fixed_version":"v0.64.0","trace":[{"module":"golang.org/x/net","version":"v0.62.0","package":"golang.org/x/net/http2"}]}}`,
			}, "\n"),
			wantResult: resultApplied,
			wantModules: []moduleBumpPlan{
				{Path: "golang.org/x/net", From: "v0.62.0", To: "v0.64.0", OSVs: []string{"GO-2026-0001"}},
			},
		},
		{
			name:      "real mixed stdlib and module findings pick highest fixed versions and deduplicate traces",
			currentGo: "1.27.4",
			input: strings.Join([]string{
				`{"config":{"protocol_version":"v1.0.0","scan_level":"symbol","go_version":"go1.27.4"}}`,
				`{"osv":{"id":"GO-2026-7052","aliases":["CVE-2026-0001"],"summary":"HTTP/2 stream handling issue"}}`,
				`{"osv":{"id":"GO-2026-6813","summary":"JWE parsing resource exhaustion"}}`,
				// Multiple symbol traces for the same OSV + stdlib.
				`{"finding":{"osv":"GO-2026-7052","fixed_version":"v1.27.5","trace":[{"module":"stdlib","version":"v1.27.4","package":"net/http","function":"Serve"}]}}`,
				`{"finding":{"osv":"GO-2026-7052","fixed_version":"v1.27.5","trace":[{"module":"stdlib","version":"v1.27.4","package":"net/http","function":"ListenAndServe"}]}}`,
				// Same OSV also affects x/net.
				`{"finding":{"osv":"GO-2026-7052","fixed_version":"v0.64.0","trace":[{"module":"golang.org/x/net","version":"v0.62.0","package":"golang.org/x/net/http2","function":"ServeConn"}]}}`,
				// Earlier fix version for x/net must not downgrade higher fix version.
				`{"finding":{"osv":"GO-2026-7051","fixed_version":"v0.63.0","trace":[{"module":"golang.org/x/net","version":"v0.62.0","package":"golang.org/x/net/http2","function":"ConfigureServer"}]}}`,
				// Indirect module with multiple findings.
				`{"finding":{"osv":"GO-2026-6810","fixed_version":"v4.1.5","trace":[{"module":"github.com/go-jose/go-jose/v4","version":"v4.1.4","package":"github.com/go-jose/go-jose/v4","function":"ParseEncrypted"}]}}`,
				`{"finding":{"osv":"GO-2026-6813","fixed_version":"v4.1.6","trace":[{"module":"github.com/go-jose/go-jose/v4","version":"v4.1.4","package":"github.com/go-jose/go-jose/v4","function":"ParseSigned"}]}}`,
			}, "\n"),
			wantResult: resultApplied,
			wantGoBump: &goBumpPlan{
				From: "1.27.4",
				To:   "1.27.5",
				OSVs: []string{"GO-2026-7052"},
			},
			wantModules: []moduleBumpPlan{
				{Path: "github.com/go-jose/go-jose/v4", From: "v4.1.4", To: "v4.1.6", OSVs: []string{"GO-2026-6810", "GO-2026-6813"}},
				{Path: "golang.org/x/net", From: "v0.62.0", To: "v0.64.0", OSVs: []string{"GO-2026-7051", "GO-2026-7052"}},
			},
		},
		{
			name:      "refuses cross-minor Go upgrade and major module upgrade into manual review",
			currentGo: "1.27.5",
			input: strings.Join([]string{
				`{"config":{"protocol_version":"v1.0.0","scan_level":"symbol"}}`,
				`{"finding":{"osv":"GO-2026-9001","fixed_version":"v1.28.0","trace":[{"module":"stdlib","version":"v1.27.5","package":"crypto/tls","function":"Dial"}]}}`,
				`{"finding":{"osv":"GO-2026-9002","fixed_version":"v2.0.0","trace":[{"module":"example.com/foo","version":"v1.9.0","package":"example.com/foo","function":"Run"}]}}`,
				`{"finding":{"osv":"GO-2026-9003","fixed_version":"","trace":[{"module":"example.com/bar","version":"v0.5.0","package":"example.com/bar","function":"Parse"}]}}`,
				`{"finding":{"osv":"GO-2026-9004","fixed_version":"v5.3.0","trace":[{"module":"github.com/Adyen/agent-marketplace","version":"v5.2.0","package":"github.com/Adyen/agent-marketplace/internal/config","function":"Load"}]}}`,
			}, "\n"),
			wantResult: resultManualOnly,
			wantManual: []manualItem{
				{OSV: "GO-2026-9001", Module: "stdlib", From: "v1.27.5", Fixed: "v1.28.0", Reason: "requires Go minor upgrade 1.27.5 -> 1.28.0"},
				{OSV: "GO-2026-9002", Module: "example.com/foo", From: "v1.9.0", Fixed: "v2.0.0", Reason: "requires major version upgrade v1.9.0 -> v2.0.0"},
				{OSV: "GO-2026-9003", Module: "example.com/bar", From: "v0.5.0", Fixed: "", Reason: "no fixed version published upstream"},
				{OSV: "GO-2026-9004", Module: mainMod, From: "v5.2.0", Fixed: "v5.3.0", Reason: "finding is in the main module and requires a code change"},
			},
		},
		{
			name:      "rejects invalid module paths into manual review",
			currentGo: "1.27.5",
			input: strings.Join([]string{
				`{"config":{"protocol_version":"v1.0.0","scan_level":"symbol"}}`,
				`{"finding":{"osv":"GO-2026-9999","fixed_version":"v1.2.3","trace":[{"module":"-bad-flag","version":"v1.0.0","package":"-bad-flag","function":"F"}]}}`,
			}, "\n"),
			wantResult: resultManualOnly,
			wantManual: []manualItem{
				{OSV: "GO-2026-9999", Module: "-bad-flag", From: "v1.0.0", Fixed: "v1.2.3", Reason: `invalid module path "-bad-flag"`},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			plan, err := buildPlan(strings.NewReader(tt.input), mainMod, tt.currentGo)
			if tt.wantErrMatch != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErrMatch) {
					t.Fatalf("err = %v, want substring %q", err, tt.wantErrMatch)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := plan.result(); got != tt.wantResult {
				t.Fatalf("result = %q, want %q", got, tt.wantResult)
			}
			if (plan.GoBump == nil) != (tt.wantGoBump == nil) {
				t.Fatalf("GoBump = %+v, want %+v", plan.GoBump, tt.wantGoBump)
			}
			if plan.GoBump != nil && (plan.GoBump.From != tt.wantGoBump.From || plan.GoBump.To != tt.wantGoBump.To || !slices.Equal(plan.GoBump.OSVs, tt.wantGoBump.OSVs)) {
				t.Fatalf("GoBump = %+v, want %+v", plan.GoBump, tt.wantGoBump)
			}
			if len(plan.ModuleBumps) != len(tt.wantModules) {
				t.Fatalf("ModuleBumps = %+v, want %+v", plan.ModuleBumps, tt.wantModules)
			}
			for i := range plan.ModuleBumps {
				got, want := plan.ModuleBumps[i], tt.wantModules[i]
				if got.Path != want.Path || got.From != want.From || got.To != want.To || !slices.Equal(got.OSVs, want.OSVs) {
					t.Fatalf("ModuleBumps[%d] = %+v, want %+v", i, got, want)
				}
			}
			if !slices.Equal(plan.ManualItems, tt.wantManual) {
				t.Fatalf("ManualItems = %+v, want %+v", plan.ManualItems, tt.wantManual)
			}
		})
	}
}

func TestRepoGoPinsMatchGoMod(t *testing.T) {
	t.Parallel()

	repoRoot := filepath.Join("..", "..")
	_, currentGo, err := readGoModInfo(repoRoot)
	if err != nil {
		t.Fatalf("readGoModInfo: %v", err)
	}
	if err := validateGoPins(repoRoot, currentGo); err != nil {
		t.Fatalf("repository Go version pins drifted from go.mod (%s): %v", currentGo, err)
	}
}

func TestApplyGoPatchBump(t *testing.T) {
	t.Parallel()

	t.Run("updates every pinned file and preserves permissions", func(t *testing.T) {
		t.Parallel()
		root := writeFakeGoPinTree(t, "1.27.4")
		scriptPath := filepath.Join(root, "scripts", "security-race.sh")
		if err := os.Chmod(scriptPath, 0o755); err != nil {
			t.Fatal(err)
		}

		changed, err := applyGoPatchBump(root, "1.27.4", "1.27.5")
		if err != nil {
			t.Fatalf("applyGoPatchBump: %v", err)
		}
		if len(changed) != len(goPinRules) {
			t.Fatalf("changed %d files, want %d", len(changed), len(goPinRules))
		}
		if err := validateGoPins(root, "1.27.5"); err != nil {
			t.Fatalf("post-bump validation failed: %v", err)
		}
		info, err := os.Stat(scriptPath)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o755 {
			t.Fatalf("scripts/security-race.sh mode = %o, want 755", info.Mode().Perm())
		}
	})

	t.Run("fails closed without partial writes when one file drifted", func(t *testing.T) {
		t.Parallel()
		root := writeFakeGoPinTree(t, "1.27.4")
		drifted := filepath.Join(root, "site", "tests", "public-site.test.ts")
		if err := os.WriteFile(drifted, []byte("assert.ok(quickStart.includes('Go 1.27.3'))\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		if _, err := applyGoPatchBump(root, "1.27.4", "1.27.5"); err == nil {
			t.Fatal("expected error for drifted pin, got nil")
		}
		goMod, err := os.ReadFile(filepath.Join(root, "go.mod"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(goMod), "go 1.27.4") {
			t.Fatalf("go.mod was modified despite fail-closed error:\n%s", goMod)
		}
	})
}

func TestRenderArtifacts(t *testing.T) {
	t.Parallel()

	plan := remediationPlan{
		CurrentGo: "1.27.4",
		TargetGo:  "1.27.5",
		GoBump: &goBumpPlan{
			From: "1.27.4",
			To:   "1.27.5",
			OSVs: []string{"GO-2026-7052"},
		},
		ModuleBumps: []moduleBumpPlan{
			{Path: "github.com/go-jose/go-jose/v4", From: "v4.1.4", To: "v4.1.6", OSVs: []string{"GO-2026-6813"}},
			{Path: "golang.org/x/net", From: "v0.62.0", To: "v0.64.0", OSVs: []string{"GO-2026-7052"}},
		},
		OSVMeta: map[string]osvEntry{
			"GO-2026-7052": {ID: "GO-2026-7052", Aliases: []string{"CVE-2026-0001"}, Summary: "HTTP/2 flaw"},
		},
	}

	if got, want := renderPRTitle(plan), "chore(security): patch govulncheck findings (Go 1.27.5, go-jose/v4, x/net)"; got != want {
		t.Fatalf("title = %q, want %q", got, want)
	}
	commitMsg := renderCommitMessage(plan)
	if !strings.Contains(commitMsg, "Spec-Impact: none — automated toolchain and dependency security updates, no behavior change") {
		t.Fatalf("commit message missing Spec-Impact trailer:\n%s", commitMsg)
	}
	body := renderPRBody(plan)
	for _, want := range []string{
		"## Applied updates",
		"[GO-2026-7052](https://pkg.go.dev/vuln/GO-2026-7052)",
		"`github.com/go-jose/go-jose/v4`",
		"HTTP/2 flaw",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("PR body missing %q:\n%s", want, body)
		}
	}
	goGet := renderGoGetTargets(plan.ModuleBumps)
	if goGet != "github.com/go-jose/go-jose/v4@v4.1.6\ngolang.org/x/net@v0.64.0\n" {
		t.Fatalf("go get targets = %q", goGet)
	}
}

func TestRemediationWorkflow(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "govulncheck-remediation.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var wf struct {
		Permissions map[string]any `yaml:"permissions"`
		Jobs        map[string]struct {
			Permissions map[string]string `yaml:"permissions"`
			Steps       []struct {
				Name string `yaml:"name"`
				Uses string `yaml:"uses"`
				Run  string `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(body, &wf); err != nil {
		t.Fatal(err)
	}
	if len(wf.Permissions) != 0 {
		t.Fatalf("top-level permissions must be empty, got %v", wf.Permissions)
	}
	job, ok := wf.Jobs["remediate"]
	if !ok {
		t.Fatal("missing remediate job")
	}
	if job.Permissions["contents"] != "write" || job.Permissions["pull-requests"] != "write" {
		t.Fatalf("unexpected job permissions: %v", job.Permissions)
	}
	var script string
	for _, step := range job.Steps {
		if step.Uses != "" {
			parts := strings.Split(step.Uses, "@")
			if len(parts) != 2 || len(parts[1]) != 40 {
				t.Fatalf("step %q uses unpinned action %q", step.Name, step.Uses)
			}
		}
		if strings.Contains(step.Run, "./tools/govulnfix") {
			script = step.Run
		}
	}
	if script == "" {
		t.Fatal("remediation workflow script missing")
	}

	// Build real govulnfix binary once for workflow execution tests.
	bin := t.TempDir()
	tool := filepath.Join(bin, "govulnfix")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", tool, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build govulnfix: %v\n%s", err, output)
	}

	for name, content := range map[string]string{
		"go": `#!/bin/sh
set -eu
printf '%s | GOTOOLCHAIN=%s GOWORK=%s\n' "$*" "${GOTOOLCHAIN:-}" "${GOWORK:-}" >> "$GO_CALLS"
case "$1" in
  run)
    case "$2" in
      golang.org/x/vuln/cmd/govulncheck@latest)
        if [ "${3:-}" = "-json" ]; then
          cat "$VULN_REPORT"
        else
          exit "${VERIFY_VULN_EXIT:-0}"
        fi
        ;;
      ./tools/govulnfix)
        shift 2
        exec "$GOVULNFIX_TOOL" "$@"
        ;;
      *) exit 1 ;;
    esac
    ;;
  get)
    # Simulate updating go.mod when bumping a module.
    printf '\n// bumped: %s\n' "$*" >> go.mod
    ;;
  mod)
    exit 0
    ;;
  work)
    exit 0
    ;;
  test)
    exit 0
    ;;
  *) exit 1 ;;
esac
`,
		"make": `#!/bin/sh
set -eu
printf '%s | GOTOOLCHAIN=%s\n' "$*" "${GOTOOLCHAIN:-}" >> "$MAKE_CALLS"
exit 0
`,
		"gh": `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$GH_CALLS"
if [ "$1 $2" = "pr list" ]; then
  printf '%s' "${EXISTING_PR:-}"
fi
`,
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	const (
		cleanJSON  = `{"config":{"protocol_version":"v1.0.0","scan_level":"symbol"}}`
		manualJSON = `{"config":{"protocol_version":"v1.0.0","scan_level":"symbol"}}
{"finding":{"osv":"GO-2026-9999","fixed_version":"","trace":[{"module":"example.com/unfixed","version":"v1.0.0","package":"example.com/unfixed","function":"Run"}]}}`
		stdlibAndModJSON = `{"config":{"protocol_version":"v1.0.0","scan_level":"symbol"}}
{"osv":{"id":"GO-2026-7052","summary":"HTTP/2 flaw"}}
{"finding":{"osv":"GO-2026-7052","fixed_version":"v1.27.5","trace":[{"module":"stdlib","version":"v1.27.4","package":"net/http","function":"Serve"}]}}
{"finding":{"osv":"GO-2026-7052","fixed_version":"v0.64.0","trace":[{"module":"golang.org/x/net","version":"v0.62.0","package":"golang.org/x/net/http2","function":"ServeConn"}]}}`
	)

	cases := []struct {
		name        string
		report      string
		existingPR  string
		humanPush   bool
		wantFail    bool
		wantCreate  bool
		wantEdit    bool
		wantPush    bool
		wantSummary string
	}{
		{
			name:   "clean scan opens no PR",
			report: cleanJSON,
		},
		{
			name:        "manual-only findings fail with summary and no PR",
			report:      manualJSON,
			wantFail:    true,
			wantSummary: "Needs manual review",
		},
		{
			name:       "stdlib and module findings bump files and open PR",
			report:     stdlibAndModJSON,
			wantCreate: true,
			wantPush:   true,
		},
		{
			name:       "existing bot PR is updated via gh pr edit",
			report:     stdlibAndModJSON,
			existingPR: "42",
			wantEdit:   true,
			wantPush:   true,
		},
		{
			name:       "human commit on remediation branch is left untouched",
			report:     stdlibAndModJSON,
			existingPR: "42",
			humanPush:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := writeFakeGoPinTree(t, "1.27.4")
			temp := t.TempDir()
			reportPath := filepath.Join(temp, "report.json")
			if err := os.WriteFile(reportPath, []byte(tc.report), 0o644); err != nil {
				t.Fatal(err)
			}
			ghCalls := filepath.Join(temp, "gh-calls")
			goCalls := filepath.Join(temp, "go-calls")
			makeCalls := filepath.Join(temp, "make-calls")
			summary := filepath.Join(temp, "summary")

			env := make([]string, 0, len(os.Environ())+16)
			for _, kv := range os.Environ() {
				if !strings.HasPrefix(kv, "GIT_") {
					env = append(env, kv)
				}
			}
			env = append(env,
				"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
				"GIT_CONFIG_GLOBAL=/dev/null",
				"GIT_CONFIG_NOSYSTEM=1",
				"GIT_CONFIG_COUNT=2",
				"GIT_CONFIG_KEY_0=core.hooksPath", "GIT_CONFIG_VALUE_0=/dev/null",
				"GIT_CONFIG_KEY_1=commit.gpgsign", "GIT_CONFIG_VALUE_1=false",
				"GIT_AUTHOR_NAME=github-actions[bot]",
				"GIT_COMMITTER_NAME=github-actions[bot]",
				"GIT_AUTHOR_EMAIL=41898282+github-actions[bot]@users.noreply.github.com",
				"GIT_COMMITTER_EMAIL=41898282+github-actions[bot]@users.noreply.github.com",
				"GOVULNFIX_TOOL="+tool,
				"VULN_REPORT="+reportPath,
				"GH_CALLS="+ghCalls,
				"GO_CALLS="+goCalls,
				"MAKE_CALLS="+makeCalls,
				"EXISTING_PR="+tc.existingPR,
				"RUNNER_TEMP="+temp,
				"GITHUB_STEP_SUMMARY="+summary,
				"DEFAULT_BRANCH=main",
				"HAS_CUSTOM_TOKEN=false",
			)

			runGit := func(args ...string) string {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
				defer cancel()
				cmd := exec.CommandContext(ctx, "git", args...)
				cmd.Dir = root
				cmd.Env = env
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
				return string(out)
			}

			remote := filepath.Join(temp, "remote.git")
			runGit("init", "--bare", remote)
			runGit("init", "-b", "main")
			runGit("add", ".")
			runGit("commit", "-m", "fixture")
			runGit("remote", "add", "origin", remote)

			if tc.existingPR != "" {
				runGit("switch", "-c", "automation/govulncheck-fix")
				if err := os.WriteFile(filepath.Join(root, "go.mod"), append(mustRead(t, filepath.Join(root, "go.mod")), []byte("\n// prior branch\n")...), 0o644); err != nil {
					t.Fatal(err)
				}
				runGit("add", "go.mod")
				if tc.humanPush {
					runGit("-c", "user.name=Dev", "-c", "user.email=dev@example.com", "commit", "--author=Dev <dev@example.com>", "-m", "human commit")
				} else {
					runGit("commit", "-m", "prior bot commit")
				}
				runGit("push", "origin", "HEAD:refs/heads/automation/govulncheck-fix")
				runGit("switch", "main")
			}

			remoteBefore := runGit("ls-remote", "--heads", "origin", "automation/govulncheck-fix")

			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, "bash", "-c", script)
			cmd.Dir = root
			cmd.Env = env
			var outBuf bytes.Buffer
			cmd.Stdout = &outBuf
			cmd.Stderr = &outBuf
			err := cmd.Run()
			if (err != nil) != tc.wantFail {
				t.Fatalf("workflow err = %v, wantFail = %t\noutput:\n%s", err, tc.wantFail, outBuf.String())
			}

			remoteAfter := runGit("ls-remote", "--heads", "origin", "automation/govulncheck-fix")
			if pushed := remoteAfter != remoteBefore; pushed != tc.wantPush {
				t.Fatalf("pushed = %t, want %t (before=%q after=%q)", pushed, tc.wantPush, remoteBefore, remoteAfter)
			}

			ghBytes, _ := os.ReadFile(ghCalls)
			ghLog := string(ghBytes)
			if got := strings.Contains(ghLog, "pr create "); got != tc.wantCreate {
				t.Fatalf("pr create = %t, want %t\ngh calls:\n%s", got, tc.wantCreate, ghLog)
			}
			if got := strings.Contains(ghLog, "pr edit 42 --title "); got != tc.wantEdit {
				t.Fatalf("pr edit = %t, want %t\ngh calls:\n%s", got, tc.wantEdit, ghLog)
			}
			if tc.wantSummary != "" {
				sumBytes, err := os.ReadFile(summary)
				if err != nil || !strings.Contains(string(sumBytes), tc.wantSummary) {
					t.Fatalf("summary = %q (err=%v), want substring %q", string(sumBytes), err, tc.wantSummary)
				}
			}
			if tc.wantPush {
				goLog := string(mustRead(t, goCalls))
				if !strings.Contains(goLog, "get golang.org/x/net@v0.64.0 | GOTOOLCHAIN=go1.27.5 GOWORK=off") {
					t.Fatalf("expected go get with GOTOOLCHAIN=go1.27.5 and GOWORK=off, got:\n%s", goLog)
				}
				if !strings.Contains(goLog, "test ./tools/govulnfix -run ^TestRepoGoPinsMatchGoMod$ -count=1 | GOTOOLCHAIN=go1.27.5") {
					t.Fatalf("expected pin consistency test verification, got:\n%s", goLog)
				}
				makeLog := string(mustRead(t, makeCalls))
				if !strings.Contains(makeLog, "tidy | GOTOOLCHAIN=go1.27.5") || !strings.Contains(makeLog, "container-check |") {
					t.Fatalf("expected make tidy and container-check calls, got:\n%s", makeLog)
				}
				if err := validateGoPins(root, "1.27.5"); err != nil {
					t.Fatalf("post-workflow Go pins invalid: %v", err)
				}
				commitMsg := runGit("log", "-1", "--format=%B")
				if !strings.Contains(commitMsg, "Spec-Impact: none —") {
					t.Fatalf("bot commit missing Spec-Impact trailer:\n%s", commitMsg)
				}
			}
		})
	}
}

func writeFakeGoPinTree(t *testing.T, ver string) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.mod":                 "module github.com/Adyen/agent-marketplace\n\ngo " + ver + "\n",
		"e2e/go.mod":             "module github.com/Adyen/agent-marketplace/e2e\n\ngo " + ver + "\n",
		"go.work":                "go " + ver + "\n\nuse (\n\t.\n\t./e2e\n)\n",
		"Dockerfile.marketplace": "ARG GO_BUILD_IMAGE=golang:" + ver + "-bookworm\n",
		"Makefile": "GO_BUILD_IMAGE ?= golang:" + ver + "-bookworm\n" +
			"\t@awk '/^ARG GO_BUILD_IMAGE=golang:" + ver + "-bookworm$/{goarg=1}' Dockerfile.marketplace\n" +
			"\t@awk '/^GO_BUILD_IMAGE \\?= golang:" + ver + "-bookworm$/{go=1}' Makefile\n",
		"compose.yaml": "  GO_BUILD_IMAGE: ${GO_BUILD_IMAGE:-golang:" + ver + "-bookworm}\n",
		"deploy/compose/postgres-s3/compose.yaml": "  GO_BUILD_IMAGE: ${GO_BUILD_IMAGE:-golang:" + ver + "-bookworm}\n",
		"deploy/compose/postgres-s3/.env.example": "GO_BUILD_IMAGE=golang:" + ver + "-bookworm\n",
		"scripts/security-race.sh":                "# exact pushed revision with Go " + ver + " and CGO_ENABLED=1.\n",
		"site/docs/install.md":                    "With Go " + ver + " or newer:\nThis also requires Go " + ver + " or newer:\n",
		"site/docs/quick-start.md":                "As a fallback, Go " + ver + " or newer can install:\n",
		"site/tests/public-site.test.ts":          "  assert.ok(quickStart.includes('Go " + ver + "'))\n",
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
