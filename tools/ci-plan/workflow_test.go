package main

import (
	"gopkg.in/yaml.v3"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func loadWorkflow(t *testing.T, name string) map[string]any {
	t.Helper()
	p := filepath.Join("..", "..", ".github", "workflows", name)
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("parse %s: %v", p, err)
	}
	return doc
}

func loadCIWorkflow(t *testing.T) map[string]any {
	return loadWorkflow(t, "ci.yml")
}

func getMap(t *testing.T, m map[string]any, key string) map[string]any {
	t.Helper()
	v, ok := m[key].(map[string]any)
	if !ok {
		t.Fatalf("%q is not a map", key)
	}
	return v
}

func getSlice(t *testing.T, m map[string]any, key string) []any {
	t.Helper()
	v, ok := m[key].([]any)
	if !ok {
		t.Fatalf("%q is not a slice", key)
	}
	return v
}

func toStringSlice(t *testing.T, v []any) []string {
	t.Helper()
	out := make([]string, len(v))
	for i, e := range v {
		s, ok := e.(string)
		if !ok {
			t.Fatalf("element %d is not a string", i)
		}
		out[i] = s
	}
	return out
}

func stepMap(t *testing.T, step any) map[string]any {
	t.Helper()
	m, ok := step.(map[string]any)
	if !ok {
		t.Fatalf("step is not a map: %T", step)
	}
	return m
}

// spec: regression-gates/nightly-budget-accommodates-all-repetitions
func TestTUIQAStressBudget(t *testing.T) {
	doc := loadWorkflow(t, "tui-qa-stress.yml")
	on := getMap(t, doc, "on")
	if len(getSlice(t, on, "schedule")) == 0 {
		t.Fatal("nightly stress must retain its schedule")
	}
	if _, ok := on["workflow_dispatch"]; !ok {
		t.Fatal("nightly stress must allow manual verification")
	}
	stress := getMap(t, getMap(t, doc, "jobs"), "stress")
	// The measured suite takes about 38 minutes for 20 iterations. Include
	// setup and runner headroom without weakening any journey deadline.
	if got := stress["timeout-minutes"]; got != 60 {
		t.Errorf("nightly deadline = %v minutes, want 60 for the measured 20-iteration workload", got)
	}
	run := findStepRun(t, doc, "stress", "Run complete journey suite 20 times")
	for _, required := range []string{"set -euo pipefail", "seq 1 20", "pnpm qa:compiled"} {
		if !strings.Contains(run, required) {
			t.Errorf("nightly stress must retain %q:\n%s", required, run)
		}
	}
	for _, tc := range []struct {
		name, failAt, wantCount string
		wantPass                bool
	}{
		{"all iterations execute", "0", "20", true},
		{"journey failure stops the job", "7", "7", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			countFile := filepath.Join(dir, "count")
			if err := os.WriteFile(countFile, []byte("0"), 0o600); err != nil {
				t.Fatal(err)
			}
			const pnpm = "#!/bin/sh\n[ \"$1\" = qa:compiled ] || exit 41\nn=$(cat \"$COUNT_FILE\")\nn=$((n + 1))\nprintf '%s' \"$n\" > \"$COUNT_FILE\"\n[ \"$n\" -ne \"$FAIL_AT\" ]\n"
			if err := os.WriteFile(filepath.Join(dir, "pnpm"), []byte(pnpm), 0o700); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", "-c", run)
			cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin", "COUNT_FILE=" + countFile, "FAIL_AT=" + tc.failAt}
			if out, err := cmd.CombinedOutput(); (err == nil) != tc.wantPass {
				t.Fatalf("pass = %v, want %v; err %v, output:\n%s", err == nil, tc.wantPass, err, out)
			}
			got, err := os.ReadFile(countFile)
			if err != nil || string(got) != tc.wantCount {
				t.Fatalf("iterations = %q, want %s: %v", got, tc.wantCount, err)
			}
		})
	}
}

