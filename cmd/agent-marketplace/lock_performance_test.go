package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/cache"
)

func instrumentSyncGit(t *testing.T, body string) string {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := "#!/bin/sh\n" + body + "\nexec \"$AM_TEST_REAL_GIT\" \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AM_TEST_REAL_GIT", git)
	t.Setenv("AM_TEST_GIT_LOG", filepath.Join(bin, "invocations"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return bin
}

func TestUpdateChecksUnchangedGitRefsConcurrently(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	repo := setupLocalGitSyncFixture(t, 2)
	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("seed update: %v\n%s", err, output)
	}
	before := dependencyTreeSnapshot(t, repo)
	lockPath := filepath.Join(repo, ".agents", "lock.yaml")
	barrier := t.TempDir()
	t.Setenv("AM_TEST_BARRIER", barrier)
	instrumentSyncGit(t, `
case " $* " in
  *" ls-remote --refs -- "*)
    echo probe >> "$AM_TEST_GIT_LOG"
    [ "$AM_TEST_FAIL_PROBE" != 1 ] || exit 128
    if [ -n "$AM_TEST_BARRIER" ]; then
      touch "$AM_TEST_BARRIER/${PWD##*/}.arrival"
      ready() { set -- "$AM_TEST_BARRIER"/*.arrival; [ "$#" -eq 2 ]; }
      attempts=0
      until ready; do
        attempts=$((attempts + 1))
        [ "$attempts" -lt 300 ] || exit 1
        sleep 0.01
      done
      touch "$AM_TEST_BARRIER/${PWD##*/}.overlap"
    fi
    ;;
  *" fetch "*" main:refs/agent-marketplace/resolved "*)
    echo fetch >> "$AM_TEST_GIT_LOG"
    ;;
esac`)
	logPath := os.Getenv("AM_TEST_GIT_LOG")
	update := func(wantProbes, wantFetches int) {
		t.Helper()
		if err := os.WriteFile(logPath, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if output, err := executeCommand("update"); err != nil {
			t.Fatalf("update: %v\n%s", err, output)
		}
		log := string(readTestFile(t, logPath))
		if strings.Count(log, "probe\n") != wantProbes || strings.Count(log, "fetch\n") != wantFetches {
			t.Fatalf("update Git calls = %q; want %d probes and %d named fetches", log, wantProbes, wantFetches)
		}
	}
	update(2, 0)
	if after := dependencyTreeSnapshot(t, repo); !reflect.DeepEqual(before, after) {
		t.Fatal("unchanged refs altered dependency or native bytes")
	}
	if overlaps, err := filepath.Glob(filepath.Join(barrier, "*.overlap")); err != nil || len(overlaps) != 2 {
		t.Fatalf("both source stores did not overlap: %v, %v", overlaps, err)
	}
	t.Setenv("AM_TEST_BARRIER", "")
	t.Setenv("AM_TEST_FAIL_PROBE", "1")
	update(2, 2)
	if after := dependencyTreeSnapshot(t, repo); !reflect.DeepEqual(before, after) {
		t.Fatal("failed probes altered dependency or native bytes")
	}
	t.Setenv("AM_TEST_FAIL_PROBE", "")

	oracle := t.TempDir()
	runGit(t, oracle, "init", "--bare")
	wants := map[string]string{}
	for _, fixture := range []struct{ suffix, ref string }{{"0", "refs/heads/main"}, {"1", "refs/main"}} {
		working := filepath.Join(filepath.Dir(repo), "source-"+fixture.suffix)
		origin := filepath.Join(filepath.Dir(repo), "origin-"+fixture.suffix+".git")
		name := "review-" + fixture.suffix
		writeSkill(t, working, name, "Advanced "+name, nil)
		runGit(t, working, "add", ".")
		runGit(t, working, "commit", "-m", "advance "+name)
		runGit(t, origin, "fetch", "--no-tags", working, "HEAD:"+fixture.ref)
		url := "file://" + origin
		runGit(t, oracle, "fetch", "--force", "--no-tags", "--no-write-fetch-head", "--", url, "main:refs/agent-marketplace/oracle")
		cmd := exec.Command("git", "rev-parse", "--verify", "refs/agent-marketplace/oracle^{commit}")
		cmd.Dir = oracle
		oid, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		wants[strings.TrimSuffix(url, ".git")] = strings.TrimSpace(string(oid))
	}
	update(2, 2)
	after := readExactManifestLock(t, lockPath)
	if len(after.Registries) != len(wants) {
		t.Fatalf("update locked %d registries, want %d", len(after.Registries), len(wants))
	}
	for _, registry := range after.Registries {
		if want := wants[registry.URL]; registry.Commit.Hex() != want {
			t.Fatalf("%s locked %s, named Git fetch resolved %s", registry.URL, registry.Commit, want)
		}
	}
	assertMaterializedSkillContains(t, repo, "review-0", "Advanced review-0")
	assertMaterializedSkillContains(t, repo, "review-1", "Advanced review-1")
}

func TestSyncIndependentRegistriesOverlap(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	for _, key := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(key, "")
	}
	for _, missingLock := range []bool{false, true} {
		name := "warm"
		if missingLock {
			name = "missing-lock"
		}
		t.Run(name, func(t *testing.T) {
			repo := setupLocalGitSyncFixture(t, 2)
			if output, err := executeCommand("sync"); err != nil {
				t.Fatalf("seed sync: %v\n%s", err, output)
			}
			lockPath := filepath.Join(repo, ".agents", "lock.yaml")
			before, _ := readLifecycleLock(t, lockPath)
			command := "ls-tree"
			if missingLock {
				command = "fetch"
				if err := os.Remove(lockPath); err != nil {
					t.Fatal(err)
				}
			} else {
				// Append a benign comment to each snapshot's .git/config so
				// warm sync exercises the full git ls-tree verification path
				// (bypassing the canonical local reader)
				// and proves independent registries verify concurrently.
				snapsDir := filepath.Join(cache.CacheDir(), "exact-git", "snapshots")
				entries, readErr := os.ReadDir(snapsDir)
				if readErr != nil {
					t.Fatal(readErr)
				}
				for _, e := range entries {
					cfgPath := filepath.Join(snapsDir, e.Name(), ".git", "config")
					raw, cfgErr := os.ReadFile(cfgPath)
					if cfgErr != nil {
						t.Fatal(cfgErr)
					}
					if err := os.WriteFile(cfgPath, append(raw, []byte("# non-canonical-barrier\n")...), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			barrier := t.TempDir()
			t.Setenv("AM_TEST_BARRIER", barrier)
			t.Setenv("AM_TEST_BARRIER_COMMAND", command)
			instrumentSyncGit(t, `
case " $* " in
  *" $AM_TEST_BARRIER_COMMAND "*)
    touch "$AM_TEST_BARRIER/${PWD##*/}"
    ready() { set -- "$AM_TEST_BARRIER"/*; [ "$#" -ge 2 ]; }
    attempts=0
    until ready; do
      attempts=$((attempts + 1))
      if [ "$attempts" -ge 200 ]; then
        echo "independent registry never reached barrier" >&2
        exit 1
      fi
      sleep 0.01
    done
    ;;
esac
`)
			output, err := executeCommand("sync")
			if err != nil {
				t.Fatalf("concurrent sync: %v\n%s", err, output)
			}
			after, _ := readLifecycleLock(t, lockPath)
			if string(before) != string(after) {
				t.Fatal("concurrency changed deterministic lock bytes")
			}
			if !strings.Contains(output, "Installed 0") {
				t.Fatalf("unchanged snapshots rematerialized: %s", output)
			}
			arrivals, err := os.ReadDir(barrier)
			if err != nil || len(arrivals) != 2 {
				t.Fatalf("barrier did not exercise both origins: %v, %v", arrivals, err)
			}
		})
	}
}

func TestSyncConcurrentAcquisitionFailurePreservesDependenciesAndOutput(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	repo := setupLocalGitSyncFixture(t, 2)
	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("seed sync: %v\n%s", err, output)
	}
	lockPath := filepath.Join(repo, ".agents", "lock.yaml")
	if err := os.Remove(lockPath); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(repo, ".agents", "config.yaml")
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	body := string(data)
	index := strings.LastIndex(body, "ref: main")
	if index < 0 {
		t.Fatal("fixture lacks second Git requirement")
	}
	body = body[:index] + strings.Replace(body[index:], "ref: main", "ref: absent", 1)
	if err := os.WriteFile(configPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	before := dependencyTreeSnapshot(t, repo)
	if output, err := executeCommand("sync"); err == nil {
		t.Fatalf("missing ref accepted: %s", output)
	}
	if _, err := os.Stat(lockPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed acquisition published a lock: %v", err)
	}
	if after := dependencyTreeSnapshot(t, repo); !reflect.DeepEqual(before, after) {
		t.Fatal("failed acquisition changed dependency files or installed output")
	}
}

func TestOfflineSyncRejectsUnsafeCacheCoordinationWithoutRepair(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	setupLocalGitSyncFixture(t, 1)
	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("seed sync: %v\n%s", err, output)
	}
	exactRoot := filepath.Join(cache.CacheDir(), "exact-git")
	if err := os.Chmod(filepath.Join(exactRoot, "locks"), 0o750); err != nil {
		t.Fatal(err)
	}
	before := exactCacheTreeSnapshot(t, exactRoot)
	if output, err := executeCommand("sync", "--offline"); !errors.Is(err, cache.ErrExactGitCoordinationUnavailable) {
		t.Fatalf("offline sync accepted unsafe coordination: %v\n%s", err, output)
	}
	if after := exactCacheTreeSnapshot(t, exactRoot); after != before {
		t.Fatal("offline sync repaired cache coordination metadata")
	}
}

func TestSyncWarmLockVerifiesSnapshotOnce(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	for _, name := range []string{"canonical", "symlink-root"} {
		t.Run(name, func(t *testing.T) {
			testSyncWarmLockVerifiesSnapshotOnce(t, name == "symlink-root")
		})
	}
}

func testSyncWarmLockVerifiesSnapshotOnce(t *testing.T, alias bool) {
	_, repo, _ := setupDependencyInspection(t)
	origin, working := createBareRepoWithWorkingClone(t, "warm-performance.git")
	writeSkill(t, working, "review", "Review", nil)
	sourcePath := ""
	if alias {
		sourcePath = ", path: alias"
		if err := os.Symlink("skills", filepath.Join(working, "alias")); err != nil {
			t.Fatal(err)
		}
	}
	commitAndPushAll(t, working, "review")
	writeConfig(t, filepath.Join(repo, ".agents", "config.yaml"), "apiVersion: agent-marketplace/v4\nharnesses: [factory]\nsources:\n  origin: {git: file://"+origin+", ref: main"+sourcePath+"}\nresources:\n  origin: [skill/review]\n")
	if output, err := executeCommand("sync"); err != nil {
		t.Fatalf("seed sync: %v\n%s", err, output)
	}
	lockPath := filepath.Join(repo, ".agents", "lock.yaml")
	before, _ := readLifecycleLock(t, lockPath)
	// Append a benign comment to each snapshot's .git/config so this test
	// exercises the full warm git ls-tree + ingest path (bypassing the
	// canonical local tree reader) and proves each runs exactly once.
	snapsDir := filepath.Join(cache.CacheDir(), "exact-git", "snapshots")
	if entries, readErr := os.ReadDir(snapsDir); readErr == nil {
		for _, e := range entries {
			cfgPath := filepath.Join(snapsDir, e.Name(), ".git", "config")
			if raw, cfgErr := os.ReadFile(cfgPath); cfgErr == nil {
				if err := os.WriteFile(cfgPath, append(raw, []byte("# warm-verify-once\n")...), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	bin := instrumentSyncGit(t, "printf '%s\\n' \"$*\" >> \"$AM_TEST_GIT_LOG\"\n")
	log := filepath.Join(bin, "invocations")
	ingestLog := filepath.Join(bin, "sync.log")
	t.Setenv("AGENT_MARKETPLACE_LOG_ENABLED", "true")
	t.Setenv("AGENT_MARKETPLACE_LOG_FILE", ingestLog)
	output, err := executeCommand("sync")
	if err != nil {
		t.Fatalf("warm sync: %v\n%s", err, output)
	}
	if !strings.Contains(output, "Installed 0") {
		t.Fatalf("warm sync changed installed resources: %s", output)
	}
	after, _ := readLifecycleLock(t, lockPath)
	if string(before) != string(after) {
		t.Fatal("warm sync rewrote lock")
	}
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if count := strings.Count(string(calls), "ls-tree"); count != 1 {
		t.Errorf("warm sync verified the tracked tree %d times, want once\n%s", count, calls)
	}
	if strings.Contains(string(calls), "fetch") || strings.Contains(string(calls), "clone") {
		t.Errorf("warm sync accessed its origin:\n%s", calls)
	}
	ingests, err := os.ReadFile(ingestLog)
	if err != nil {
		t.Fatal(err)
	}
	if count := strings.Count(string(ingests), `"msg":"harness ingest start"`); count != 1 {
		t.Errorf("warm sync ingested the source %d times, want once", count)
	}
	listing, err := executeCommand("list")
	if err != nil || strings.Contains(listing, "out of sync") || !strings.Contains(listing, "review") {
		t.Fatalf("list disagrees with unchanged sync: %v\n%s", err, listing)
	}
}
