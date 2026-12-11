package materialize

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// bundleRootHookFiles renders a Claude-layout hook definition plus one
// support script; command chooses the plugin-root reference form.
func bundleRootHookFiles(command string, extra map[string]string) map[string]string {
	files := map[string]string{
		"hooks/hooks.json":       `{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":` + jsonString(command) + `}]}]}`,
		"hooks/scripts/check.sh": "#!/bin/sh\necho bundle support\n",
	}
	for rel, body := range extra {
		files[rel] = body
	}
	return files
}

func jsonString(s string) string {
	data, _ := json.Marshal(s)
	return string(data)
}

func hookSupportGlob(t *testing.T, root string, parts ...string) []string {
	t.Helper()
	elements := append([]string{root}, parts...)
	matches, err := filepath.Glob(filepath.Join(elements...))
	if err != nil {
		t.Fatal(err)
	}
	return matches
}

// spec: hook-resources/git-and-mirror-delivery-produce-the-same-support-layout
func TestHookBundleRootGitAndMirrorProduceSameSupportLayout(t *testing.T) {
	body := "#!/bin/sh\necho flat sibling\n"
	command := "${CLAUDE_PLUGIN_ROOT}/hooks/check.sh"
	files := map[string]string{
		"hooks/hooks.json": `{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":` + jsonString(command) + `}]}]}`,
		"hooks/check.sh":   body,
	}
	gitProvider := nativeSupportSource(t, "claude", "hooks/hooks.json", files)
	hook, ok := gitProvider.Resource.(*ir.Hook)
	if !ok {
		t.Fatal("provider resource is not a hook")
	}
	clone := *hook
	clone.SupportFiles = map[string]string{
		"hooks/check.sh": artifact.SupportFileDigest(artifact.SupportFile{Data: []byte(body), Executable: true}),
	}
	mirror := resolver.ResolvedArtifact{
		Entry:                   gitProvider.Entry,
		RegistryURL:             "https://example.invalid/registry.git",
		Ref:                     "main",
		Source:                  config.RepoCommitted,
		IsMarketplace:           true,
		MarketplaceAcquisition:  config.MarketplaceAcquisitionMirror,
		MarketplaceInstanceID:   "mp",
		MarketplaceRegistryID:   "registry",
		MarketplaceResourceName: "PreToolUse-command",
		InstalledName:           "PreToolUse-command",
		MarketplaceDigest:       "sha256:" + strings.Repeat("a", 64),
		MarketplaceHookSupport:  []artifact.Artifact{{Path: "hooks/check.sh", Bytes: []byte(body), Mode: 0o755}},
		Harnesses:               []hcc.Target{hcc.TargetFactory},
	}
	mirrorEntry := mirror.Entry
	mirrorEntry.Resource = &clone
	mirror.Entry = mirrorEntry

	modes := config.MaterializationModes{Project: config.MaterializationModeFile, Machine: config.MaterializationModeFile}
	loc := nativeSupportLocationFor(t, hcc.TargetFactory)
	var commands []string
	var layouts []string
	for _, provider := range []resolver.ResolvedArtifact{gitProvider, mirror} {
		repo, home := additiveSafetyEnv(t)
		resolved := []resolver.ResolvedArtifact{provider}
		if !provider.IsMarketplace {
			resolved = nativeSupportResolve(t, hcc.TargetFactory, false, resolved)
		}
		report, err := Run(context.Background(), repo, resolved, WithMaterializationModes(modes))
		if err != nil || report == nil || hasErrorDiagnostics(report.Diags) {
			t.Fatalf("run: %v / %v", err, report)
		}
		got := nativeSupportCommands(t, loc, filepath.Join(repo, ".factory", "hooks.json"), 1)
		commands = append(commands, got[0])
		installed, _ := loc.installedRef(t, got[0], repo, home, false)
		data, err := os.ReadFile(installed)
		if err != nil {
			t.Fatalf("commanded support file %q is not installed: %v", installed, err)
		}
		if string(data) != body {
			t.Fatalf("commanded support file %q = %q, want shipped sibling %q", installed, data, body)
		}
		rel, err := filepath.Rel(filepath.Join(repo, ".factory", "hook-support"), installed)
		if err != nil {
			t.Fatal(err)
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if len(parts) != 4 || parts[2] != "hooks" || parts[3] != "check.sh" {
			t.Fatalf("installed support rel = %q, want <source>/<hook>/hooks/check.sh", rel)
		}
		layouts = append(layouts, strings.Join(parts[2:], "/"))
	}
	if layouts[0] != layouts[1] {
		t.Fatalf("git layout %q != mirror layout %q", layouts[0], layouts[1])
	}
	gitParts := strings.Split(commands[0], "/")
	mirrorParts := strings.Split(commands[1], "/")
	if len(gitParts) != len(mirrorParts) {
		t.Fatalf("git command %q vs mirror command %q differ in shape", commands[0], commands[1])
	}
	for i := range gitParts {
		if i == len(gitParts)-4 {
			continue // source key
		}
		if gitParts[i] != mirrorParts[i] {
			t.Fatalf("git command %q vs mirror command %q differ beyond the source key", commands[0], commands[1])
		}
	}
}

// regressSupportLayout simulates support installed by an earlier sync: it
// moves newFile back to the folder-relative oldFile and repoints the portable
// manifest entry.
func regressSupportLayout(t *testing.T, repo, factoryRoot, supportDir, newFile, oldFile string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(oldFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(newFile, oldFile); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(supportDir, "hooks")); err != nil {
		t.Fatal(err)
	}
	manifest, err := loadPortableState(repo, false)
	if err != nil {
		t.Fatal(err)
	}
	rel := func(p string) string {
		r, err := filepath.Rel(factoryRoot, p)
		if err != nil {
			t.Fatal(err)
		}
		return filepath.ToSlash(r)
	}
	entry, ok := manifest.entry(hcc.TargetFactory, rel(newFile))
	if !ok {
		t.Fatalf("seed manifest lacks %q", rel(newFile))
	}
	manifest.add(hcc.TargetFactory, rel(oldFile), entry.Digest)
	manifest.remove(hcc.TargetFactory, rel(newFile))
	if err := manifest.save(false); err != nil {
		t.Fatal(err)
	}
}

// spec: hook-resources/folder-relative-support-from-an-earlier-sync-moves-in-one-sync
func TestHookBundleRootInterruptedSupportMoveRecovers(t *testing.T) {
	repo, _ := additiveSafetyEnv(t)
	provider := nativeSupportSource(t, "claude", "hooks/hooks.json", bundleRootHookFiles("${CLAUDE_PLUGIN_ROOT}/hooks/scripts/check.sh", nil))
	resolved := nativeSupportResolve(t, hcc.TargetFactory, false, []resolver.ResolvedArtifact{provider})
	modes := config.MaterializationModes{Project: config.MaterializationModeFile, Machine: config.MaterializationModeFile}
	report, err := Run(context.Background(), repo, resolved, WithMaterializationModes(modes))
	if err != nil || report == nil || hasErrorDiagnostics(report.Diags) {
		t.Fatalf("seed run: %v / %v", err, report)
	}
	factoryRoot := filepath.Join(repo, ".factory")
	supportDirs := hookSupportGlob(t, factoryRoot, "hook-support", "*", "*")
	if len(supportDirs) != 1 {
		t.Fatalf("support dirs = %v", supportDirs)
	}
	supportDir := supportDirs[0]
	newFile := filepath.Join(supportDir, "hooks", "scripts", "check.sh")
	oldFile := filepath.Join(supportDir, "scripts", "check.sh")
	regressSupportLayout(t, repo, factoryRoot, supportDir, newFile, oldFile)

	stateDir, err := dependencytxn.StateDir()
	if err != nil {
		t.Fatal(err)
	}
	interrupted := errors.New("interrupted support move")
	var faultCalled bool
	fault := func(point dependencytxn.FaultPoint) error {
		if point.Stage != dependencytxn.FaultAfterJournal {
			return nil
		}
		faultCalled = true
		return interrupted
	}
	report, err = Run(context.Background(), repo, resolved, WithMaterializationModes(modes), withNativeHookSupportCommitFault(fault))
	if err == nil && (report == nil || !hasErrorDiagnostics(report.Diags)) {
		t.Fatalf("interrupted move = %v / %v, want failure", err, report)
	}
	if !faultCalled {
		t.Fatal("dependency transaction fault point was not reached by the support move")
	}
	readOnly, err := Run(context.Background(), repo, resolved, WithMaterializationModes(modes), WithDryRun())
	if err == nil && (readOnly == nil || !hasErrorDiagnostics(readOnly.Diags)) {
		t.Fatalf("read-only run during pending move = %v / %v, want refusal", err, readOnly)
	}
	if _, err := os.Lstat(oldFile); err != nil {
		t.Fatalf("interrupted move lost %s: %v", oldFile, err)
	}
	report, err = Run(context.Background(), repo, resolved, WithMaterializationModes(modes))
	if err != nil || report == nil || hasErrorDiagnostics(report.Diags) {
		t.Fatalf("recovering move run: %v / %v", err, report)
	}
	if err := dependencytxn.CheckPending(stateDir); err != nil {
		t.Fatalf("recovered move still pending: %v", err)
	}
	if _, err := os.Lstat(oldFile); !os.IsNotExist(err) {
		t.Fatalf("folder-relative support %s survived recovery", oldFile)
	}
	if _, err := os.Stat(newFile); err != nil {
		t.Fatalf("bundle-relative support missing after recovery: %v", err)
	}
	var staging []string
	supportRoot := filepath.Join(repo, ".factory", "hook-support")
	if err := filepath.WalkDir(supportRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return walkErr
		}
		if strings.HasPrefix(d.Name(), ".dependencytxn-") && strings.HasSuffix(d.Name(), ".tmp") {
			staging = append(staging, p)
		}
		return nil
	}); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(staging) != 0 {
		t.Fatalf("staging residue after recovery: %v", staging)
	}
}