// E2E Gates requires both supported launch gates under the same planner output.
// spec: regression-gates/launch-aggregate-does-not-hide-missing-gates
func TestE2EGatesDriver(t *testing.T) {
	jobs := getMap(t, loadCIWorkflow(t), "jobs")
	driver := getMap(t, jobs, "e2e-gates-required")
	gates := []string{"marketplace-gate", "released-client-gate"}
	if _, exists := jobs["upgrade-gate"]; exists {
		t.Fatal("retired pre-v4 upgrade job is still published")
	}
	if driver["name"] != "E2E Gates" || driver["if"] != "always()" || !slices.Equal(toStringSlice(t, getSlice(t, driver, "needs")), append([]string{"changes"}, gates...)) {
		t.Fatalf("E2E Gates driver = name %v, if %v, needs %v", driver["name"], driver["if"], driver["needs"])
	}
	if perms, ok := driver["permissions"].(map[string]any); !ok || len(perms) != 0 {
		t.Errorf("permissions must be empty; got %v", driver["permissions"])
	}
	for _, gate := range gates {
		if cond := getMap(t, jobs, gate)["if"]; cond != "needs.changes.outputs.marketplace_e2e == 'true'" {
			t.Errorf("%s runs on %v, not the E2E planner output the driver checks", gate, cond)
		}
	}
	steps := getSlice(t, driver, "steps")
	if len(steps) != 1 {
		t.Fatalf("steps = %d, want 1", len(steps))
	}
	step := stepMap(t, steps[0])
	env := getMap(t, step, "env")
	for key, want := range map[string]string{
		"CHANGES_RESULT":         "${{ needs.changes.result }}",
		"RUN_E2E":                "${{ needs.changes.outputs.marketplace_e2e }}",
		"MARKETPLACE_RESULT":     "${{ needs.marketplace-gate.result }}",
		"RELEASED_CLIENT_RESULT": "${{ needs.released-client-gate.result }}",
	} {
		if env[key] != want {
			t.Errorf("env[%s] = %v, want %q", key, env[key], want)
		}
	}
	run, ok := step["run"].(string)
	if !ok {
		t.Fatalf("step run is not a string: %v", step["run"])
	}
	for _, tc := range []struct {
		name                            string
		changes, planned, market, older string
		wantPass                        bool
	}{
		{"relevant+success", "success", "true", "success", "success", true},
		{"unrelated+skipped", "success", "false", "skipped", "skipped", true},
		{"market failed", "success", "true", "failure", "success", false},
		{"release failed", "success", "true", "success", "failure", false},
		{"market unexpectedly skipped", "success", "true", "skipped", "success", false},
		{"release unexpectedly skipped", "success", "true", "success", "skipped", false},
		{"market ran when unplanned", "success", "false", "success", "skipped", false},
		{"release ran when unplanned", "success", "false", "skipped", "success", false},
		{"planner failed", "failure", "false", "skipped", "skipped", false},
		{"planner cancelled", "cancelled", "true", "success", "success", false},
		{"planner unexecuted", "", "false", "skipped", "skipped", false},
		{"empty plan", "success", "", "success", "success", false},
		{"market cancelled", "success", "true", "cancelled", "success", false},
		{"release cancelled", "success", "true", "success", "cancelled", false},
		{"market unexecuted", "success", "true", "", "success", false},
		{"release unexecuted", "success", "true", "success", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command("bash", "-c", run)
			cmd.Env = []string{"CHANGES_RESULT=" + tc.changes, "RUN_E2E=" + tc.planned, "MARKETPLACE_RESULT=" + tc.market, "RELEASED_CLIENT_RESULT=" + tc.older}
			if out, err := cmd.CombinedOutput(); (err == nil) != tc.wantPass {
				t.Fatalf("pass = %v, want %v; err %v, output:\n%s", err == nil, tc.wantPass, err, out)
			}
		})
	}
}

