package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

const cliSatisfactionSentinel = "rm -rf /sentinel-payload"

type cliSatisfactionCase int

const (
	cliSatisfactionComplete cliSatisfactionCase = iota
	cliSatisfactionIncomplete
	cliSatisfactionCorrupt
)

func cliSeedHookSatisfaction(t *testing.T, nativeRoot string, d cliNativeDoc, doc string, fps map[string]string, evidenceCase cliSatisfactionCase) (statePath string) {
	t.Helper()
	abs := filepath.Join(nativeRoot, filepath.FromSlash(d.rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	store, err := ownership.Open(nativeRoot)
	if err != nil {
		t.Fatal(err)
	}
	entry := nativeHookProofEntry(t, d.event, d.rule, cliHookNames[0], fps[cliHookNames[0]])
	pairs := []any{}
	for _, name := range cliHookNames {
		pairs = append(pairs, map[string]any{"resource": name, "source_digest": fps[name]})
	}
	switch evidenceCase {
	case cliSatisfactionIncomplete:
		pairs = pairs[:1]
	case cliSatisfactionCorrupt:
		pairs = append(pairs, map[string]any{"resource": cliSatisfactionSentinel, "source_digest": "sha256:zz"})
	}
	record := map[string]any{
		"version":        1,
		"canonical_root": store.CanonicalRoot(),
		"root_key":       store.RootKey(),
		"generation":     1,
		"updated_at":     "2026-10-04T00:00:00Z",
		"files": map[string]any{d.rel: map[string]any{
			"content_digest": ownership.Digest([]byte(doc)),
			"entries":        []any{},
			"hook_satisfactions": []any{map[string]any{
				"container":       d.event,
				"identity_digest": entry.IdentityDigest,
				"value_digest":    entry.ValueDigest,
				"sources":         pairs,
			}},
		}},
	}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(store.StateFile()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.StateFile(), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return store.StateFile()
}

func cliSatisfactionFixture(t *testing.T, d cliNativeDoc) (homeDir, repoRoot, nativeRoot, nativePath, legacyPath, lockPath, configPath string, fps map[string]string) {
	t.Helper()
	homeDir = t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("XDG_STATE_HOME", filepath.Join(homeDir, "state"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(homeDir, "cache"))
	repoRoot = filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repoRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	fps = cliSharedHookFingerprints(t, repoRoot, homeDir, d)
	base := repoRoot
	if d.machineScope {
		base = homeDir
	}
	nativeRoot = filepath.Join(base, d.rootDir)
	nativePath = filepath.Join(nativeRoot, filepath.FromSlash(d.rel))
	legacyPath = cliLegacyHookPath(d, repoRoot, homeDir)
	lockPath = filepath.Join(repoRoot, ".agents", "lock.yaml")
	configPath = filepath.Join(repoRoot, ".agents", "config.yaml")
	if d.machineScope {
		lockPath = filepath.Join(homeDir, ".agents", "lock.yaml")
		configPath = filepath.Join(homeDir, ".agents", "config.yaml")
	}
	return
}

func seedCliOwnershipLock(t *testing.T, root string) string {
	t.Helper()
	store, err := ownership.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.WithWriteSessionContext(context.Background(), "seed-cli-ownership-lock", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	return store.LockPath()
}

func cliTwinAndSiblingDoc(d cliNativeDoc) string {
	sibling := `{"command":"./handwritten.sh","matcher":"Bash","type":"command"}`
	twin := `{"_managed_by":"agent-marketplace","command":"` + cliSharedHookCommand + `","matcher":"Bash","type":"command"}`
	switch d.target {
	case "claude":
		return `{"hooks":{"PreToolUse":[` + sibling + `,` + twin + `]}}` + "\n"
	case "cursor":
		sibling = `{"command":"./handwritten.sh","event":"PreToolUse","matcher":"Bash","type":"command"}`
		twin = `{"_managed_by":"agent-marketplace","command":"` + cliSharedHookCommand + `","event":"PreToolUse","matcher":"Bash","type":"command"}`
		return `{"hooks":{"PreToolUse":[` + sibling + `,` + twin + `]}}` + "\n"
	case "factory":
		sibling = `{"hooks":[{"command":"./handwritten.sh","type":"command"}],"matcher":"Bash"}`
		twin = `{"_managed_by":"agent-marketplace","hooks":[{"command":"` + cliSharedHookCommand + `","type":"command"}],"matcher":"Bash"}`
		return `{"PreToolUse":[` + sibling + `,` + twin + `]}` + "\n"
	default:
		return `{"hooks":{"pre_run_command":[{"command":"./handwritten.sh"},{"_managed_by":"agent-marketplace","command":"` + cliSharedHookCommand + `"}]}}` + "\n"
	}
}

func cliTree(t *testing.T, root string) []string {
	t.Helper()
	if _, err := os.Lstat(root); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		t.Fatal(err)
	}
	var paths []string
	if err := filepath.WalkDir(root, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		paths = append(paths, rel)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	sort.Strings(paths)
	return paths
}

func assertCliTreeUnchanged(t *testing.T, phase, root string, before []string) {
	t.Helper()
	after := cliTree(t, root)
	if len(after) != len(before) {
		t.Fatalf("%s: tree under %s changed: %v -> %v", phase, root, before, after)
	}
	for i := range after {
		if after[i] != before[i] {
			t.Fatalf("%s: tree under %s changed: %v -> %v", phase, root, before, after)
		}
	}
}

type cliFilesystemEntry struct {
	mode       os.FileMode
	size       int64
	modified   int64
	data       []byte
	linkTarget string
}

func cliFilesystemSnapshot(t *testing.T, root string) map[string]cliFilesystemEntry {
	t.Helper()
	paths := cliTree(t, root)
	if len(paths) == 0 {
		return nil
	}
	entries := make(map[string]cliFilesystemEntry, len(paths))
	for _, rel := range paths {
		path := root
		if rel != "." {
			path = filepath.Join(root, rel)
		}
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatalf("lstat %s: %v", path, err)
		}
		entry := cliFilesystemEntry{mode: info.Mode(), size: info.Size(), modified: info.ModTime().UnixNano()}
		if info.Mode().IsRegular() {
			entry.data, err = os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
		} else if info.Mode()&os.ModeSymlink != 0 {
			entry.linkTarget, err = os.Readlink(path)
			if err != nil {
				t.Fatalf("read link %s: %v", path, err)
			}
		}
		entries[rel] = entry
	}
	return entries
}

func assertCliFilesystemSnapshot(t *testing.T, phase, root string, before map[string]cliFilesystemEntry) {
	t.Helper()
	if !reflect.DeepEqual(before, cliFilesystemSnapshot(t, root)) {
		t.Fatalf("%s: filesystem snapshot under %s changed", phase, root)
	}
}

// spec: hook-native-location-tolerance/satisfaction-checks-leave-all-evidence-unchanged
func TestSyncCorruptSatisfactionRefusesWithoutMutation(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	for _, d := range cliNativeDocs() {
		t.Run(fmt.Sprintf("%s_machine=%v", d.target, d.machineScope), func(t *testing.T) {
			_, _, nativeRoot, nativePath, legacyPath, lockPath, configPath, fps := cliSatisfactionFixture(t, d)
			statePath := cliSeedHookSatisfaction(t, nativeRoot, d, d.doc, fps, cliSatisfactionCorrupt)
			seedCliOwnershipLock(t, nativeRoot)
			sharedFile := d.target == "windsurf" && d.machineScope
			var legacyBefore []byte
			var legacyInfo os.FileInfo
			var legacyTree []string
			if !sharedFile {
				writeFile(t, legacyPath, cliTwinAndSiblingDoc(d))
				legacyBefore, legacyInfo = statSnapshot(t, legacyPath)
				legacyTree = cliTree(t, filepath.Dir(legacyPath))
			}
			nativeBefore, nativeInfo := statSnapshot(t, nativePath)
			stateBefore, stateInfo := statSnapshot(t, statePath)
			lockBefore, lockInfo := statSnapshot(t, lockPath)
			configBefore, configInfo := statSnapshot(t, configPath)
			stateRoot := os.Getenv("XDG_STATE_HOME")
			stateTree := cliTree(t, stateRoot)
			nativeTree := cliTree(t, nativeRoot)

			for _, args := range [][]string{{"sync"}, {"sync", "--locked"}, {"sync", "--check"}} {
				label := strings.Join(args, " ")
				out, err := executeCommand(args...)
				t.Logf("%s output:\n%s", label, out)
				if err == nil {
					t.Fatalf("%s succeeded on corrupt satisfaction evidence:\n%s", label, out)
				}
				combined := out + err.Error()
				if !strings.Contains(combined, "hook.native-tolerance-refused") && !strings.Contains(combined, "ownership.state-corrupt") {
					t.Fatalf("%s: refusal missing a stable code:\n%s\n%v", label, out, err)
				}
				if strings.Contains(combined, cliSatisfactionSentinel) {
					t.Fatalf("%s: refusal leaked the rejected value:\n%s", label, combined)
				}
				assertStatUnchanged(t, label+" native", nativePath, nativeBefore, nativeInfo)
				assertStatUnchanged(t, label+" state", statePath, stateBefore, stateInfo)
				assertStatUnchanged(t, label+" lock", lockPath, lockBefore, lockInfo)
				assertStatUnchanged(t, label+" config", configPath, configBefore, configInfo)
				assertCliTreeUnchanged(t, label+" state root", stateRoot, stateTree)
				assertCliTreeUnchanged(t, label+" native root", nativeRoot, nativeTree)
				if !sharedFile {
					assertStatUnchanged(t, label+" legacy", legacyPath, legacyBefore, legacyInfo)
					assertCliTreeUnchanged(t, label+" legacy dir", filepath.Dir(legacyPath), legacyTree)
				}
			}
		})
	}
}
