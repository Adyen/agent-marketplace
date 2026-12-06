package main

import (
	"crypto/sha256"
	"encoding/hex"
	"github.com/Adyen/agent-marketplace/internal/cache"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeClaudePluginPackage(t *testing.T, dir, name, member string) {
	t.Helper()
	writePluginSourceFixture(t, dir, ".claude-plugin", name, member)
}

// writeCatalogRepo seeds a claude-marketplace working clone with one relative
// entry and, optionally, one external git entry.
func writeCatalogRepo(t *testing.T, working, externalURL string) {
	t.Helper()
	writeClaudePluginPackage(t, filepath.Join(working, "plugins", "local-kit"), "local-kit", "local-skill")
	manifest := `{"name":"team","plugins":[` +
		`{"name":"local-kit","source":"./plugins/local-kit"}`
	if externalURL != "" {
		manifest += `,{"name":"ext-kit","source":{"source":"url","url":"` + filepath.ToSlash(externalURL) + `","ref":"main"}}`
	}
	manifest += `]}`
	writeFile(t, filepath.Join(working, ".claude-plugin", "marketplace.json"), manifest)
}

func pluginLockFixture(t *testing.T) (root string) {
	t.Helper()
	root = canonicalTempDir(t)
	home := filepath.Join(root, "home")
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	config.SetTestOrganizationConfigPath(t, filepath.Join(root, "missing-org.yaml"))
	writeConfig(t, filepath.Join(home, ".agents", "config.yaml"), "apiVersion: agent-marketplace/v4\nharnesses: [claude]\n")
	return root
}

func readLock(t *testing.T, path string) (lockfile.Document, []byte) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read lock %s: %v", path, err)
	}
	doc, err := lockfile.Decode(data)
	if err != nil {
		t.Fatalf("plugin lock must decode with the strict v2 decoder: %v\n%s", err, data)
	}
	return doc, data
}

func pluginResources(doc lockfile.Document) []lockfile.GitResource {
	var out []lockfile.GitResource
	for _, registry := range doc.Registries {
		for _, root := range registry.Roots {
			for _, resource := range root.Resources {
				if resource.Kind == "plugin" {
					out = append(out, resource)
				}
			}
		}
	}
	return out
}