func findStep(t *testing.T, doc map[string]any, jobName, stepName string) map[string]any {
	t.Helper()
	steps := getSlice(t, getMap(t, getMap(t, doc, "jobs"), jobName), "steps")
	index := slices.IndexFunc(steps, func(step any) bool { return stepMap(t, step)["name"] == stepName })
	if index < 0 {
		t.Fatalf("step %q not found in job %q", stepName, jobName)
	}
	return stepMap(t, steps[index])
}

func findStepRun(t *testing.T, doc map[string]any, jobName, stepName string) string {
	t.Helper()
	return findStep(t, doc, jobName, stepName)["run"].(string)
}

// spec: benchmark-reporting/documentation-only-pr-skips-unless-opted-in
func TestBenchmarkCondition(t *testing.T) {
	benchmark := getMap(t, getMap(t, loadWorkflow(t, "benchmark.yml"), "jobs"), "benchmark")
	if got, want := benchmark["if"], "github.event_name == 'pull_request' && (needs.changes.outputs.benchmark == 'true' || contains(github.event.pull_request.labels.*.name, 'run-benchmarks'))"; got != want {
		t.Errorf("benchmark condition = %v, want %v", got, want)
	}
}

// spec: benchmark-reporting/eligible-pr-starts-independent-benchmark-workflow
// spec: benchmark-reporting/failed-required-ci-can-be-retried-while-benchmark-runs
func TestBenchmarkWorkflowIndependence(t *testing.T) {
	ci := loadCIWorkflow(t)
	ciJobs := getMap(t, ci, "jobs")
	if _, ok := ciJobs["benchmark"]; ok {
		t.Fatal("CI still contains the benchmark job, coupling informational benchmarks to required CI")
	}
	for id, want := range map[string]string{
		"build":              "Build",
		"test":               "Test",
		"lint":               "Lint",
		"govulncheck":        "govulncheck",
		"tui-qa-required":    "TUI QA Driver",
		"e2e-gates-required": "E2E Gates",
		"specs":              "Specs",
	} {
		if got := getMap(t, ciJobs, id)["name"]; got != want {
			t.Errorf("required CI job %q reports %v, want %q", id, got, want)
		}
	}

	benchmark := loadWorkflow(t, "benchmark.yml")
	if benchmark["name"] != "Benchmark" {
		t.Fatal("workflow name is not Benchmark")
	}
	on := getMap(t, benchmark, "on")
	if len(on) != 1 {
		t.Fatalf("Benchmark has non-pull-request triggers: %v", on)
	}
	pr := getMap(t, on, "pull_request")
	if !slices.Equal(toStringSlice(t, getSlice(t, pr, "types")), []string{"opened", "synchronize", "reopened", "labeled"}) {
		t.Fatalf("Benchmark pull_request types = %v", pr["types"])
	}
	concurrency := getMap(t, benchmark, "concurrency")
	if concurrency["group"] != "${{ github.workflow }}-pr-${{ github.event.pull_request.number }}" || concurrency["cancel-in-progress"] != true {
		t.Fatalf("Benchmark concurrency = %v", concurrency)
	}
	if permissions, ok := benchmark["permissions"].(map[string]any); !ok || len(permissions) != 0 {
		t.Fatalf("Benchmark workflow permissions must be empty; got %v", benchmark["permissions"])
	}

	jobs := getMap(t, benchmark, "jobs")
	if len(jobs) != 2 || jobs["changes"] == nil || jobs["benchmark"] == nil {
		t.Fatalf("Benchmark jobs = %v, want only changes and benchmark", jobs)
	}
	changes := getMap(t, jobs, "changes")
	outputs := getMap(t, changes, "outputs")
	if changes["name"] != "Benchmark Changes" || len(outputs) != 1 || outputs["benchmark"] != "${{ steps.changes.outputs.benchmark }}" {
		t.Fatalf("Benchmark changes job name or outputs are invalid: %v, %v", changes["name"], outputs)
	}
	planner := findStep(t, benchmark, "changes", "Detect relevant changes")
	if env := getMap(t, planner, "env"); env["BASE_SHA"] != "${{ github.event.pull_request.base.sha }}" || env["HEAD_SHA"] != "${{ github.event.pull_request.head.sha }}" {
		t.Fatalf("Benchmark planner SHA bindings = %v", env)
	}
}

