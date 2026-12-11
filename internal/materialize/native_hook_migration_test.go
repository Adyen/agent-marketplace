package materialize

import (
	"bytes"
	"context"
	"fmt"
	"github.com/Adyen/agent-marketplace/internal/cache"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func nativeHookLegacyEntry(target hcc.Target, event, matcher, command string, marked bool) string {
	marker := ""
	if marked {
		marker = `,"_managed_by":"agent-marketplace"`
	}
	switch target {
	case hcc.TargetFactory:
		return fmt.Sprintf(`{ "matcher" : %q , "hooks" : [ { "type" : "command" , "command" : %q } ] , "userExtra" : "keep"%s }`, matcher, command, marker)
	case hcc.TargetClaude:
		return fmt.Sprintf(`{ "type" : "command" , "command" : %q , "matcher" : %q , "userExtra" : "keep"%s }`, command, matcher, marker)
	case hcc.TargetCursor:
		return fmt.Sprintf(`{ "event" : %q , "command" : %q , "matcher" : %q , "type" : "command" , "userExtra" : "keep"%s }`, event, command, matcher, marker)
	case hcc.TargetWindsurf:
		return fmt.Sprintf(`{ "command" : %q , "userExtra" : "keep"%s }`, command, marker)
	default:
		panic("unsupported legacy hook fixture target")
	}
}

func nativeHookLegacyDocument(target hcc.Target, container, event, matcher, command string, includeHandwritten, includeUnrelated bool) ([]byte, string) {
	managed := nativeHookLegacyEntry(target, event, matcher, command, true)
	handwritten := nativeHookLegacyEntry(target, event, matcher, "echo handwritten", false)
	items := managed
	if includeHandwritten {
		items += ",\n      " + handwritten
	}
	eventArray := fmt.Sprintf("%q : [\n      %s\n    ]", event, items)
	member := eventArray
	if container != "" {
		member = fmt.Sprintf("%q : {\n    %s\n  }", container, eventArray)
	}
	fields := make([]string, 0, 2)
	if includeUnrelated {
		fields = append(fields, `"unrelated" : { "keep" : true }`)
	}
	fields = append(fields, member)
	return []byte("{\n  // keep legacy root formatting\n  " + strings.Join(fields, ",\n  ") + "\n}\n"), handwritten
}

func assertNativeHookMigrationBackup(t *testing.T, root, legacyPath string, original []byte) {
	t.Helper()
	canonicalDir, err := filepath.EvalSymlinks(filepath.Dir(legacyPath))
	if err != nil {
		t.Fatalf("canonical legacy directory: %v", err)
	}
	canonicalPath := filepath.Join(canonicalDir, filepath.Base(legacyPath))
	rel, err := filepath.Rel(root, canonicalPath)
	if err != nil {
		t.Fatalf("legacy backup relative path: %v", err)
	}
	store, err := ownership.Open(root)
	if err != nil {
		t.Fatalf("open ownership store: %v", err)
	}
	backups, err := os.ReadDir(store.SafetyBackupDir(filepath.ToSlash(rel)))
	if err != nil || len(backups) == 0 {
		t.Fatalf("missing legacy safety backup: %v", err)
	}
	for _, backup := range backups {
		info, err := backup.Info()
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(store.SafetyBackupDir(filepath.ToSlash(rel)), backup.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() == 0o600 && bytes.Equal(data, original) {
			return
		}
	}
	t.Fatal("no private safety backup preserved the original legacy bytes")
}

// spec: hook-resources/owned-windsurf-entries-move-to-the-devin-desktop-workspace-file
func TestDevinCleanupPreservesWindsurfNativeHookFile(t *testing.T) {
	repo, home := devinEnv(t)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	hook := ir.NewHookWithMatcherOptions("devin-managed", "PreToolUse", "Execute", "echo devin-managed", "command", nil, ir.SourceRef{}, ir.WithHookSource("factory"))
	resolved := ingestedHookFixture(t, config.RepoCommitted, hcc.TargetDevin, "devin-managed", hook, nil)
	if report, err := Run(context.Background(), repo, []resolver.ResolvedArtifact{resolved}); err != nil || report == nil || hasErrorDiagnostics(report.Diags) {
		t.Fatalf("seed Devin hook: %v / %v", err, report)
	}
	windsurfPath := filepath.Join(repo, ".devin", "hooks.json")
	windsurfBytes := []byte(`{"hooks":{"pre_run_command":[{"command":"echo preserved-windsurf"}]}}` + "\n")
	additiveSafetyWrite(t, windsurfPath, string(windsurfBytes))
	if err := os.Chmod(windsurfPath, 0o640); err != nil {
		t.Fatal(err)
	}
	before, mode, mtime := fileSnapshot(t, windsurfPath)
	if report, err := Run(context.Background(), repo, nil); err != nil || report == nil || hasErrorDiagnostics(report.Diags) {
		t.Fatalf("Devin cleanup: %v / %v", err, report)
	}
	assertFileUnchanged(t, windsurfPath, before, mode, mtime)
	nativePath := filepath.Join(repo, ".devin", "hooks.v1.json")
	if data, err := os.ReadFile(nativePath); err == nil && bytes.Contains(data, []byte("echo devin-managed")) {
		t.Fatalf("Devin cleanup retained its deselected hook: %s", data)
	}
}

type nativeHookLegacyCacheFixture struct {
	repoRoot, nativeRoot, nativePath, legacyPath string
	supportLink, cacheTarget, manifestPath       string
	hookV2                                       resolver.ResolvedArtifact
	handwritten                                  string
	manifestBytes                                []byte
}

type nativeHookSymlinkSnapshot struct {
	bytes      []byte
	target     string
	linkInfo   os.FileInfo
	targetInfo os.FileInfo
}

func seedNativeHookLegacyCacheFixture(t *testing.T) nativeHookLegacyCacheFixture {
	t.Helper()
	repoRoot, _, _ := nativeHookJSONTestEnvironment(t)
	hookV1 := additiveSafetyProvider(t, hcc.TargetFactory, false, "echo native-v1", "")
	report, err := Run(context.Background(), repoRoot, []resolver.ResolvedArtifact{hookV1})
	if err != nil || report == nil || hasErrorDiagnostics(report.Diags) {
		t.Fatalf("seed Native Hook Run: %v / %v", err, report)
	}
	destination, file, err := nativeHookJSONLayout(outputKey{target: hcc.TargetFactory}, repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	legacyPath := legacyHookFileFor(hcc.TargetFactory, false, repoRoot, "")
	legacy, handwritten := nativeHookLegacyDocument(hcc.TargetFactory, "", "PreToolUse", "Execute", "echo native-v1", true, true)
	additiveSafetyWrite(t, legacyPath, string(legacy))
	if err := os.Chmod(legacyPath, 0o640); err != nil {
		t.Fatal(err)
	}
	cacheTarget := filepath.Join(cache.CacheDir(), "native-hook-manifest-fixture", "shared.sh")
	if err := os.MkdirAll(filepath.Dir(cacheTarget), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cacheTarget, []byte("cached support bytes\n"), 0o750); err != nil {
		t.Fatal(err)
	}
	supportLink := filepath.Join(destination.Root, "hooks", "shared.sh")
	if err := os.Symlink(cacheTarget, supportLink); err != nil {
		t.Fatal(err)
	}
	linkInfo, err := os.Lstat(supportLink)
	if err != nil {
		t.Fatal(err)
	}
	linkTarget, err := os.Readlink(supportLink)
	if err != nil {
		t.Fatal(err)
	}
	if !nativeHookCacheLinkContained(supportLink, linkTarget) {
		t.Fatal("legacy support fixture is not a contained cache link")
	}
	manifest, err := loadPortableState(repoRoot, false)
	if err != nil {
		t.Fatal(err)
	}
	manifest.add(hcc.TargetFactory, "hooks/shared.sh", nativeHookSymlinkSnapshotDigest(linkInfo.Mode(), linkTarget))
	if err := manifest.save(false); err != nil {
		t.Fatal(err)
	}
	manifestBytes, err := os.ReadFile(manifest.path)
	if err != nil {
		t.Fatal(err)
	}
	return nativeHookLegacyCacheFixture{
		repoRoot: repoRoot, nativeRoot: destination.Root, nativePath: filepath.Join(destination.Root, file.rel),
		legacyPath: legacyPath, supportLink: supportLink, cacheTarget: cacheTarget,
		manifestPath: manifest.path, hookV2: additiveSafetyProvider(t, hcc.TargetFactory, false, "echo native-v2", ""),
		handwritten: handwritten, manifestBytes: manifestBytes,
	}
}

func snapshotNativeHookLegacyCacheLink(t *testing.T, path string) nativeHookSymlinkSnapshot {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	target, err := os.Readlink(path)
	if err != nil {
		t.Fatal(err)
	}
	linkInfo, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	targetInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return nativeHookSymlinkSnapshot{bytes: data, target: target, linkInfo: linkInfo, targetInfo: targetInfo}
}

func assertNativeHookLegacyCacheLinkUnchanged(t *testing.T, path string, before nativeHookSymlinkSnapshot) {
	t.Helper()
	after := snapshotNativeHookLegacyCacheLink(t, path)
	if !bytes.Equal(before.bytes, after.bytes) || before.target != after.target || before.linkInfo.Mode() != after.linkInfo.Mode() || !before.linkInfo.ModTime().Equal(after.linkInfo.ModTime()) || before.targetInfo.Mode() != after.targetInfo.Mode() || !before.targetInfo.ModTime().Equal(after.targetInfo.ModTime()) {
		t.Fatalf("legacy cache link changed: before=%q %q %v %v after=%q %q %v %v", before.bytes, before.target, before.linkInfo, before.targetInfo, after.bytes, after.target, after.linkInfo, after.targetInfo)
	}
}

func assertNativeHookManifestRefusalPreservesFixture(t *testing.T, fixture nativeHookLegacyCacheFixture, manifestUnchanged func()) {
	t.Helper()
	nativeBefore, nativeMode, nativeMtime := fileSnapshot(t, fixture.nativePath)
	legacyBefore, legacyMode, legacyMtime := fileSnapshot(t, fixture.legacyPath)
	supportBefore := snapshotNativeHookLegacyCacheLink(t, fixture.supportLink)
	cacheBefore, cacheMode, cacheMtime := fileSnapshot(t, fixture.cacheTarget)
	store, err := ownership.Open(fixture.nativeRoot)
	if err != nil {
		t.Fatal(err)
	}
	stateBefore, stateMode, stateMtime := fileSnapshot(t, store.StateFile())
	report, err := Run(context.Background(), fixture.repoRoot, []resolver.ResolvedArtifact{fixture.hookV2})
	if err != nil || report == nil || !hasErrorDiagnostics(report.Diags) {
		t.Fatalf("manifest refusal Run: %v / %v", err, report)
	}
	if !diag.HasCode(report.Diags, "materialize.manifest.error") && !diag.HasCode(report.Diags, diag.CodeOwnershipGenerationConflict) {
		t.Fatalf("manifest refusal diagnostics = %v", report.Diags)
	}
	assertFileUnchanged(t, fixture.nativePath, nativeBefore, nativeMode, nativeMtime)
	assertFileUnchanged(t, fixture.legacyPath, legacyBefore, legacyMode, legacyMtime)
	assertNativeHookLegacyCacheLinkUnchanged(t, fixture.supportLink, supportBefore)
	assertFileUnchanged(t, fixture.cacheTarget, cacheBefore, cacheMode, cacheMtime)
	assertFileUnchanged(t, store.StateFile(), stateBefore, stateMode, stateMtime)
	manifestUnchanged()
}

// spec: hook-resources/owned-factory-entries-move-to-the-native-file
// spec: hook-resources/deselected-hooks-remove-their-support-directory
func TestNativeHookSupportManifestFailuresRefuseLegacyMigration(t *testing.T) {
	t.Run("corrupt manifest", func(t *testing.T) {
		fixture := seedNativeHookLegacyCacheFixture(t)
		corrupt := []byte("version: [unfinished\n")
		if err := os.WriteFile(fixture.manifestPath, corrupt, 0o600); err != nil {
			t.Fatal(err)
		}
		manifestBefore, manifestMode, manifestMtime := fileSnapshot(t, fixture.manifestPath)
		assertNativeHookManifestRefusalPreservesFixture(t, fixture, func() {
			assertFileUnchanged(t, fixture.manifestPath, manifestBefore, manifestMode, manifestMtime)
		})
	})

	t.Run("symlink manifest", func(t *testing.T) {
		fixture := seedNativeHookLegacyCacheFixture(t)
		outsidePath := filepath.Join(t.TempDir(), "manifest.yaml")
		if err := os.WriteFile(outsidePath, fixture.manifestBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(fixture.manifestPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outsidePath, fixture.manifestPath); err != nil {
			t.Fatal(err)
		}
		linkText, err := os.Readlink(fixture.manifestPath)
		if err != nil {
			t.Fatal(err)
		}
		outsideBefore, outsideMode, outsideMtime := fileSnapshot(t, outsidePath)
		assertNativeHookManifestRefusalPreservesFixture(t, fixture, func() {
			got, err := os.Readlink(fixture.manifestPath)
			if err != nil || got != linkText {
				t.Fatalf("unsafe manifest link changed: %q / %v", got, err)
			}
			assertFileUnchanged(t, outsidePath, outsideBefore, outsideMode, outsideMtime)
		})
	})

	t.Run("valid manifest migrates cache link", func(t *testing.T) {
		fixture := seedNativeHookLegacyCacheFixture(t)
		report, err := Run(context.Background(), fixture.repoRoot, []resolver.ResolvedArtifact{fixture.hookV2})
		if err != nil || report == nil || hasErrorDiagnostics(report.Diags) {
			t.Fatalf("healthy migration Run: %v / %v", err, report)
		}
		nativeAfter, err := os.ReadFile(fixture.nativePath)
		if err != nil || !bytes.Contains(nativeAfter, []byte("echo native-v2")) || bytes.Contains(nativeAfter, []byte("_managed_by")) {
			t.Fatalf("healthy Native Hook output = %s / %v", nativeAfter, err)
		}
		legacyAfter, err := os.ReadFile(fixture.legacyPath)
		if err != nil || !bytes.Contains(legacyAfter, []byte(fixture.handwritten)) || bytes.Contains(legacyAfter, []byte("_managed_by")) || bytes.Contains(legacyAfter, []byte("echo native-v1")) {
			t.Fatalf("healthy legacy migration = %s / %v", legacyAfter, err)
		}
		if _, err := os.Lstat(fixture.supportLink); !os.IsNotExist(err) {
			t.Fatalf("owned legacy cache link remains: %v", err)
		}
		if _, err := os.Lstat(fixture.manifestPath); !os.IsNotExist(err) {
			t.Fatalf("empty portable manifest remains: %v", err)
		}
		if _, err := os.Stat(fixture.cacheTarget); err != nil {
			t.Fatalf("cache source was removed with its installed link: %v", err)
		}
	})
}

// spec: hook-resources/a-legacy-file-with-only-owned-entries-is-deleted
func TestNativeHookLegacyMigrationDeletesOnlyOwnedFile(t *testing.T) {
	repo, home, codexHome := nativeHookJSONTestEnvironment(t)
	layout := nativeHookJSONCaseByName(t, "claude_repo")
	_, nativeRoot, _, nativePath := nativeHookMetadataTarget(t, layout, repo, home, codexHome)
	legacyPath := legacyHookFileFor(hcc.TargetClaude, false, repo, home)
	legacy, _ := nativeHookLegacyDocument(hcc.TargetClaude, layout.container, layout.event, layout.matcher, "echo migrate", false, false)
	additiveSafetyWrite(t, legacyPath, string(legacy))
	legacyBefore, err := os.ReadFile(legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	provider := additiveSafetyProvider(t, hcc.TargetClaude, false, "echo migrate", "")
	report, err := Run(context.Background(), repo, []resolver.ResolvedArtifact{provider})
	if err != nil || hasErrorDiagnostics(report.Diags) {
		t.Fatalf("Run: %v / %v", err, report)
	}
	if _, err := os.Lstat(legacyPath); !os.IsNotExist(err) {
		t.Fatalf("only-owned legacy aggregate survived: %v", err)
	}
	if got := additiveSafetyCommands(t, nativePath, layout.container, layout.event); !equalStrings(got, []string{"echo migrate"}) {
		t.Fatalf("native commands = %v", got)
	}
	assertNativeHookMigrationBackup(t, nativeRoot, legacyPath, legacyBefore)
}

// spec: hook-resources/malformed-legacy-files-block-migration-without-changes
func TestNativeHookLegacyMalformedBlocksTargetAndPreservesSibling(t *testing.T) {
	repo, home, codexHome := nativeHookJSONTestEnvironment(t)
	layout := nativeHookJSONCaseByName(t, "cursor_repo")
	_, cursorRoot, _, cursorNative := nativeHookMetadataTarget(t, layout, repo, home, codexHome)
	cursorLegacy := legacyHookFileFor(hcc.TargetCursor, false, repo, home)
	additiveSafetyWrite(t, cursorLegacy, "{\n")
	cursorBytes := []byte(`{"version":1,"hooks":{"preToolUse":[{"command":"echo native prior","matcher":"^Shell$","type":"command"}]}}`)
	additiveSafetyWrite(t, cursorNative, string(cursorBytes))
	if err := os.Chmod(cursorNative, 0o640); err != nil {
		t.Fatal(err)
	}
	legacyBefore, legacyMode, legacyMtime := fileSnapshot(t, cursorLegacy)
	nativeBefore, nativeMode, nativeMtime := fileSnapshot(t, cursorNative)
	cursorStore, err := ownership.Open(cursorRoot)
	if err != nil {
		t.Fatal(err)
	}
	assertPathAbsent(t, cursorStore.StateFile())
	cursor := additiveSafetyProvider(t, hcc.TargetCursor, false, "echo cursor", "")
	factory := additiveSafetyProvider(t, hcc.TargetFactory, false, "echo sibling", "")
	report, err := Run(context.Background(), repo, []resolver.ResolvedArtifact{cursor, factory})
	if err != nil {
		t.Fatal(err)
	}
	if !diag.HasCode(report.Diags, diag.CodeMaterializeHookLegacyMalformed) {
		t.Fatalf("missing legacy-malformed diagnostic: %+v", report.Diags)
	}
	blocked := false
	for _, resource := range report.BlockedResources {
		if resource.Target == hcc.TargetCursor && resource.Name == cursor.Name {
			blocked = true
		}
	}
	if !blocked {
		t.Fatalf("malformed Cursor hook was not blocked: %+v", report.BlockedResources)
	}
	assertFileUnchanged(t, cursorLegacy, legacyBefore, legacyMode, legacyMtime)
	assertFileUnchanged(t, cursorNative, nativeBefore, nativeMode, nativeMtime)
	assertPathAbsent(t, cursorStore.StateFile())
	factoryNative := filepath.Join(repo, ".factory", "hooks.json")
	if got := additiveSafetyCommands(t, factoryNative, "", "PreToolUse"); !equalStrings(got, []string{"echo sibling"}) {
		t.Fatalf("independent Factory native commands = %v", got)
	}
	assertPathAbsent(t, legacyHookFileFor(hcc.TargetFactory, false, repo, home))
}

// spec: hook-resources/check-reports-a-pending-migration
func TestNativeHookLegacyMigrationDryRunReportsPendingWithoutWrites(t *testing.T) {
	repo, home, codexHome := nativeHookJSONTestEnvironment(t)
	layout := nativeHookJSONCaseByName(t, "factory_repo")
	_, _, _, nativePath := nativeHookMetadataTarget(t, layout, repo, home, codexHome)
	legacyPath := legacyHookFileFor(hcc.TargetFactory, false, repo, home)
	legacy, _ := nativeHookLegacyDocument(hcc.TargetFactory, layout.container, layout.event, layout.matcher, "echo pending", true, true)
	additiveSafetyWrite(t, legacyPath, string(legacy))
	legacyBefore, legacyMode, legacyMtime := fileSnapshot(t, legacyPath)
	repoBefore := satisfactionPathTree(t, repo)
	stateBefore := satisfactionPathTree(t, filepath.Join(home, "state"))
	cacheBefore := satisfactionPathTree(t, filepath.Join(home, "cache"))
	provider := additiveSafetyProvider(t, hcc.TargetFactory, false, "echo pending", "")
	report, err := Run(context.Background(), repo, []resolver.ResolvedArtifact{provider}, WithDryRun())
	if err != nil {
		t.Fatalf("dry Run: %v", err)
	}
	if report.InSync() || report.TotalWritten()+report.TotalRemoved() == 0 {
		t.Fatalf("dry run did not report pending migration: %+v", report)
	}
	assertFileUnchanged(t, legacyPath, legacyBefore, legacyMode, legacyMtime)
	assertPathAbsent(t, nativePath)
	if !equalStrings(repoBefore, satisfactionPathTree(t, repo)) || !equalStrings(stateBefore, satisfactionPathTree(t, filepath.Join(home, "state"))) || !equalStrings(cacheBefore, satisfactionPathTree(t, filepath.Join(home, "cache"))) {
		t.Fatal("dry migration created filesystem, state, backup, cache, or temporary residue")
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