// spec: plugin-packages/plugin-selecting-layers-keep-the-v2-lock-format
func TestSyncPluginSelectingLayerKeepsV2LockFormat(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	root := pluginLockFixture(t)
	repo := filepath.Join(root, "repo")

	catalogOrigin, catalogWorking := createBareRepoWithWorkingClone(t, "catalog.git")
	writeCatalogRepo(t, catalogWorking, "")
	commitAndPushAll(t, catalogWorking, "seed catalog")

	writeConfig(t, filepath.Join(repo, ".agents", "config.yaml"), "apiVersion: agent-marketplace/v4\nmaterialization: {mode: file}\nsources:\n  team: {git: file://"+filepath.ToSlash(catalogOrigin)+", ref: main, format: claude-marketplace}\nresources:\n  team:\n    - plugin/local-kit\n")
	withWorkingDir(t, repo)
	if output, err := executeCommand("sync", "--no-backup"); err != nil {
		t.Fatalf("sync of a plugin-selecting layer must succeed: %v\n%s", err, output)
	}

	doc, _ := readLock(t, filepath.Join(repo, ".agents", "lock.yaml"))
	if doc.APIVersion != lockfile.APIVersionV2 {
		t.Fatalf("lock apiVersion = %q, want %q", doc.APIVersion, lockfile.APIVersionV2)
	}
	plugins := pluginResources(doc)
	if len(plugins) != 1 || plugins[0].Name != "local-kit" {
		t.Fatalf("lock must carry exactly one plugin record for local-kit: %+v", plugins)
	}
	if len(plugins[0].SupportFiles) == 0 {
		t.Fatalf("plugin record must carry the verified file inventory")
	}
	found := false
	for _, registry := range doc.Registries {
		for _, r := range registry.Roots {
			if r.RevisionSchema == "plugin-v1" && r.SourceHarness == "claude-marketplace" {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("format root must use revision_schema plugin-v1 with the format ID as source_harness:\n%+v", doc.Registries)
	}
}

// writeTwoMemberPluginPackage seeds a claude-plugin package carrying two
// skill members, so one layer can exclude a member another layer keeps.
func writeTwoMemberPluginPackage(t *testing.T, dir, name, member, extra string) {
	t.Helper()
	writeClaudePluginPackage(t, dir, name, member)
	skillDir := filepath.Join(dir, "skills", extra)
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: "+extra+"\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// spec: plugin-packages/external-catalog-entry-is-locked-to-its-own-commit
func TestSyncExternalCatalogEntryLockedToOwnCommit(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	root := pluginLockFixture(t)
	repo := filepath.Join(root, "repo")

	entryOrigin, entryWorking := createBareRepoWithWorkingClone(t, "entry.git")
	writeClaudePluginPackage(t, entryWorking, "ext-kit", "ext-skill")
	commitAndPushAll(t, entryWorking, "seed entry")
	lockedCommit := gitHead(t, entryWorking)

	catalogOrigin, catalogWorking := createBareRepoWithWorkingClone(t, "catalog.git")
	writeCatalogRepo(t, catalogWorking, entryOrigin)
	commitAndPushAll(t, catalogWorking, "seed catalog")

	writeConfig(t, filepath.Join(repo, ".agents", "config.yaml"), "apiVersion: agent-marketplace/v4\nmaterialization: {mode: file}\nsources:\n  team: {git: file://"+filepath.ToSlash(catalogOrigin)+", ref: main, format: claude-marketplace}\nresources:\n  team:\n    - plugin/ext-kit\n")
	withWorkingDir(t, repo)
	lockPath := filepath.Join(repo, ".agents", "lock.yaml")
	if output, err := executeCommand("sync", "--no-backup"); err != nil {
		t.Fatalf("sync of an external plugin selection must succeed: %v\n%s", err, output)
	}
	doc, before := readLock(t, lockPath)
	var entryRegistry *lockfile.GitRegistry
	for i := range doc.Registries {
		r := &doc.Registries[i]
		for _, rt := range r.Roots {
			for _, res := range rt.Resources {
				if res.Kind == "plugin" && res.Name == "ext-kit" {
					entryRegistry = r
				}
			}
		}
	}
	if entryRegistry == nil {
		t.Fatalf("external plugin must be locked on its own registry record:\n%s", before)
	}
	if !strings.HasSuffix(entryRegistry.Commit.String(), lockedCommit) {
		t.Fatalf("external record commit = %s, want %s", entryRegistry.Commit.String(), lockedCommit)
	}
	contentDigest := ""
	for _, rt := range entryRegistry.Roots {
		for _, res := range rt.Resources {
			if res.Kind == "plugin" {
				contentDigest = res.ContentDigest.String()
			}
		}
	}

	// Move the entry ref past the locked commit; locked mode must still use
	// the recorded commit, observable through the unchanged lock bytes and
	// the unchanged plugin content digest.
	writeFile(t, filepath.Join(entryWorking, "moved.txt"), "moved")
	commitAndPushAll(t, entryWorking, "advance entry main")

	output, err := executeCommand("sync", "--locked")
	if err != nil {
		t.Fatalf("sync --locked must use the recorded external commit: %v\n%s", err, output)
	}
	_, after := readLock(t, lockPath)
	if string(after) != string(before) {
		t.Fatalf("sync --locked must leave lock bytes unchanged:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	docAfter, _ := readLock(t, lockPath)
	got := ""
	for _, registry := range docAfter.Registries {
		for _, rt := range registry.Roots {
			for _, res := range rt.Resources {
				if res.Kind == "plugin" && res.Name == "ext-kit" {
					got = res.ContentDigest.String()
				}
			}
		}
	}
	if got != contentDigest {
		t.Fatalf("locked plugin content digest changed after ref moved: %s -> %s", contentDigest, got)
	}
}

// spec: plugin-packages/catalog-listed-origin-outside-source-policy-is-refused
func TestSyncCatalogListedOriginOutsideSourcePolicyIsRefused(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	root := pluginLockFixture(t)
	repo := filepath.Join(root, "repo")

	catalogDir := filepath.Join(root, "marketplace")
	writeClaudePluginPackage(t, filepath.Join(catalogDir, "plugins", "local-kit"), "local-kit", "local-skill")
	writeFile(t, filepath.Join(catalogDir, ".claude-plugin", "marketplace.json"),
		`{"name":"team","plugins":[`+
			`{"name":"local-kit","source":"./plugins/local-kit"},`+
			`{"name":"ext-kit","source":{"source":"url","url":"https://disallowed.example.com/team/ext-kit.git","ref":"main"}}]}`)

	writeConfig(t, filepath.Join(repo, ".agents", "config.yaml"), "apiVersion: agent-marketplace/v4\nmaterialization: {mode: file}\nallowed_registries: ['^catalog\\.example\\.com/']\nsources:\n  team: {directory: "+filepath.ToSlash(catalogDir)+", format: claude-marketplace}\nresources:\n  team:\n    - plugin/ext-kit\n")
	withWorkingDir(t, repo)

	output, err := executeCommand("sync", "--no-backup")
	if err == nil {
		t.Fatalf("selecting a catalog-listed origin outside the source policy must fail:\n%s", output)
	}
	if !strings.Contains(output, "allowed_registries") || !strings.Contains(output, "disallowed.example.com") {
		t.Fatalf("refusal must name the policy and the origin:\n%s", output)
	}
	if !strings.Contains(output, "ext-kit") {
		t.Fatalf("refusal must name the catalog entry:\n%s", output)
	}
	if _, statErr := os.Stat(filepath.Join(repo, ".agents", "lock.yaml")); !os.IsNotExist(statErr) {
		t.Fatalf("no lock may be written when the origin is refused")
	}
	// The refused origin must never have been cloned: no object store or
	// snapshot for it may exist in the exact-git cache.
	cacheRoot := filepath.Join(root, "cache")
	found := false
	_ = filepath.Walk(cacheRoot, func(path string, _ os.FileInfo, _ error) error {
		if strings.Contains(path, "disallowed") {
			found = true
		}
		return nil
	})
	if found {
		t.Fatalf("refused origin must not be cloned or fetched")
	}
}

// spec: plugin-delivery/external-catalog-entry-is-decomposed-from-its-locked-commit
// Deselecting a plugin whose catalog entry is external must report the lock
// stale; the next plain sync drops the external record.
func TestSyncDeselectedExternalEntryMakesLockStale(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	root := pluginLockFixture(t)
	repo := filepath.Join(root, "repo")

	entryOrigin, entryWorking := createBareRepoWithWorkingClone(t, "entry.git")
	writeClaudePluginPackage(t, entryWorking, "ext-kit", "ext-skill")
	if err := os.MkdirAll(filepath.Join(entryWorking, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(entryWorking, "scripts", "check.sh"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	addPluginHook(t, entryWorking, "PreToolUse", "${CLAUDE_PLUGIN_ROOT}/scripts/check.sh")
	commitAndPushAll(t, entryWorking, "seed entry")

	catalogOrigin, catalogWorking := createBareRepoWithWorkingClone(t, "catalog.git")
	writeCatalogRepo(t, catalogWorking, entryOrigin)
	commitAndPushAll(t, catalogWorking, "seed catalog")

	cfgPath := filepath.Join(repo, ".agents", "config.yaml")
	configBody := func(selectPlugin bool) string {
		resources := ""
		if selectPlugin {
			resources = "\nresources:\n  team:\n    - plugin/ext-kit\n"
		}
		return "apiVersion: agent-marketplace/v4\nmaterialization: {mode: file}\nsources:\n  team: {git: file://" + filepath.ToSlash(catalogOrigin) + ", ref: main, format: claude-marketplace}\n" + resources
	}
	writeConfig(t, cfgPath, configBody(true))
	withWorkingDir(t, repo)
	lockPath := filepath.Join(repo, ".agents", "lock.yaml")
	output, err := executeCommand("sync", "--no-backup")
	if err != nil {
		t.Fatalf("sync of an external plugin selection must succeed: %v\n%s", err, output)
	}
	if strings.Contains(output, "plugin.delivery.pending") {
		t.Fatalf("external plugin delivery must not remain pending:\n%s", output)
	}
	memberPath := filepath.Join(repo, ".claude", "skills", "ext-kit-ext-skill", "SKILL.md")
	if _, err := os.Stat(memberPath); err != nil {
		t.Fatalf("external plugin member must be delivered under its plugin namespace: %v", err)
	}
	generationScripts, err := filepath.Glob(filepath.Join(root, "state", "agent-marketplace", "packages", "*", "scripts", "check.sh"))
	if err != nil || len(generationScripts) != 1 {
		t.Fatalf("external plugin package generation scripts = %v / %v", generationScripts, err)
	}
	generationRoot := filepath.Dir(filepath.Dir(generationScripts[0]))
	settings, err := os.ReadFile(filepath.Join(repo, ".claude", "settings.json"))
	if err != nil || !strings.Contains(string(settings), filepath.Join(generationRoot, "scripts", "check.sh")) {
		t.Fatalf("plugin-root reference must resolve into the delivered generation: %s / %v", settings, err)
	}
	_, before := readLock(t, lockPath)

	writeConfig(t, cfgPath, configBody(false))
	output, err = executeCommand("sync", "--check")
	if err == nil {
		t.Fatalf("sync --check must report stale after the external entry was deselected:\n%s", output)
	}
	if !strings.Contains(output, "lock.") {
		t.Fatalf("sync --check must report a stale lock diagnostic, got:\n%s", output)
	}
	_, after := readLock(t, lockPath)
	if string(after) != string(before) {
		t.Fatalf("sync --check must write nothing after reporting stale")
	}

	if output, err := executeCommand("sync", "--no-backup"); err != nil {
		t.Fatalf("sync after deselecting must succeed: %v\n%s", err, output)
	}
	doc, data := readLock(t, lockPath)
	for _, registry := range doc.Registries {
		for _, rt := range registry.Roots {
			for _, res := range rt.Resources {
				if res.Kind == "plugin" {
					t.Fatalf("deselected external record must be dropped from the lock:\n%s", data)
				}
			}
		}
	}
	if len(doc.Registries) != 1 {
		t.Fatalf("only the catalog's own record must remain:\n%s", data)
	}
}

// spec: plugin-delivery/cache-deletion-keeps-installed-plugins-working
func TestSyncCheckWorksAfterPluginAcquisitionCacheIsDeleted(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	root := pluginLockFixture(t)
	repo := filepath.Join(root, "repo")
	origin, working := createBareRepoWithWorkingClone(t, "plugin.git")
	writeClaudePluginPackage(t, working, "ext-kit", "ext-skill")
	commitAndPushAll(t, working, "seed plugin package")
	writeConfig(t, filepath.Join(repo, ".agents", "config.yaml"),
		"apiVersion: agent-marketplace/v4\nmaterialization: {mode: file}\nsources:\n  team: {git: file://"+
			filepath.ToSlash(origin)+", ref: main, format: claude-plugin}\nresources:\n  team:\n    - plugin/ext-kit\n")
	withWorkingDir(t, repo)

	output, err := executeCommand("sync", "--no-backup")
	if err != nil {
		t.Fatalf("initial plugin sync failed: %v\n%s", err, output)
	}
	generations, err := filepath.Glob(filepath.Join(root, "state", "agent-marketplace", "packages", "*", ".claude-plugin", "plugin.json"))
	if err != nil || len(generations) != 1 {
		t.Fatalf("published plugin generations = %v / %v; sync: %s", generations, err, output)
	}
	generationDir := filepath.Dir(generations[0])
	before := snapshotPluginGeneration(t, generationDir)
	sourceURL := "file://" + filepath.ToSlash(origin)
	canonicalSource, err := lockfile.CanonicalGitConfigURL(sourceURL)
	if err != nil {
		t.Fatal(err)
	}
	objectKey := sha256.Sum256([]byte(canonicalSource))
	acquisitionCache := filepath.Join(cache.CacheDir(), "exact-git", "objects", hex.EncodeToString(objectKey[:])+".git")
	if _, err := os.Stat(acquisitionCache); err != nil {
		t.Fatalf("external plugin acquisition cache was not created: %v", err)
	}
	if err := os.RemoveAll(acquisitionCache); err != nil {
		t.Fatalf("remove acquisition cache: %v", err)
	}

	output, err = executeCommand("sync", "--check")
	if err != nil {
		t.Fatalf("sync --check must not depend on the removed acquisition cache: %v\n%s", err, output)
	}
	after := snapshotPluginGeneration(t, generationDir)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("sync --check changed the immutable package generation: before=%v after=%v", before, after)
	}
}