// spec: gui-distribution/linux-package-installs-a-launchable-desktop-application
// spec: gui-distribution/published-app-launches-without-a-signing-identity
// spec: gui-distribution/ci-re-signs-copies-of-the-app-and-rpms
// spec: gui-distribution/pull-request-builds-and-launches-every-package
// spec: gui-shell/user-updates-the-app-in-place
func TestGUIReleaseWorkflowBuildsAndChecksPackages(t *testing.T) {
	doc := loadCIWorkflow(t)
	jobs := getMap(t, doc, "jobs")
	for _, id := range []string{"gui-macos-package", "gui-linux-package", "gui-linux-smoke", "gui-matrix-complete", "gui-signability", "gui-update-e2e"} {
		if _, ok := jobs[id]; !ok {
			t.Errorf("GUI release workflow is missing job %q", id)
		}
	}
	for _, id := range []string{"gui-macos-package", "gui-linux-package", "gui-linux-smoke", "gui-matrix-complete", "gui-signability", "gui-update-e2e"} {
		job := getMap(t, jobs, id)
		if condition, _ := job["if"].(string); !strings.Contains(condition, "needs.changes.outputs.gui_distribution") && !strings.Contains(condition, "github.ref") {
			t.Errorf("job %s is not selected for GUI changes or release tags: %q", id, condition)
		}
	}
	macos := getMap(t, jobs, "gui-macos-package")
	if macos["runs-on"] != "macos-latest" {
		t.Errorf("macOS runner = %v, want macos-latest", macos["runs-on"])
	}
	macosRun := findStepRun(t, doc, "gui-macos-package", "Smoke test packaged app")
	for _, required := range []string{"codesign --verify", "Agent Marketplace.app", "Contents/MacOS/agent-marketplace-gui"} {
		if !strings.Contains(macosRun, required) {
			t.Errorf("macOS smoke test lacks %q:\n%s", required, macosRun)
		}
	}
	makefile, err := os.ReadFile(filepath.Join("..", "..", "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"codesign --force --options runtime", "-s -", "Signature=adhoc", "flags=.*runtime"} {
		if !strings.Contains(string(makefile), required) {
			t.Errorf("macOS package target lacks %q", required)
		}
	}
	linux := getMap(t, jobs, "gui-linux-package")
	matrix := getMap(t, getMap(t, linux, "strategy"), "matrix")
	var runners []string
	for _, raw := range getSlice(t, matrix, "include") {
		runners = append(runners, stepMap(t, raw)["runner"].(string))
	}
	if !slices.Equal(runners, []string{"ubuntu-22.04", "ubuntu-22.04-arm"}) {
		t.Errorf("Linux runners = %v, want ubuntu-22.04 and ubuntu-22.04-arm", runners)
	}
	smoke := getMap(t, jobs, "gui-linux-smoke")
	if smoke["runs-on"] != "ubuntu-latest" {
		t.Errorf("Linux smoke container host = %v, want ubuntu-latest", smoke["runs-on"])
	}
	smokeMatrix := getMap(t, getMap(t, smoke, "strategy"), "matrix")
	var images []string
	for _, raw := range getSlice(t, smokeMatrix, "include") {
		images = append(images, stepMap(t, raw)["image"].(string))
	}
	if !slices.Equal(images, []string{"fedora:latest", "ubuntu:22.04", "ubuntu:24.04", "debian:12-slim"}) {
		t.Errorf("Linux smoke images = %v", images)
	}
	linuxRun := findStepRun(t, doc, "gui-linux-smoke", "Install and launch package")
	linuxStep := stepMap(t, getSlice(t, smoke, "steps")[2])
	if env := getMap(t, linuxStep, "env"); env["IMAGE"] != "${{ matrix.image }}" {
		t.Errorf("Linux smoke container does not use the distribution matrix image: %v", env)
	}
	if !strings.Contains(linuxRun, "docker run") || !strings.Contains(linuxRun, "scripts/gui-linux-smoke.sh") {
		t.Fatalf("Linux smoke job does not invoke its tested script:\n%s", linuxRun)
	}
	linuxScript, err := os.ReadFile(filepath.Join("..", "..", "scripts", "gui-linux-smoke.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"dnf", "apt-get", "xvfb-run", "agent-marketplace-gui"} {
		if !strings.Contains(string(linuxScript), required) {
			t.Errorf("Linux smoke script lacks %q:\n%s", required, linuxScript)
		}
	}
	signability := findStepRun(t, doc, "gui-signability", "Re-sign artifact copies")
	if !strings.Contains(signability, "scripts/gui-signability.sh") {
		t.Fatalf("signability job does not invoke its tested script:\n%s", signability)
	}
	signabilityScript, err := os.ReadFile(filepath.Join("..", "..", "scripts", "gui-signability.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"cp -R", "codesign --verify --strict --deep", "rpm --define", "--addsign", "-K \"$copy\"", "verify-digests"} {
		if !strings.Contains(string(signabilityScript), required) {
			t.Errorf("signability script lacks %q:\n%s", required, signabilityScript)
		}
	}
	updateRun := findStepRun(t, doc, "gui-update-e2e", "Update packaged app through local release")
	if !strings.Contains(updateRun, "scripts/gui-update-e2e.sh") {
		t.Fatalf("macOS update job does not run its end-to-end script:\n%s", updateRun)
	}
	updateScript, err := os.ReadFile(filepath.Join("..", "..", "scripts", "gui-update-e2e.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"GUI_BUILD_TAGS=desktop,production,e2e", "AGENT_MARKETPLACE_E2E_RELEASE_ENDPOINT", `api '{"action":"start"}' update`, "/__e2e/bootstrap", "v0.0.2"} {
		if !strings.Contains(string(updateScript), required) {
			t.Errorf("macOS update test script lacks %q", required)
		}
	}
}

// spec: gui-distribution/tagged-release-publishes-the-gui-package-matrix
// spec: gui-distribution/pull-request-builds-and-launches-every-package
// spec: gui-distribution/adding-gui-packages-does-not-change-cli-artifacts
func TestGUIReleaseJobWaitsForAndPublishesTheCompleteMatrix(t *testing.T) {
	doc := loadCIWorkflow(t)
	jobs := getMap(t, doc, "jobs")
	release := getMap(t, jobs, "release")
	needs := toStringSlice(t, getSlice(t, release, "needs"))
	for _, id := range []string{"gui-macos-package", "gui-linux-package", "gui-linux-smoke", "gui-matrix-complete", "gui-signability", "gui-update-e2e"} {
		if !slices.Contains(needs, id) {
			t.Errorf("release job does not depend on %s: %v", id, needs)
		}
	}
	run := findStepRun(t, doc, "release", "Assemble and verify GUI assets")
	for _, required := range []string{"SHA256SUMS", "check-matrix", "compare-cli"} {
		if !strings.Contains(run, required) {
			t.Errorf("release assembly lacks %q:\n%s", required, run)
		}
	}
	foundDownload := false
	for _, raw := range getSlice(t, release, "steps") {
		step := stepMap(t, raw)
		if step["uses"] == "actions/download-artifact@3e5f45b2cfb9172054b4087a40e8e0b5a5461e7c" {
			foundDownload = true
		}
	}
	if !foundDownload {
		t.Error("release job does not download GUI workflow artifacts")
	}
}

// spec: gui-distribution/workflows-contain-no-signing-material
func TestGUIReleaseWorkflowAuditsSigningMaterial(t *testing.T) {
	doc := loadCIWorkflow(t)
	run := findStepRun(t, doc, "gui-matrix-complete", "Audit signing configuration")
	if !strings.Contains(run, "go run ./tools/gui-release-check audit-signing") {
		t.Fatalf("workflow does not run the signing-material audit:\n%s", run)
	}
}

// spec: benchmark-reporting/exact-base-and-head-are-benchmarked-serially
func TestBenchmarkSerialComparison(t *testing.T) {
	doc := loadWorkflow(t, "benchmark.yml")
	benchmark := getMap(t, getMap(t, doc, "jobs"), "benchmark")
	steps := getSlice(t, benchmark, "steps")
	baseCheckout := findStep(t, doc, "benchmark", "Checkout base")
	headCheckout := findStep(t, doc, "benchmark", "Checkout pull request")
	if got := getMap(t, baseCheckout, "with")["ref"]; got != "${{ github.event.pull_request.base.sha }}" {
		t.Fatalf("base checkout ref = %v", got)
	}
	if got := getMap(t, headCheckout, "with")["ref"]; got != "${{ github.event.pull_request.head.sha }}" {
		t.Fatalf("head checkout ref = %v", got)
	}
	for _, name := range []string{"Benchmark base", "Benchmark pull request"} {
		if run := findStepRun(t, doc, "benchmark", name); !strings.Contains(run, "-benchtime=200ms -count=6 -benchmem") {
			t.Errorf("%s sample flags changed: %s", name, run)
		}
	}
	report := findStep(t, doc, "benchmark", "Build benchmark report")
	reportEnv := getMap(t, report, "env")
	if reportEnv["BASE_SHA"] != "${{ github.event.pull_request.base.sha }}" || reportEnv["HEAD_SHA"] != "${{ github.event.pull_request.head.sha }}" {
		t.Errorf("report SHA bindings = %v", reportEnv)
	}
	reportRun := report["run"].(string)
	if !strings.Contains(reportRun, "benchstat -table '' benchmark-base-clean.txt benchmark-head-clean.txt") || !strings.Contains(reportRun, "go run ./tools/benchmark-report ../benchmark-base-clean.txt ../benchmark-head-clean.txt") {
		t.Errorf("report generation changed: %v", report["run"])
	}
	artifact := findStep(t, doc, "benchmark", "Upload benchmark evidence")
	artifactWith := getMap(t, artifact, "with")
	if artifactWith["name"] != "tui-performance-evidence" || artifactWith["path"] != "benchmark-*.txt\nbenchmark-comment.md\ntui-*.pprof\ntui-*.trace\n" {
		t.Errorf("artifact changed: %v", artifactWith)
	}
	index := func(name string) int {
		return slices.IndexFunc(steps, func(step any) bool { return stepMap(t, step)["name"] == name })
	}
	if index("Benchmark base") >= index("Benchmark pull request") || index("Benchmark pull request") >= index("Build benchmark report") || index("Build benchmark report") >= index("Upload benchmark evidence") {
		t.Fatal("base/head comparison, report, and artifact are not serial in one job")
	}
}

// spec: benchmark-reporting/fork-pr-does-not-attempt-a-privileged-comment
func TestBenchmarkForkCommentBoundary(t *testing.T) {
	doc := loadWorkflow(t, "benchmark.yml")
	jobs := getMap(t, doc, "jobs")
	changesPermissions := getMap(t, getMap(t, jobs, "changes"), "permissions")
	if len(changesPermissions) != 1 || changesPermissions["contents"] != "read" {
		t.Fatalf("planner permissions = %v, want contents: read", changesPermissions)
	}
	benchmarkPermissions := getMap(t, getMap(t, jobs, "benchmark"), "permissions")
	if len(benchmarkPermissions) != 2 || benchmarkPermissions["contents"] != "read" || benchmarkPermissions["pull-requests"] != "write" {
		t.Fatalf("benchmark permissions = %v, want contents: read and pull-requests: write", benchmarkPermissions)
	}
	comment := findStep(t, doc, "benchmark", "Update pull request comment")
	if comment["if"] != "github.event.pull_request.head.repo.full_name == github.repository" {
		t.Fatalf("comment guard = %v", comment["if"])
	}
}
