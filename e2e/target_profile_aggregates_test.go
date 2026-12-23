package e2e_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/gitidentity"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
)

// spec: target-profile-aggregates/fragment-only-package-imports-and-materializes-without-placed-files
// spec: target-profile-aggregates/unowned-same-key-entry-survives-even-when-bytes-match
// spec: target-profile-aggregates/edited-or-deleted-cede-entry-is-preserved-and-not-re-added-on-later-sync
// spec: target-profile-aggregates/re-adding-a-ceded-entry-requires-package-removal-and-reinstall
// spec: target-profile-aggregates/drifted-or-deleted-restore-entry-is-restored-on-sync
// spec: target-profile-aggregates/cross-package-key-conflict-refuses-both-packages-independent-of-order
// spec: herdr-app-target/herdr-icons-and-shortcuts-merge-without-disturbing-unkeyed-program-lists
// spec: herdr-app-target/first-herdr-keys-json-mutation-emits-a-one-time-host-behavior-warning
// spec: backup-recovery/interrupted-aggregate-publication-recovers-cleanly-without-read-only-replay
// spec: resource-removal/package-removal-prunes-unchanged-entries-and-clears-ceded-tombstones
func TestTargetProfileAggregatePublicGate(t *testing.T) {
	env := newEnv(t)
	env.InitGitRepo()
	profileBytes, _, err := targetprofile.BuiltinProfile("herdr-app")
	if err != nil {
		t.Fatal(err)
	}
	profilePath := "-herdr-app.yaml"
	packages := map[string]string{
		"resources/herdr-app/mod/sample/agent-marketplace.yaml":          `{adapter_id: herdr-app, kind: herdr-app/mod, name: sample, files: [{source_path: guide.md, destination_path: mods/sample/guide.md}], fragments: [{aggregate: keys, source_path: keys.json}]}`,
		"resources/herdr-app/mod/sample/payload/guide.md":                "shared mod package\n",
		"resources/herdr-app/mod/sample/payload/keys.json":               `{"mod:sample":{"mod-key":{"key":"alt+m"}}}`,
		"resources/herdr-app/icons/sample/agent-marketplace.yaml":        `{adapter_id: herdr-app, kind: herdr-app/icons, name: sample, files: [{source_path: icon.svg, destination_path: icons/sample.svg}], fragments: [{aggregate: programs, source_path: programs.json}]}`,
		"resources/herdr-app/icons/sample/payload/icon.svg":              "<svg/>\n",
		"resources/herdr-app/icons/sample/payload/programs.json":         `{"programs":{"sample-icon":{"icon":"icons/sample.svg"}}}`,
		"resources/herdr-app/shortcuts/quick/agent-marketplace.yaml":     `{adapter_id: herdr-app, kind: herdr-app/shortcuts, name: quick, fragments: [{aggregate: keys, source_path: keys.json}]}`,
		"resources/herdr-app/shortcuts/quick/payload/keys.json":          `{"global":{"shortcut":{"key":"alt+s"}}}`,
		"resources/herdr-app/shortcuts/collision/agent-marketplace.yaml": `{adapter_id: herdr-app, kind: herdr-app/shortcuts, name: collision, fragments: [{aggregate: keys, source_path: keys.json}]}`,
		"resources/herdr-app/shortcuts/collision/payload/keys.json":      `{"global":{"user":{"key":"alt+u"}}}`,
		"resources/herdr-app/shortcuts/extra/agent-marketplace.yaml":     `{adapter_id: herdr-app, kind: herdr-app/shortcuts, name: extra, fragments: [{aggregate: keys, source_path: keys.json}]}`,
		"resources/herdr-app/shortcuts/extra/payload/keys.json":          `{"global":{"extra":{"key":"alt+e"}}}`,
		"resources/herdr-app/shortcuts/cross-a/agent-marketplace.yaml":   `{adapter_id: herdr-app, kind: herdr-app/shortcuts, name: cross-a, fragments: [{aggregate: keys, source_path: keys.json}]}`,
		"resources/herdr-app/shortcuts/cross-a/payload/keys.json":        `{"global":{"cross":{"key":"alt+a"}}}`,
		"resources/herdr-app/shortcuts/cross-b/agent-marketplace.yaml":   `{adapter_id: herdr-app, kind: herdr-app/shortcuts, name: cross-b, fragments: [{aggregate: keys, source_path: keys.json}]}`,
		"resources/herdr-app/shortcuts/cross-b/payload/keys.json":        `{"global":{"cross":{"key":"alt+b"}}}`,
	}
	repoFiles := map[string]string{profilePath: strings.TrimSuffix(string(profileBytes), "\n")}
	for path, content := range packages {
		repoFiles[path] = content
	}
	repoFiles["skills/aggregate-fixture/SKILL.md"] = "---\nname: aggregate-fixture\ndescription: E2E profile aggregate fixture\n---\n"
	env.CreateBareRepo("aggregate-e2e", repoFiles)
	gitServer := newGitHTTPServer(t, env.repos)
	defer gitServer.Close()
	origin := gitServer.URL + "/aggregate-e2e.git"
	canonicalOrigin, err := gitidentity.CanonicalV1(origin)
	if err != nil {
		t.Fatal(err)
	}
	profileHash := sha256.Sum256(profileBytes)
	profileRevision := "sha256:" + hex.EncodeToString(profileHash[:])
	profileSourceID := "git:" + url.QueryEscape(canonicalOrigin) + "@main#" + url.QueryEscape(profilePath)

	marketplaceConfig := writeMarketplaceConfig(t, t.TempDir(), "aggregate-e2e", "aggregate-source", "aggregate-source-id", origin)
	configFile, err := os.OpenFile(marketplaceConfig, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	var assessmentProfiles strings.Builder
	assessmentProfiles.WriteString("\nhost_resource_assessment_adapters:\n")
	for _, coordinate := range [][2]string{
		{"herdr-app/mod", "sample"},
		{"herdr-app/icons", "sample"},
		{"herdr-app/shortcuts", "quick"},
		{"herdr-app/shortcuts", "collision"},
		{"herdr-app/shortcuts", "extra"},
		{"herdr-app/shortcuts", "cross-a"},
		{"herdr-app/shortcuts", "cross-b"},
	} {
		fmt.Fprintf(&assessmentProfiles, `  - registry_id: aggregate-source-id
    kind: %s
    name: %s
    adapter_identity:
      adapter_id: herdr-app
      source_id: %q
      revision_digest: %q
`, coordinate[0], coordinate[1], profileSourceID, profileRevision)
	}
	_, writeErr := io.WriteString(configFile, assessmentProfiles.String())
	closeErr := configFile.Close()
	if writeErr != nil {
		t.Fatal(writeErr)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	reindex := env.RunAM("serve", "reindex", "--config", marketplaceConfig)
	if reindex.ExitCode != 0 {
		t.Fatalf("Marketplace reindex failed (exit %d):\n%s", reindex.ExitCode, reindex.Combined)
	}
	marketplaceConfigValue, meta, blobs := openPublicGateStores(t, marketplaceConfig)
	t.Cleanup(func() { _ = meta.Close() })
	marketplace := httptest.NewServer(mpapi.NewServer(marketplaceConfigValue, meta, blobs).PublicHandler())
	defer marketplace.Close()

	digests := make(map[string]string)
	for _, coordinate := range [][2]string{
		{"herdr-app/mod", "sample"},
		{"herdr-app/icons", "sample"},
		{"herdr-app/shortcuts", "quick"},
		{"herdr-app/shortcuts", "collision"},
		{"herdr-app/shortcuts", "extra"},
		{"herdr-app/shortcuts", "cross-a"},
		{"herdr-app/shortcuts", "cross-b"},
	} {
		digests[coordinate[0]+"/"+coordinate[1]] = aggregatePublicPackageDigest(t, marketplace.URL, coordinate[0], coordinate[1])
	}
	writeConsumer := func() {
		var includes strings.Builder
		fmt.Fprintf(&includes, "      - aggregate-source/adapter/herdr-app: {revision: %q}\n", profileRevision)
		fmt.Fprintf(&includes, "      - aggregate-source/herdr-app.mod/sample: {revision: %q}\n", digests["herdr-app/mod/sample"])
		fmt.Fprintf(&includes, "      - aggregate-source/herdr-app.icons/sample: {revision: %q}\n", digests["herdr-app/icons/sample"])
		for _, name := range []string{"quick", "collision", "extra", "cross-a", "cross-b"} {
			fmt.Fprintf(&includes, "      - aggregate-source/herdr-app.shortcuts/%s: {revision: %q}\n",
				name, digests["herdr-app/shortcuts/"+name])
		}
		env.WriteFile("/root/.agents/config.yaml", fmt.Sprintf(`apiVersion: agent-marketplace/v4
targets: [factory]
sources:
  aggregate-source: {marketplace: %q}
resources:
  aggregate-source:
    include:
%s`, marketplace.URL, includes.String()))
	}
	writeConsumer()
	initialSync := env.RunAM("sync")
	if initialSync.ExitCode != 0 {
		t.Fatalf("initial v4 sync failed: %d\n%s", initialSync.ExitCode, initialSync.Combined)
	}

	canonicalHome, err := filepath.EvalSymlinks(env.home)
	if err != nil {
		t.Fatal(err)
	}
	targetRoot := filepath.Join(canonicalHome, ".config", "herdr-app")
	if err := os.MkdirAll(targetRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	keysPath := filepath.Join(targetRoot, "keys.json")
	programsPath := filepath.Join(targetRoot, "programs.json")
	if err := os.WriteFile(keysPath, []byte(`{"global":{"user":{"key":"alt+u"}}}`), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(programsPath, []byte(`{"shells":[{"name":"user-shell"}],"interpreters":[{"name":"user-interpreter"}],"programs":{"user-icon":{"icon":"user.svg"}}}`), 0o640); err != nil {
		t.Fatal(err)
	}
	binDir := t.TempDir()
	executable := filepath.Join(binDir, "herdr-app")
	if err := os.WriteFile(executable, []byte("#!/bin/sh\nif [ \"$1\" = --version ]; then echo 1.0.0; exit 0; fi\nif [ \"$1\" = check ]; then exit 0; fi\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	commandEnv := map[string]string{
		"HERDR_APP_HOME": targetRoot,
		"PATH":           strings.Join([]string{binDir, env.path}, string(os.PathListSeparator)),
	}
	approval := runTargetPlaceConfirmation(t, env, commandEnv, "adapter", "trust", "herdr-app", "--json")
	var approvalResult struct {
		Status  string `json:"status"`
		Binding struct {
			InstallationID string `json:"installation_id"`
		} `json:"binding"`
	}
	if err := json.Unmarshal(approval, &approvalResult); err != nil ||
		approvalResult.Status != "trusted" || len(approvalResult.Binding.InstallationID) != 64 {
		t.Fatalf("target approval = %s, %v", approval, err)
	}
	enable := env.RunAMWithEnv(commandEnv, "adapter", "enable", "herdr-app")
	if enable.ExitCode != 0 {
		t.Fatalf("enable Herdr profile failed:\n%s", enable.Combined)
	}
	initial := env.RunAMWithEnv(commandEnv, "sync")
	if initial.ExitCode != 0 {
		t.Fatalf("aggregate sync failed (exit %d):\n%s", initial.ExitCode, initial.Combined)
	}
	if !strings.Contains(initial.Combined, "target.place.herdr-keys-merge-warning") ||
		!strings.Contains(initial.Combined, "Herdr App treats a modified keys.json as user-owned and will not add new default shortcuts on upgrade") ||
		!strings.Contains(initial.Combined, "target.place.aggregate-conflict") {
		t.Errorf("aggregate sync omitted expected warning:\n%s", initial.Combined)
	}
	keys, err := aggregateJSONObject(t, keysPath)
	if err != nil || nestedString(keys, "global", "user", "key") != "alt+u" ||
		nestedString(keys, "global", "shortcut", "key") != "alt+s" ||
		nestedString(keys, "mod:sample", "mod-key", "key") != "alt+m" {
		t.Fatalf("merged keys.json = %#v, %v", keys, err)
	}
	if _, exists := keys["global"].(map[string]any)["cross"]; exists {
		t.Fatal("refused aggregate key global.cross was written")
	}
	programs, err := aggregateJSONObject(t, programsPath)
	if err != nil || nestedString(programs, "shells", "0", "name") != "user-shell" ||
		nestedString(programs, "interpreters", "0", "name") != "user-interpreter" ||
		nestedString(programs, "programs", "user-icon", "icon") != "user.svg" ||
		nestedString(programs, "programs", "sample-icon", "icon") != "icons/sample.svg" {
		t.Fatalf("merged programs.json = %#v, %v", programs, err)
	}
	if _, err := os.Stat(filepath.Join(targetRoot, "mods", "sample", "guide.md")); err != nil {
		t.Fatalf("mapped mod file was not placed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(targetRoot, "icons", "sample.svg")); err != nil {
		t.Fatalf("mapped icon file was not placed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(targetRoot, "mods", "quick")); !os.IsNotExist(err) {
		t.Fatalf("fragment-only shortcut created a placed path: %v", err)
	}
	assertAggregateState(t, targetRoot, filepath.Join(canonicalHome, ".local", "state", "agent-marketplace"),
		func(projection ownership.PlaceProjection) bool {
			extra, quick := false, false
			for _, entry := range projection.ProfileEntries {
				extra = extra || entry.Entry.Key == "extra"
				if entry.Entry.Key == "user" || entry.Entry.Key == "cross" {
					return false
				}
			}
			for _, pkg := range projection.Packages {
				switch pkg.Name {
				case "quick":
					quick = true
				case "collision", "cross-a", "cross-b":
					return false
				}
			}
			return extra && quick
		}, "whole-set aggregate conflict")
	secondSync := env.RunAMWithEnv(commandEnv, "sync")
	if secondSync.ExitCode != 0 || strings.Contains(secondSync.Combined, "target.place.herdr-keys-merge-warning") {
		t.Fatalf("repeat sync warning/exit = %d:\n%s", secondSync.ExitCode, secondSync.Combined)
	}
	stateRoot := filepath.Join(canonicalHome, ".local", "state", "agent-marketplace")
	stateStore, err := ownership.Open(targetRoot, ownership.WithStateRoot(stateRoot))
	if err != nil {
		t.Fatal(err)
	}
	checkStateBefore, err := os.ReadFile(stateStore.StateFile())
	if err != nil {
		t.Fatal(err)
	}
	checkKeysBefore, err := os.ReadFile(keysPath)
	if err != nil {
		t.Fatal(err)
	}
	aggregateCheck := env.RunAMWithEnv(commandEnv, "sync", "--check")
	if aggregateCheck.ExitCode == 0 || !strings.Contains(aggregateCheck.Combined, "herdr-app") {
		t.Fatalf("sync --check accepted collision-only aggregate drift: exit %d\n%s",
			aggregateCheck.ExitCode, aggregateCheck.Combined)
	}
	checkStateAfter, stateErr := os.ReadFile(stateStore.StateFile())
	checkKeysAfter, keysErr := os.ReadFile(keysPath)
	if stateErr != nil || keysErr != nil || string(checkStateAfter) != string(checkStateBefore) ||
		string(checkKeysAfter) != string(checkKeysBefore) {
		t.Fatalf("sync --check changed aggregate or ownership state: state=%v keys=%v", stateErr, keysErr)
	}
	programs["programs"].(map[string]any)["sample-icon"].(map[string]any)["icon"] = "user.svg"
	editedPrograms, err := json.Marshal(programs)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(programsPath, editedPrograms, 0o640); err != nil {
		t.Fatal(err)
	}
	beforeRestore := aggregateProjection(t, targetRoot, stateRoot)
	beforeRestoreProgramBytes, err := os.ReadFile(programsPath)
	if err != nil {
		t.Fatal(err)
	}
	beforeRestoreStateBytes, err := os.ReadFile(stateStore.StateFile())
	if err != nil {
		t.Fatal(err)
	}
	previousProgramDigest := ""
	previousProgramFileDigest := ""
	for _, entry := range beforeRestore.ProfileEntries {
		if entry.Entry.Key == "sample-icon" {
			previousProgramDigest = entry.Entry.ValueDigest
			previousProgramFileDigest = entry.ContentDigest
		}
	}
	stageCrashEnv := map[string]string{"AGENT_MARKETPLACE_E2E_CRASH_AT": "place-after-stage:0"}
	for key, value := range commandEnv {
		stageCrashEnv[key] = value
	}
	stageCrash := env.RunAMWithEnv(stageCrashEnv, "sync")
	if stageCrash.ExitCode == 0 {
		t.Fatalf("aggregate staging did not crash at the requested journal boundary:\n%s", stageCrash.Combined)
	}
	transactionDir := filepath.Join(stateRoot, "dependencies")
	journals, err := filepath.Glob(filepath.Join(transactionDir, ".dependencytxn-*.json"))
	if err != nil || len(journals) != 1 {
		t.Fatalf("place journals after staging crash = %v, %v; want exactly one", journals, err)
	}
	journalBytes, err := os.ReadFile(journals[0])
	if err != nil || len(journalBytes) == 0 {
		t.Fatalf("read nonempty place journal %s: %v", journals[0], err)
	}
	var journal struct {
		Place struct {
			Stage  string `json:"stage"`
			Writes []struct {
				StageName     string `json:"stage_name"`
				GenerationKey string `json:"generation_key"`
				SourcePath    string `json:"source_path"`
				Size          int64  `json:"size"`
			} `json:"writes"`
		} `json:"place"`
	}
	if err := json.Unmarshal(journalBytes, &journal); err != nil ||
		len(journal.Place.Writes) != 1 || journal.Place.Writes[0].StageName != "write-000000" ||
		len(journal.Place.Writes[0].GenerationKey) != 64 || journal.Place.Writes[0].SourcePath != "aggregate" {
		t.Fatalf("staging place journal = %+v, %v; want one immutable aggregate write-000000", journal, err)
	}
	stageDirectory := filepath.Join(stateRoot, filepath.FromSlash(journal.Place.Stage))
	stageDirectories, err := os.ReadDir(filepath.Dir(stageDirectory))
	if err != nil || len(stageDirectories) != 1 || stageDirectories[0].Name() != filepath.Base(stageDirectory) {
		t.Fatalf("place stage directories = %v, %v; want exactly %s", stageDirectories, err, filepath.Base(stageDirectory))
	}
	stageEntries, err := os.ReadDir(stageDirectory)
	if err != nil || len(stageEntries) != 1 || stageEntries[0].Name() != "write-000000" {
		t.Fatalf("place stage entries = %v, %v; want only write-000000", stageEntries, err)
	}
	stagePath := filepath.Join(stageDirectory, "write-000000")
	stagedBytes, err := os.ReadFile(stagePath)
	if err != nil || int64(len(stagedBytes)) != journal.Place.Writes[0].Size || len(stagedBytes) < 2 {
		t.Fatalf("staged aggregate has %d bytes, expected %d: %v",
			len(stagedBytes), journal.Place.Writes[0].Size, err)
	}
	prefix := stagedBytes[:len(stagedBytes)/2]
	if err := os.WriteFile(stagePath, prefix, 0o600); err != nil {
		t.Fatal(err)
	}
	readOnlyAfterStage := env.RunAMWithEnv(commandEnv, "sync", "--check")
	if readOnlyAfterStage.ExitCode == 0 || !strings.Contains(readOnlyAfterStage.Combined, "dependency.recovery-required") {
		t.Fatalf("read-only sync --check after torn staging = %+v, want recovery-required", readOnlyAfterStage)
	}
	pendingStageBytes, stageErr := os.ReadFile(stagePath)
	afterStageTargetBytes, targetErr := os.ReadFile(programsPath)
	afterStageStateBytes, stateErr := os.ReadFile(stateStore.StateFile())
	if stageErr != nil || targetErr != nil || stateErr != nil ||
		!bytes.Equal(pendingStageBytes, prefix) ||
		!bytes.Equal(afterStageTargetBytes, beforeRestoreProgramBytes) ||
		!bytes.Equal(afterStageStateBytes, beforeRestoreStateBytes) {
		t.Fatalf("read-only check changed pending stage, target, or ownership: stage=%v target=%v state=%v",
			stageErr, targetErr, stateErr)
	}
	if err := dependencytxn.Recover(context.Background(), transactionDir, ownership.PlaceSafetyBackupOption()); err != nil {
		t.Fatalf("recover torn aggregate stage before fresh sync: %v", err)
	}
	recoveredStageTargetBytes, targetErr := os.ReadFile(programsPath)
	recoveredStageStateBytes, stateErr := os.ReadFile(stateStore.StateFile())
	remainingJournals, journalErr := filepath.Glob(filepath.Join(transactionDir, ".dependencytxn-*.json"))
	stageChildren, stageReadErr := os.ReadDir(filepath.Dir(stageDirectory))
	if targetErr != nil || stateErr != nil || journalErr != nil || stageReadErr != nil ||
		!bytes.Equal(recoveredStageTargetBytes, beforeRestoreProgramBytes) ||
		!bytes.Equal(recoveredStageStateBytes, beforeRestoreStateBytes) ||
		len(remainingJournals) != 0 || len(stageChildren) != 0 {
		t.Fatalf("recovery of torn staging changed target/state or left transaction residue: target=%v state=%v journals=%v stages=%v errors=%v/%v",
			targetErr, stateErr, remainingJournals, stageChildren, journalErr, stageReadErr)
	}
	crashEnv := map[string]string{"AGENT_MARKETPLACE_E2E_CRASH_AT": "place-after-publish:0"}
	for key, value := range commandEnv {
		crashEnv[key] = value
	}
	crash := env.RunAMWithEnv(crashEnv, "sync")
	if crash.ExitCode == 0 {
		t.Fatalf("aggregate publication did not crash at the requested journal boundary:\n%s", crash.Combined)
	}
	programs, err = aggregateJSONObject(t, programsPath)
	if err != nil || nestedString(programs, "programs", "sample-icon", "icon") != "icons/sample.svg" {
		t.Fatalf("interrupted restore publication = %#v, %v", programs, err)
	}
	afterPublishTargetBytes, err := os.ReadFile(programsPath)
	if err != nil {
		t.Fatal(err)
	}
	afterPublishStateBytes, err := os.ReadFile(stateStore.StateFile())
	if err != nil {
		t.Fatal(err)
	}
	result := env.RunAMWithEnv(commandEnv, "sync", "--check")
	if result.ExitCode == 0 || !strings.Contains(result.Combined, "dependency.recovery-required") {
		t.Fatalf("read-only sync --check = %+v, want recovery-required", result)
	}
	readOnlyTargetBytes, targetErr := os.ReadFile(programsPath)
	readOnlyStateBytes, stateErr := os.ReadFile(stateStore.StateFile())
	if targetErr != nil || stateErr != nil ||
		!bytes.Equal(readOnlyTargetBytes, afterPublishTargetBytes) ||
		!bytes.Equal(readOnlyStateBytes, afterPublishStateBytes) {
		t.Fatalf("post-publication read-only check changed aggregate or state: target=%v state=%v",
			targetErr, stateErr)
	}
	afterReadOnly := aggregateProjection(t, targetRoot, stateRoot)
	currentProgramDigest := ""
	currentProgramFileDigest := ""
	for _, entry := range afterReadOnly.ProfileEntries {
		if entry.Entry.Key == "sample-icon" {
			currentProgramDigest = entry.Entry.ValueDigest
			currentProgramFileDigest = entry.ContentDigest
		}
	}
	if currentProgramDigest != previousProgramDigest || currentProgramFileDigest != previousProgramFileDigest {
		t.Fatalf("read-only sync replayed ownership state: value %s -> %s, file %s -> %s",
			previousProgramDigest, currentProgramDigest, previousProgramFileDigest, currentProgramFileDigest)
	}
	journals, err = filepath.Glob(filepath.Join(transactionDir, ".dependencytxn-*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(journals) != 1 {
		t.Fatalf("place journals after publication crash = %v; want a nonempty journal slice", journals)
	}
	postPublishJournal, readErr := os.ReadFile(journals[0])
	rawProgramBase64 := base64.StdEncoding.EncodeToString(afterPublishTargetBytes)
	if readErr != nil || len(postPublishJournal) == 0 ||
		bytes.Contains(postPublishJournal, afterPublishTargetBytes) ||
		bytes.Contains(postPublishJournal, []byte(rawProgramBase64)) ||
		bytes.Contains(postPublishJournal, []byte("icons/sample.svg")) ||
		bytes.Contains(postPublishJournal, []byte("user-shell")) {
		t.Fatalf("place journal %s contains raw aggregate payload or is empty: %v", journals[0], readErr)
	}
	recovered := env.RunAMWithEnv(commandEnv, "sync")
	if recovered.ExitCode != 0 {
		t.Fatalf("aggregate journal recovery failed:\n%s", recovered.Combined)
	}
	programs, err = aggregateJSONObject(t, programsPath)
	if err != nil {
		t.Fatal(err)
	}
	if nestedString(programs, "shells", "0", "name") != "user-shell" ||
		nestedString(programs, "interpreters", "0", "name") != "user-interpreter" ||
		nestedString(programs, "programs", "user-icon", "icon") != "user.svg" {
		t.Fatalf("recovery changed unmanaged programs.json values: %#v", programs)
	}
	remainingJournals, err = filepath.Glob(filepath.Join(transactionDir, ".dependencytxn-*.json"))
	stageChildren, stageReadErr = os.ReadDir(filepath.Join(stateRoot, "place-stage"))
	if err != nil || stageReadErr != nil || len(remainingJournals) != 0 || len(stageChildren) != 0 {
		t.Fatalf("recovery left journal or stage children: journals=%v stages=%v errors=%v/%v",
			remainingJournals, stageChildren, err, stageReadErr)
	}
	recoveredProjection := aggregateProjection(t, targetRoot, stateRoot)
	recoveredProgramFileDigest := ""
	for _, entry := range recoveredProjection.ProfileEntries {
		if entry.File == "programs.json" && entry.Entry.Container == "programs" && entry.Entry.Key == "sample-icon" {
			recoveredProgramFileDigest = entry.ContentDigest
		}
	}
	if recoveredProgramFileDigest == "" || recoveredProgramFileDigest == previousProgramFileDigest {
		t.Fatalf("recovery did not commit aggregate ownership digest: before=%s after=%s",
			previousProgramFileDigest, recoveredProgramFileDigest)
	}
	recoveredPrograms, err := os.ReadFile(programsPath)
	if err != nil {
		t.Fatal(err)
	}
	if want := ownership.Digest(recoveredPrograms); recoveredProgramFileDigest != want {
		t.Fatalf("recovered programs.json ownership digest = %s, want %s", recoveredProgramFileDigest, want)
	}

	keys, err = aggregateJSONObject(t, keysPath)
	if err != nil {
		t.Fatal(err)
	}
	keys["global"].(map[string]any)["shortcut"].(map[string]any)["key"] = "user"
	editedKeys, err := json.Marshal(keys)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keysPath, editedKeys, 0o640); err != nil {
		t.Fatal(err)
	}
	cede := env.RunAMWithEnv(commandEnv, "sync")
	if cede.ExitCode != 0 {
		t.Fatalf("cede sync failed:\n%s", cede.Combined)
	}
	if !strings.Contains(cede.Combined, "target.place.ceded: keys.json/global/shortcut") ||
		strings.Contains(cede.Combined, `"alt+s"`) {
		t.Fatalf("cede sync did not report only the aggregate entry path:\n%s", cede.Combined)
	}
	keys, err = aggregateJSONObject(t, keysPath)
	if err != nil || nestedString(keys, "global", "shortcut", "key") != "user" {
		t.Fatalf("cede policy overwrote the user edit: %#v, %v", keys, err)
	}
	assertAggregateState(t, targetRoot, stateRoot, func(projection ownership.PlaceProjection) bool {
		found := false
		for _, entry := range projection.CededProfileEntries {
			found = found || entry.Key == "shortcut"
		}
		for _, entry := range projection.ProfileEntries {
			if entry.Entry.Key == "shortcut" {
				return false
			}
		}
		return found
	}, "ceded aggregate state")

	retired, retirementPrompt := runTargetPlaceConfirmationWithOutput(t, env, commandEnv,
		"adapter", "retire", approvalResult.Binding.InstallationID)
	retirementEntries := `"keys.json/global/extra", "keys.json/mod:sample/mod-key", "programs.json/programs/sample-icon"`
	prompt := strings.ReplaceAll(string(retirementPrompt), "\r\n", "\n")
	if !strings.Contains(string(retired), "Retired "+approvalResult.Binding.InstallationID) ||
		!strings.Contains(prompt, "Remove aggregate entries:\n"+retirementEntries) ||
		!strings.Contains(string(retired), "Removed aggregate entries: "+retirementEntries) {
		t.Fatalf("target retirement did not complete:\n%s", retired)
	}
	assertAggregateState(t, targetRoot, stateRoot, func(projection ownership.PlaceProjection) bool {
		return len(projection.Packages) == 0 && len(projection.CededProfileEntries) == 0
	}, "tombstone after package removal")
	keys, err = aggregateJSONObject(t, keysPath)
	if err != nil || nestedString(keys, "global", "shortcut", "key") != "user" {
		t.Fatalf("retirement overwrote the ceded user value: %#v, %v", keys, err)
	}
	programs, err = aggregateJSONObject(t, programsPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, removed := range []struct {
		file           string
		data           map[string]any
		container, key string
	}{
		{"keys.json", keys, "global", "extra"},
		{"keys.json", keys, "mod:sample", "mod-key"},
		{"programs.json", programs, "programs", "sample-icon"},
	} {
		entries, _ := removed.data[removed.container].(map[string]any)
		if _, exists := entries[removed.key]; exists {
			t.Fatalf("retirement left %s/%s/%s on disk", removed.file, removed.container, removed.key)
		}
	}
	reapproval := runTargetPlaceConfirmation(t, env, commandEnv, "adapter", "trust", "herdr-app", "--json")
	if !json.Valid(reapproval) {
		t.Fatalf("re-approval returned invalid JSON: %s", reapproval)
	}
	enableAgain := env.RunAMWithEnv(commandEnv, "adapter", "enable", "herdr-app")
	if enableAgain.ExitCode != 0 {
		t.Fatalf("re-enable Herdr profile failed:\n%s", enableAgain.Combined)
	}
	readded := env.RunAMWithEnv(commandEnv, "sync")
	if readded.ExitCode != 0 {
		t.Fatalf("aggregate reinstall sync failed:\n%s", readded.Combined)
	}
	keys, err = aggregateJSONObject(t, keysPath)
	if err != nil || nestedString(keys, "global", "shortcut", "key") != "user" {
		t.Fatalf("reinstall overwrote the now-unmanaged entry: %#v, %v", keys, err)
	}
	assertAggregateState(t, targetRoot, stateRoot, func(projection ownership.PlaceProjection) bool {
		for _, pkg := range projection.Packages {
			if pkg.Kind == "herdr-app/shortcuts" && pkg.Name == "quick" {
				return false
			}
		}
		return true
	}, "reinstall collision")
}

func aggregatePublicPackageDigest(t *testing.T, base, kind, name string) string {
	t.Helper()
	escapedKind := strings.ReplaceAll(kind, "/", "%2F")
	request, err := http.NewRequest(http.MethodGet,
		base+"/api/v1/resources/aggregate-source/"+escapedKind+"/"+name, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("X-Agent-Marketplace-Features", mpapi.TargetProfilePlaceFeature)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("latest aggregate package %s/%s = %d/%s (%v)", kind, name, response.StatusCode, raw, err)
	}
	var result struct {
		ContentDigest string `json:"content_digest"`
	}
	if err := json.Unmarshal(raw, &result); err != nil || !strings.HasPrefix(result.ContentDigest, "sha256:") {
		t.Fatalf("latest package digest %s/%s = %s (%v)", kind, name, raw, err)
	}
	return result.ContentDigest
}

func aggregateJSONObject(t *testing.T, path string) (map[string]any, error) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var object map[string]any
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil, err
	}
	return object, nil
}

func nestedString(root map[string]any, path ...string) string {
	var value any = root
	for _, component := range path {
		switch typed := value.(type) {
		case map[string]any:
			value = typed[component]
		case []any:
			if component != "0" || len(typed) == 0 {
				return ""
			}
			value = typed[0]
		default:
			return ""
		}
	}
	result, _ := value.(string)
	return result
}

func assertAggregateState(t *testing.T, root, stateRoot string, predicate func(ownership.PlaceProjection) bool, label string) {
	t.Helper()
	projection := aggregateProjection(t, root, stateRoot)
	if !predicate(projection) {
		t.Fatalf("%s = %#v", label, projection)
	}
}

func aggregateProjection(t *testing.T, root, stateRoot string) ownership.PlaceProjection {
	t.Helper()
	canonicalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	store, err := ownership.Open(canonicalRoot, ownership.WithStateRoot(stateRoot))
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := store.SnapshotState()
	if err != nil {
		t.Fatal(err)
	}
	projection, err := store.PlaceFromSnapshot(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return projection
}
