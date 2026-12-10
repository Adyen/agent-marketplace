package cache

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"github.com/Adyen/agent-marketplace/internal/testutil"
)

func exactGitRootFixture(t *testing.T) (string, string, GitOID) {
	t.Helper()
	testutil.IsolateGitEnvironment(t)
	t.Setenv("HOME", t.TempDir())
	repo := newExactGitRepository(t, "sha1")
	work := filepath.Join(filepath.Dir(repo), "work")
	skills := filepath.Join(work, "skills")
	if err := os.MkdirAll(skills, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"skill.md": "skill payload\n",
		"run.sh":   "#!/bin/sh\nexit 0\n",
	} {
		if err := os.WriteFile(filepath.Join(skills, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(filepath.Join(skills, "run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("skill.md", filepath.Join(skills, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(work, "commands"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "commands", "command.md"), []byte("outside command\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(work, "skills[ab]"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "skills[ab]", "literal.txt"), []byte("literal root\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(work, "skillsa"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "skillsa", "wildcard.txt"), []byte("not in literal root\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitTest(t, work, "add", ".")
	gitTest(t, work, "commit", "-m", "root fixture")
	gitTest(t, work, "push", "origin", "HEAD:main")
	oid := resolveExactGitRefForTest(t, "https://example.invalid/root-scoped", repo, "main")
	return "https://example.invalid/root-scoped", repo, oid
}

func installExactGitStageCountingGit(t *testing.T, config string, beforeExec ...string) func(...string) int {
	t.Helper()
	t.Setenv("AM_TEST_ATTR_SYSTEM", filepath.Join(t.TempDir(), "attributes"))
	t.Setenv("AM_TEST_ATTR_GLOBAL", filepath.Join(config, "git", "attributes"))
	return installCountingGit(t, append([]string{`case " $* " in *" --git-dir=/dev/null var -l "*) printf 'GIT_ATTR_SYSTEM=%s\nGIT_ATTR_GLOBAL=%s\n' "$AM_TEST_ATTR_SYSTEM" "$AM_TEST_ATTR_GLOBAL"; exit 0 ;; esac`}, beforeExec...)...)
}

func assertExactGitLocalStageCalls(t *testing.T, count func(...string) int, wantInits int) {
	t.Helper()
	inits := count(".snapshot-stage-", " init --object-format=")
	fetches := count(".snapshot-stage-", " fetch ")
	checkouts := count(".snapshot-stage-", " checkout ")
	if inits != wantInits || fetches != 0 || checkouts != 0 {
		t.Errorf("native staging calls = %d init, %d fetch, %d checkout; want %d init and no fetch or checkout", inits, fetches, checkouts, wantInits)
	}
}

func exactGitSnapshotFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(root, func(candidate string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, candidate)
		if err != nil {
			return err
		}
		if rel == ".git" {
			return filepath.SkipDir
		}
		if !entry.IsDir() {
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestExactGitLocalObjectOperations(t *testing.T) {
	testutil.IsolateGitEnvironment(t)
	for _, algorithm := range []string{"sha1", "sha256"} {
		t.Run(algorithm, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			config := t.TempDir()
			t.Setenv("XDG_CONFIG_HOME", config)
			repo := newExactGitRepository(t, algorithm)
			work := filepath.Join(filepath.Dir(repo), "work")
			const root = "skills/nested"
			const file = root + "/skill.md"
			if err := os.MkdirAll(filepath.Join(work, root), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(work, file), []byte("scoped skill\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			gitTest(t, work, "add", file)
			gitTest(t, work, "commit", "-m", "scoped skill")
			gitTest(t, work, "push", "origin", "HEAD:main")
			commit := strings.TrimSpace(gitTest(t, repo, "rev-parse", "refs/heads/main"))
			oid := exactGitOIDForTest(t, algorithm+":"+commit)
			const canonical = "https://example.invalid/local-object-operations"
			store := exactGitObjectStorePath(canonical)
			count := installExactGitStageCountingGit(t, config)
			ctx := WithExactGitVerificationScope(context.Background())

			whole, err := AcquireExactGitWithContext(ctx, canonical, repo, oid)
			if err != nil {
				t.Fatalf("acquire with a new store: %v", err)
			}
			assertExactGitLocalStageCalls(t, count, 1)
			if got := count("init --bare", store); got != 0 {
				t.Errorf("native bare-store init calls = %d, want 0", got)
			}
			storePWD := resolvedPWDMatcher(t, store)
			if got := count(storePWD, "fetch --force"); got != 1 {
				t.Errorf("cold native fetch calls = %d, want 1", got)
			}
			beforeCat, beforeRev := count(storePWD, "cat-file"), count(storePWD, "rev-parse")
			path, err := AcquireExactGitWithRootContext(ctx, canonical, repo+".offline", oid, root)
			if err != nil {
				t.Fatalf("acquire a new root using only local objects: %v", err)
			}
			assertExactGitLocalStageCalls(t, count, 2)
			if got := count("--git-dir=/dev/null var -l"); got != 1 {
				t.Errorf("native attribute policy probes across two publications = %d, want 1", got)
			}
			if got := count(storePWD, "cat-file") - beforeCat; got != 0 {
				t.Errorf("native store cat-file calls for existing commit and scoped root = %d, want 0", got)
			}
			if got := count(storePWD, "rev-parse") - beforeRev; got != 0 {
				t.Errorf("native store rev-parse calls for existing commit = %d, want 0", got)
			}
			if got := exactGitSnapshotFiles(t, path); !reflect.DeepEqual(got, []string{file}) {
				t.Errorf("scoped snapshot files = %v, want only %s", got, file)
			}
			for _, snapshot := range []string{whole, path} {
				if got := strings.TrimSpace(gitTest(t, snapshot, "rev-list", "--count", "HEAD")); got != "2" {
					t.Errorf("snapshot history length = %q, want 2", got)
				}
			}
			if got := strings.TrimSpace(gitTest(t, store, "rev-parse", "--show-object-format", "--is-bare-repository", oid.Hex()+"^{commit}")); got != algorithm+"\ntrue\n"+oid.Hex() {
				t.Errorf("native Git store format, bare status, and commit = %q", got)
			}
		})
	}
}

func exactGitOIDForTest(t testing.TB, value string) GitOID {
	t.Helper()
	oid, err := ParseGitOID(value)
	if err != nil {
		t.Fatal(err)
	}
	return oid
}

func TestExactGitRootSnapshotContainsAndVerifiesOnlyConfiguredFiles(t *testing.T) {
	source, repo, oid := exactGitRootFixture(t)
	snapshot, err := AcquireExactGitWithRootContext(context.Background(), source, repo, oid, "skills")
	if err != nil {
		t.Fatalf("acquire root-scoped snapshot: %v", err)
	}
	var consumed string
	if err := WithAcquiredExactGitRoot(context.Background(), source, repo, oid, "skills", func(path string) error {
		consumed = path
		return nil
	}); err != nil {
		t.Fatalf("consume acquired root-scoped snapshot: %v", err)
	}
	if consumed != snapshot {
		t.Fatalf("acquired consumer path = %q, want %q", consumed, snapshot)
	}
	want := []string{"skills/alias", "skills/run.sh", "skills/skill.md"}
	if got := exactGitSnapshotFiles(t, snapshot); !reflect.DeepEqual(got, want) {
		t.Fatalf("root snapshot files = %v, want %v", got, want)
	}
	if info, err := os.Lstat(filepath.Join(snapshot, "skills", "run.sh")); err != nil || info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("executable mode was not preserved: %v, %v", info, err)
	}
	if target, err := os.Readlink(filepath.Join(snapshot, "skills", "alias")); err != nil || target != "skill.md" {
		t.Fatalf("symlink was not preserved: target=%q error=%v", target, err)
	}
	if err := os.MkdirAll(filepath.Join(snapshot, "commands"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(snapshot, "commands", "added-after-publication"), []byte("outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, release, err := LeaseExactGitReadOnlyWithRootContext(context.Background(), source, oid, "skills"); err != nil {
		t.Fatalf("verify after adding content outside the root: %v", err)
	} else {
		release()
	}
	if err := os.WriteFile(filepath.Join(snapshot, "skills", "skill.md"), []byte("tampered\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, release, err := LeaseExactGitReadOnlyWithRootContext(context.Background(), source, oid, "skills"); !errors.Is(err, ErrExactGitSnapshotUntrusted) {
		if release != nil {
			release()
		}
		t.Fatalf("verify after changing content inside the root error = %v, want ErrExactGitSnapshotUntrusted", err)
	}
}

func TestExactGitRootPublicationChecksOutOnlyConfiguredRoot(t *testing.T) {
	source, repo, oid := exactGitRootFixture(t)
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	count := installExactGitStageCountingGit(t, config)

	snapshot, err := AcquireExactGitWithRootContext(context.Background(), source, repo, oid, "skills")
	if err != nil {
		t.Fatalf("acquire root-scoped snapshot: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(snapshot, "commands", "command.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("outside tracked file exists after publication: %v", err)
	}
	state, ok := readExactGitLocalState(snapshot, false)
	if !ok || state.head != oid.Hex() {
		t.Fatalf("published repository state = %#v, %v; want canonical metadata and detached HEAD %s", state, ok, oid.Hex())
	}

	if got := exactGitSnapshotFiles(t, snapshot); !reflect.DeepEqual(got, []string{"skills/alias", "skills/run.sh", "skills/skill.md"}) {
		t.Fatalf("published snapshot files = %v, want only the configured root", got)
	}
	assertExactGitLocalStageCalls(t, count, 1)
	if got := count("--git-dir=/dev/null var -l"); got != 1 {
		t.Fatalf("native attribute policy probes without a verification scope = %d, want 1", got)
	}
}

func TestExactGitRootPublicationRetainsNativeAttributeConversion(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	source, repo, _ := exactGitRootFixture(t)
	work := filepath.Join(filepath.Dir(repo), "work")
	if err := os.WriteFile(filepath.Join(work, ".gitattributes"), []byte("skills/skill.md text eol=crlf\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitTest(t, work, "add", ".gitattributes")
	gitTest(t, work, "commit", "-m", "checkout conversion")
	gitTest(t, work, "push", "origin", "HEAD:main")
	oid := exactGitOIDForTest(t, "sha1:"+strings.TrimSpace(gitTest(t, work, "rev-parse", "HEAD")))
	count := installExactGitStageCountingGit(t, config)
	path, err := AcquireExactGitWithContext(context.Background(), source, repo, oid)
	if path != "" || !errors.Is(err, ErrExactGitSnapshotUntrusted) {
		t.Fatalf("acquire with converted tracked bytes = %q, %v; want untrusted snapshot and no publication", path, err)
	}
	if got := count(".snapshot-stage-", "checkout --detach --force "+oid.Hex()); got != 1 {
		t.Fatalf("native whole checkouts for tracked attributes = %d, want 1", got)
	}
}

func TestExactGitRootPublicationRetainsNativeTemplateAttributes(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	source, repo, oid := exactGitRootFixture(t)
	template := t.TempDir()
	if err := os.Mkdir(filepath.Join(template, "info"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(template, "info", "attributes"), []byte("skills/skill.md text eol=crlf\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AM_TEST_GIT_TEMPLATE", template)
	count := installExactGitStageCountingGit(t, config, `
case "${PWD##*/}: $* " in
  .snapshot-stage-*:*\ init\ --object-format=*) export GIT_TEMPLATE_DIR="$AM_TEST_GIT_TEMPLATE" ;;
esac`)
	path, err := AcquireExactGitWithContext(context.Background(), source, repo, oid)
	if path != "" || !errors.Is(err, ErrExactGitSnapshotUntrusted) {
		t.Fatalf("acquire with template attributes = %q, %v; want untrusted snapshot and no publication", path, err)
	}
	snapshot := exactGitSnapshotPath(source, oid)
	if _, err := os.Lstat(snapshot); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("snapshot exists after refused publication: %v", err)
	}
	if stages, err := filepath.Glob(filepath.Join(filepath.Dir(snapshot), ".snapshot-stage-*")); err != nil || len(stages) != 0 {
		t.Fatalf("staging residue after refused publication = %v, %v", stages, err)
	}
	if got := count(".snapshot-stage-", " init --object-format="); got != 1 {
		t.Errorf("native stage inits = %d, want 1", got)
	}
	if got := count(".snapshot-stage-", "checkout --detach --force "+oid.Hex()); got != 1 {
		t.Errorf("native whole checkouts for template attributes = %d, want 1", got)
	}
}

func TestExactGitRootPublicationRechecksNativeAttributeFiles(t *testing.T) {
	source, repo, oid := exactGitRootFixture(t)
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	count := installExactGitStageCountingGit(t, config)
	ctx := WithExactGitVerificationScope(context.Background())
	if _, err := AcquireExactGitWithContext(ctx, source, repo, oid); err != nil {
		t.Fatalf("acquire before attributes exist: %v", err)
	}
	if err := os.Mkdir(filepath.Join(config, "git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config, "git", "attributes"), []byte("skills/skill.md text eol=crlf\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path, err := AcquireExactGitWithContext(ctx, source+"-with-attributes", repo, oid)
	if path != "" || !errors.Is(err, ErrExactGitSnapshotUntrusted) {
		t.Fatalf("acquire with XDG attributes = %q, %v; want untrusted snapshot and no publication", path, err)
	}
	if got := count(".snapshot-stage-", "checkout --detach --force "+oid.Hex()); got != 1 {
		t.Errorf("native checkouts across both acquisitions = %d, want only the attribute-aware checkout", got)
	}
	if got := count("--git-dir=/dev/null var -l"); got != 1 {
		t.Errorf("native attribute policy probes across both acquisitions = %d, want 1", got)
	}
}

func TestExactGitRootLiteralPathAndSymlinkComponents(t *testing.T) {
	source, repo, oid := exactGitRootFixture(t)
	snapshot, err := AcquireExactGitWithRootContext(context.Background(), source, repo, oid, "skills[ab]")
	if err != nil {
		t.Fatalf("acquire literal root: %v", err)
	}
	if got, want := exactGitSnapshotFiles(t, snapshot), []string{"skills[ab]/literal.txt"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("literal root files = %v, want %v", got, want)
	}

	snapshot, err = AcquireExactGitWithRootContext(context.Background(), source, repo, oid, "skills")
	if err != nil {
		t.Fatalf("acquire skills root: %v", err)
	}
	realRoot := filepath.Join(snapshot, "skills-real")
	if err := os.Rename(filepath.Join(snapshot, "skills"), realRoot); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realRoot, filepath.Join(snapshot, "skills")); err != nil {
		t.Fatal(err)
	}
	if _, release, err := LeaseExactGitReadOnlyWithRootContext(context.Background(), source, oid, "skills"); !errors.Is(err, ErrExactGitSnapshotUntrusted) {
		if release != nil {
			release()
		}
		t.Fatalf("verify through a symlink root component error = %v, want ErrExactGitSnapshotUntrusted", err)
	}
}

func TestExactGitRootFallbackAndNormalization(t *testing.T) {
	source, repo, oid := exactGitRootFixture(t)
	for input, want := range map[string]string{"": ".", ".": ".", "./skills//": "skills"} {
		got, err := NormalizeExactGitRoot(input)
		if err != nil || got != want {
			t.Fatalf("NormalizeExactGitRoot(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	for _, root := range []string{"/skills", "../skills", "skills/../../outside", `skills\child`} {
		if _, err := NormalizeExactGitRoot(root); err == nil {
			t.Fatalf("NormalizeExactGitRoot(%q) succeeded, want rejection", root)
		}
	}
	legacy := snapshotKey(source, oid)
	if got := snapshotKeyForRoot(source, oid, "."); got != legacy {
		t.Fatalf("root . key = %q, want legacy key %q", got, legacy)
	}
	if snapshotKeyForRoot(source, oid, "skills") == legacy ||
		snapshotKeyForRoot(source, oid, "skills") == snapshotKeyForRoot(source, oid, "commands") {
		t.Fatal("distinct configured roots shared an exact snapshot key")
	}

	whole, err := AcquireExactGitWithContext(context.Background(), source, repo, oid)
	if err != nil {
		t.Fatalf("acquire whole-repository snapshot: %v", err)
	}
	fallback, err := AcquireExactGitWithRootContext(context.Background(), source, repo, oid, "commands/command.md")
	if err != nil {
		t.Fatalf("acquire non-tree root fallback: %v", err)
	}
	if fallback != whole {
		t.Fatalf("non-tree root returned %q, want whole-repository snapshot %q", fallback, whole)
	}
	if _, err := AcquireExactGitWithRootContext(context.Background(), source, repo, oid, "../escape"); err == nil {
		t.Fatal("acquire accepted an escaping root")
	}
}

func TestExactGitRootReadOnlyUsesWholeRepositoryFallback(t *testing.T) {
	source, repo, oid := exactGitRootFixture(t)
	whole, err := AcquireExactGitWithContext(context.Background(), source, repo, oid)
	if err != nil {
		t.Fatalf("acquire whole-repository snapshot: %v", err)
	}
	rootSnapshot := exactGitSnapshotPathForRoot(source, oid, "skills")
	if _, err := os.Lstat(rootSnapshot); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("root snapshot already exists: %v", err)
	}
	if err := os.WriteFile(filepath.Join(whole, "commands", "command.md"), []byte("outside changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	path, release, err := LeaseExactGitReadOnlyWithRootContext(context.Background(), source, oid, "skills")
	if err != nil {
		t.Fatalf("read-only root fallback: %v", err)
	}
	if path != whole {
		release()
		t.Fatalf("read-only fallback path = %q, want whole snapshot %q", path, whole)
	}
	release()
	if _, err := os.Lstat(rootSnapshot); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read-only fallback published a root snapshot: %v", err)
	}
	if err := WithExactGitReadOnlyRoot(context.Background(), source, oid, "skills", func(path string) error {
		if path != whole {
			t.Fatalf("read-only callback path = %q, want %q", path, whole)
		}
		return nil
	}); err != nil {
		t.Fatalf("read-only callback fallback: %v", err)
	}
	if err := os.WriteFile(filepath.Join(whole, "skills", "skill.md"), []byte("tampered\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, release, err := LeaseExactGitReadOnlyWithRootContext(context.Background(), source, oid, "skills"); !errors.Is(err, ErrExactGitSnapshotUntrusted) {
		if release != nil {
			release()
		}
		t.Fatalf("read-only fallback did not verify its consumed root: %v", err)
	}

	missingOID := exactGitOIDForTest(t, "sha1:"+strings.Repeat("b", 40))
	if _, release, err := LeaseExactGitReadOnlyWithRootContext(context.Background(), source, missingOID, "skills"); !errors.Is(err, ErrExactGitSnapshotUnavailable) {
		if release != nil {
			release()
		}
		t.Fatalf("missing read-only snapshots error = %v, want ErrExactGitSnapshotUnavailable", err)
	}
}

func TestExactGitRootGarbageCollectionReachability(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	source := "https://example.invalid/root-gc"
	oid := exactGitOIDForTest(t, "sha1:"+strings.Repeat("a", 40))
	rootKey := snapshotKeyForRoot(source, oid, "skills")
	orphanKey := snapshotKeyForRoot(source, oid, "commands")
	snapshotDir := filepath.Join(exactGitRoot(), "snapshots")
	for _, key := range []string{snapshotKey(source, oid), rootKey, orphanKey} {
		if err := os.MkdirAll(filepath.Join(snapshotDir, key), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	doc := lockfile.Document{
		APIVersion: lockfile.APIVersionV1,
		Scope:      lockfile.ScopeRepo,
		Registries: []lockfile.GitRegistry{{
			URL: source, Ref: "main", Commit: oid,
			Roots: []lockfile.GitRoot{{Path: "skills", SourceHarness: "factory", RevisionSchema: "v1", RevisionDigest: lockfile.Digest("sha256:" + strings.Repeat("c", 64))}},
		}},
	}
	_, reachable, err := garbageCollectExactGitUnderLease(context.Background(), true, []lockfile.Document{doc}, nil)
	if err != nil {
		t.Fatalf("dry-run exact Git GC: %v", err)
	}
	for _, key := range []string{snapshotKey(source, oid), rootKey} {
		if _, ok := reachable[key]; !ok {
			t.Fatalf("reachable snapshots omit key %q", key)
		}
	}
	if _, ok := reachable[orphanKey]; ok {
		t.Fatalf("GC retained unconfigured root key %q", orphanKey)
	}
}
