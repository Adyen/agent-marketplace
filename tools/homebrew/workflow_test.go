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

func loadCI(t *testing.T) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func mapOf(t *testing.T, m map[string]any, key string) map[string]any {
	t.Helper()
	v, ok := m[key].(map[string]any)
	if !ok {
		t.Fatalf("%q is not a map", key)
	}
	return v
}

func jobSteps(t *testing.T, job map[string]any) []map[string]any {
	t.Helper()
	raw, ok := job["steps"].([]any)
	if !ok {
		t.Fatal("job has no steps")
	}
	var out []map[string]any
	for _, s := range raw {
		m, ok := s.(map[string]any)
		if !ok {
			t.Fatal("step is not a map")
		}
		out = append(out, m)
	}
	return out
}

func runScript(t *testing.T, steps []map[string]any, names ...string) string {
	t.Helper()
	for _, name := range names {
		for _, s := range steps {
			if s["name"] == name {
				run, ok := s["run"].(string)
				if !ok {
					t.Fatalf("step %q has no run", name)
				}
				return run
			}
		}
		t.Fatalf("step %q not found", name)
	}
	return ""
}

// spec: homebrew-packaging/successful-stable-release-publishes-after-binary-upload
func TestHomebrewStagingUsesRunnerEnvironment(t *testing.T) {
	doc := loadCI(t)
	jobs := mapOf(t, doc, "jobs")
	job := mapOf(t, jobs, "homebrew")
	for k, v := range mapOf(t, job, "env") {
		if s, _ := v.(string); strings.Contains(s, "runner.") {
			t.Errorf("job env %s references the runner context, unavailable in jobs.<id>.env: %q", k, s)
		}
	}
	steps := jobSteps(t, job)
	var order []string
	for _, s := range steps {
		order = append(order, s["name"].(string))
	}
	prep := slices.Index(order, "Prepare staging directory")
	if prep < 0 {
		t.Fatalf("no staging preparation step: %v", order)
	}
	for _, later := range []string{"Fetch release metadata", "Download release binaries", "Generate formula", "Publish formula"} {
		if idx := slices.Index(order, later); idx < prep {
			t.Errorf("step %q must run after staging preparation: %v", later, order)
		}
	}
	run := runScript(t, steps, "Prepare staging directory")
	runnerTemp := filepath.Join(t.TempDir(), "runner-temp")
	if err := os.MkdirAll(runnerTemp, 0o755); err != nil {
		t.Fatal(err)
	}
	envFile := filepath.Join(t.TempDir(), "github_env")
	cmd := exec.Command("bash", "-c", run)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "RUNNER_TEMP=" + runnerTemp, "GITHUB_ENV=" + envFile}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("staging preparation failed: %v\n%s", err, out)
	}
	data, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if want := "STAGING=" + runnerTemp + "/homebrew\n"; string(data) != want {
		t.Errorf("GITHUB_ENV = %q, want %q", data, want)
	}
}

// spec: homebrew-packaging/non-stable-or-failed-release-does-not-publish
func TestHomebrewJobSkipsNonStableOrFailed(t *testing.T) {
	doc := loadCI(t)
	jobs := mapOf(t, doc, "jobs")
	job := mapOf(t, jobs, "homebrew")
	if got := job["if"]; got != "needs.classify-release-tag.outputs.stable == 'true'" {
		t.Fatalf("non-stable gating missing: %v", got)
	}
	if got, _ := job["if"].(string); strings.Contains(got, "always()") {
		t.Error("homebrew job must not use always()")
	}
	release := mapOf(t, jobs, "release")
	if got := release["if"]; got != "needs.classify-release-tag.outputs.stable == 'true'" {
		t.Errorf("release gate changed: %v", got)
	}
	steps := jobSteps(t, job)
	dl := runScript(t, steps, "Download release binaries")
	gen := runScript(t, steps, "Generate formula")
	fake := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(fake, 0o755); err != nil {
		t.Fatal(err)
	}
	failGH := "#!/bin/sh\necho 'gh: boom (HTTP 500)' >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(fake, "gh"), []byte(failGH), 0o755); err != nil {
		t.Fatal(err)
	}
	staging := t.TempDir()
	cmd := exec.Command("bash", "-c", dl)
	cmd.Env = []string{"PATH=" + fake + ":/usr/bin:/bin", "STAGING=" + staging,
		"REPOSITORY=o/r", "TAG=v1.2.3", "GH_TOKEN=x"}
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("download script passed despite gh failure:\n%s", out)
	}
	if entries, _ := os.ReadDir(staging); len(entries) != 0 {
		t.Errorf("failed download left staged artifacts: %v", entries)
	}
	if err := os.WriteFile(filepath.Join(staging, "visibility"), []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	genCmd := exec.Command("bash", "-c", gen)
	genLog := filepath.Join(t.TempDir(), "gen.log")
	fakeGo := "#!/bin/sh\necho \"$@\" >> \"$GEN_LOG\"\nexit 0\n"
	if err := os.WriteFile(filepath.Join(fake, "go"), []byte(fakeGo), 0o755); err != nil {
		t.Fatal(err)
	}
	genCmd.Env = []string{"PATH=" + fake + ":/usr/bin:/bin", "STAGING=" + staging,
		"REPOSITORY=o/r", "TAG=v1.2.3", "GH_TOKEN=x", "GEN_LOG=" + genLog}
	if out, err := genCmd.CombinedOutput(); err != nil {
		t.Fatalf("generate script failed: %v\n%s", err, out)
	}
	data, err := os.ReadFile(genLog)
	if err != nil {
		t.Fatalf("generate step did not invoke go run: %v", err)
	}
	got := string(data)
	for _, want := range []string{"tools/homebrew", "generate", "--repository", "o/r", "--tag", "v1.2.3", "--visibility", "private"} {
		if !strings.Contains(got, want) {
			t.Errorf("generate invocation missing %q: %s", want, got)
		}
	}
}
