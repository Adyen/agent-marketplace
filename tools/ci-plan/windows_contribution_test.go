package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// spec: windows-contributor-foundation/a-fork-contribution-gets-native-feedback
// spec: windows-contributor-foundation/the-merge-candidate-is-checked
func TestWindowsContributionWorkflowIsUnconditionalAndUnprivileged(t *testing.T) {
	doc := loadWorkflow(t, "windows-contribution.yml")
	events := getMap(t, doc, "on")
	if len(events) != 3 {
		t.Fatalf("expected only PR, merge group and main push events: %v", events)
	}
	for _, name := range []string{"pull_request", "merge_group"} {
		config, ok := events[name]
		if !ok {
			t.Fatalf("%s event missing", name)
		}
		if config != nil {
			filters, ok := config.(map[string]any)
			if !ok || len(filters) != 0 {
				t.Fatalf("%s event is filtered: %v", name, config)
			}
		}
	}
	push := getMap(t, events, "push")
	if len(push) != 1 || !reflect.DeepEqual(toStringSlice(t, getSlice(t, push, "branches")), []string{"main"}) {
		t.Fatalf("push must target main without other filters: %v", push)
	}
	perms := getMap(t, doc, "permissions")
	if len(perms) != 1 || perms["contents"] != "read" {
		t.Fatalf("workflow permissions are not read-only: %v", perms)
	}
	if _, ok := doc["env"]; ok || strings.Contains(strings.ToLower(fmt.Sprint(doc)), "secrets.") {
		t.Fatal("workflow must not declare environment or use secrets")
	}
	windowsJobs := getMap(t, doc, "jobs")
	if len(windowsJobs) != 1 {
		t.Fatalf("Windows workflow must have only the native job: %v", windowsJobs)
	}
	native := getMap(t, windowsJobs, "native")
	if native["name"] != "Windows contribution check" || native["runs-on"] != "windows-2025" {
		t.Fatalf("unexpected status or runner: %v", native)
	}
	for _, key := range []string{"if", "needs", "continue-on-error", "env"} {
		if _, ok := native[key]; ok {
			t.Errorf("native job must not declare %s", key)
		}
	}
	if jobPerms, ok := native["permissions"]; ok && !reflect.DeepEqual(jobPerms, perms) {
		t.Fatalf("native job changes read-only permissions: %v", jobPerms)
	}
	steps := getSlice(t, native, "steps")
	if len(steps) != 3 {
		t.Fatalf("expected checkout, Go setup and native invocation, got %d steps", len(steps))
	}
	shaPattern := regexp.MustCompile("^[a-f0-9]{40}$")
	for i, action := range []string{"actions/checkout", "actions/setup-go"} {
		step := stepMap(t, steps[i])
		uses, _ := step["uses"].(string)
		name, sha, ok := strings.Cut(uses, "@")
		if !ok || name != action || !shaPattern.MatchString(sha) {
			t.Errorf("step %d must use SHA-pinned %s, got %q", i, action, uses)
		}
		if _, ok := step["run"]; ok {
			t.Errorf("action step %d must not run a script", i)
		}
	}
	for i, raw := range steps {
		step := stepMap(t, raw)
		for _, key := range []string{"if", "continue-on-error", "env"} {
			if _, ok := step[key]; ok {
				t.Errorf("step %d must not declare %s", i, key)
			}
		}
	}
	checkout := getMap(t, stepMap(t, steps[0]), "with")
	if checkout["persist-credentials"] != false {
		t.Error("checkout must not persist credentials")
	}
	for _, key := range []string{"ref", "repository", "path", "token", "filter", "sparse-checkout"} {
		if _, ok := checkout[key]; ok {
			t.Errorf("checkout must not override %s", key)
		}
	}
	setup := getMap(t, stepMap(t, steps[1]), "with")
	if setup["go-version-file"] != "go.mod" || setup["cache"] != false {
		t.Errorf("Go setup must use go.mod without caching: %v", setup)
	}
	if _, ok := setup["go-version"]; ok {
		t.Error("Go setup must not override go.mod")
	}
	run := stepMap(t, steps[2])
	if run["shell"] != "pwsh" || run["run"] != "pwsh -NoProfile -File ./scripts/test-windows.ps1" {
		t.Errorf("unexpected native invocation: %v", run)
	}
	if _, ok := run["uses"]; ok {
		t.Error("native invocation must not use an action")
	}
	ci := loadCIWorkflow(t)
	jobs := getMap(t, ci, "jobs")
	release := getMap(t, jobs, "release")
	for _, need := range toStringSlice(t, getSlice(t, release, "needs")) {
		if strings.Contains(strings.ToLower(need), "windows") || need == "native" {
			t.Errorf("release depends on Windows contribution status: %s", need)
		}
	}
	for _, job := range []string{"test", "lint", "build", "gui-macos-package", "gui-linux-package"} {
		if _, ok := jobs[job]; !ok {
			t.Errorf("existing gate %s is missing", job)
		}
	}
	if _, err := os.Stat(filepath.Join("..", "..", "scripts", "test-windows.ps1")); err != nil {
		t.Fatal(err)
	}
}

// spec: windows-contributor-foundation/green-native-ci-does-not-expand-downloads
// spec: windows-contributor-foundation/unapproved-payload-is-refused-before-upload
func TestReleasePayloadGuardImmediatelyPrecedesUpload(t *testing.T) {
	release := getMap(t, getMap(t, loadCIWorkflow(t), "jobs"), "release")
	steps := getSlice(t, release, "steps")
	for i, raw := range steps {
		step := stepMap(t, raw)
		if step["name"] != "Upload release binaries" {
			continue
		}
		if i == 0 {
			t.Fatal("upload has no preceding guard")
		}
		guard := stepMap(t, steps[i-1])
		want := map[string]any{"name": "Verify approved release payload", "run": `go run ./tools/gui-release-check check-release --dir dist --tag "$VERSION"`}
		if !reflect.DeepEqual(guard, want) {
			t.Fatalf("release guard is conditional or not immediately before upload: %#v", guard)
		}
		for _, key := range []string{"if", "continue-on-error"} {
			if _, ok := step[key]; ok {
				t.Fatalf("release upload must not declare %s: %#v", key, step)
			}
		}
		if getMap(t, step, "with")["files"] != "dist/*" {
			t.Fatalf("unexpected upload set: %#v", step)
		}
		assembly := findStepRun(t, loadCIWorkflow(t), "release", "Assemble and verify GUI assets")
		for _, check := range []string{"check-matrix", "compare-cli"} {
			if !strings.Contains(assembly, check) {
				t.Errorf("existing integrity check %s removed", check)
			}
		}
		return
	}
	t.Fatal("release upload step missing")
}
