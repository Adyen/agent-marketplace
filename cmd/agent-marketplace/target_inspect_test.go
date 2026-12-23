package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/cache"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
)

// spec: target-profile-inspection/target-list-shows-built-in-and-loaded-profiles-offline
// spec: target-profile-inspection/target-show-displays-built-in-profile-details
// spec: target-profile-inspection/target-show-refuses-an-unknown-target-id
func TestTargetProfileInspection(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	logPath := filepath.Join(home, "agent-marketplace.log")
	t.Setenv("AGENT_MARKETPLACE_LOG_FILE", logPath)
	config.SetTestOrganizationConfigPath(t, filepath.Join(home, "organization.yaml"))
	repo := filepath.Join(home, "workspace")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init", "--object-format=sha1", "--initial-branch=main")
	withWorkingDir(t, repo)

	raw, builtinID, err := targetprofile.BuiltinProfile("herdr-app")
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(raw)
	revision := "sha256:" + hex.EncodeToString(digest[:])
	humanList, err := executeCommand("adapter", "list")
	if err != nil {
		t.Fatalf("target list: %v", err)
	}
	if strings.Contains(humanList, "INFO ") {
		t.Errorf("human target list leaked INFO logs:\n%s", humanList)
	}
	for _, expected := range []string{"herdr-app", builtinID.SourceID, revision} {
		if !strings.Contains(humanList, expected) {
			t.Errorf("human target list omits %q:\n%s", expected, humanList)
		}
	}

	listJSON, err := executeCommand("adapter", "list", "--json")
	if err != nil {
		t.Fatalf("target list --json: %v", err)
	}
	rows := decodeTargetProfileList(t, listJSON)
	builtin := findTargetProfileInspection(t, rows, builtinID)
	if builtin.RevisionDigest != revision || builtin.SourceID != "builtin:agent-marketplace" {
		t.Errorf("built-in list identity = %#v", builtin.Identity)
	}
	if strings.Contains(listJSON, `"profile"`) {
		t.Error("target list JSON includes profile definitions")
	}

	humanShow, err := executeCommand("adapter", "show", "herdr-app")
	if err != nil {
		t.Fatalf("target show herdr-app: %v", err)
	}
	for _, expected := range []string{"HERDR_APP_HOME", "allowed_bases", "kinds", "aggregates", "checks", "built-in-manager"} {
		if !strings.Contains(humanShow, expected) {
			t.Errorf("human target show omits %q:\n%s", expected, humanShow)
		}
	}
	builtinJSON, err := executeCommand("adapter", "show", "builtin:herdr-app", "--json")
	if err != nil {
		t.Fatalf("target show builtin:herdr-app --json: %v", err)
	}
	show := decodeTargetProfileShow(t, builtinJSON)
	if show.Identity != builtinID || show.Approval != "not-selected" || show.Profile == nil {
		t.Fatalf("built-in show = %#v", show)
	}
	profile := show.Profile
	if profile.Roots.User.Override != "HERDR_APP_HOME" ||
		!slices.Contains(profile.Roots.User.AllowedBases, "home") ||
		!slices.Contains(profile.Host.Shipped["mod"], "built-in-manager") ||
		profile.Kinds["mod"].Deliver != "place" ||
		profile.Aggregates["keys"].File == "" || profile.Checks["initial-load"].Scope == "" {
		t.Fatalf("built-in show omitted authored fields: %#v", profile)
	}
	if !strings.Contains(builtinJSON, `"allowed_bases"`) || strings.Contains(builtinJSON, `"AllowedBases"`) {
		t.Fatalf("profile JSON fields do not follow the YAML names:\n%s", builtinJSON)
	}

	for _, targetID := range []string{"missing-app", ""} {
		_, err = executeCommand("adapter", "show", targetID)
		if err == nil || !strings.Contains(err.Error(), "target.profile.not-found") {
			t.Fatalf("unknown target error for %q = %v; want target.profile.not-found", targetID, err)
		}
	}
	assertTargetInspectionPathsAbsent(t, home, repo, logPath)
}

func TestTargetProfileInspectionWithAbsentOrganizationLock(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	logPath := filepath.Join(home, "agent-marketplace.log")
	t.Setenv("AGENT_MARKETPLACE_LOG_FILE", logPath)

	orgPath := filepath.Join(home, "organization.yaml")
	orgYAML := `apiVersion: agent-marketplace/v4
sources:
  orgmp:
    marketplace: https://marketplace.example
allowed_marketplaces:
  - '^https://marketplace\.example$'
resources:
  orgmp:
    include:
      - awesome-ai/collection/default
`
	if err := os.WriteFile(orgPath, []byte(orgYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	config.SetTestOrganizationConfigPath(t, orgPath)

	repo := filepath.Join(home, "workspace")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "init", "--object-format=sha1", "--initial-branch=main")
	withWorkingDir(t, repo)

	out, err := executeCommand("adapter", "list")
	if err != nil {
		t.Fatalf("target list with absent org lock: %v", err)
	}
	if !strings.Contains(out, "herdr-app") {
		t.Fatalf("target list omits herdr-app:\n%s", out)
	}

	showOut, err := executeCommand("adapter", "show", "herdr-app")
	if err != nil {
		t.Fatalf("target show herdr-app with absent org lock: %v", err)
	}
	if !strings.Contains(showOut, "HERDR_APP_HOME") {
		t.Fatalf("target show omits HERDR_APP_HOME:\n%s", showOut)
	}
	assertTargetInspectionPathsAbsent(t, home, repo, logPath)
}

// spec: target-profile-inspection/target-list-shows-built-in-and-loaded-profiles-offline
func TestTargetProfileInspectionUsesOnlyLocalEvidence(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}

	profileBytes := bytes.ReplaceAll([]byte(targetVerifyVersionProfileYAML), []byte("invented-app"), []byte("herdr-app"))
	fixture := newTargetApprovalFixtureWithProfile(t, profileBytes)
	fixture.userConfigBytes = []byte(strings.Replace(
		string(fixture.userConfigBytes), "apiVersion: agent-marketplace/v4\n",
		"apiVersion: agent-marketplace/v4\ntargets: ["+fixture.identity.TargetID+"]\n", 1,
	))
	if err := os.WriteFile(fixture.userConfig, fixture.userConfigBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	binDir := t.TempDir()
	sentinel := filepath.Join(t.TempDir(), "host-invocations")
	executable := filepath.Join(binDir, "target-verify-fixture")
	if err := os.WriteFile(executable,
		[]byte(fmt.Sprintf("#!/bin/sh\nprintf 'invoked\\n' >> %q\nexit 0\n", sentinel)), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	missingCacheJSON, err := executeCommand("adapter", "list", "--json")
	if err != nil {
		t.Fatalf("target list on cache miss: %v", err)
	}
	missingCacheProfile := findTargetProfileInspection(t, decodeTargetProfileList(t, missingCacheJSON), fixture.identity)
	if missingCacheProfile.Approval != "adapter-unavailable" || missingCacheProfile.Profile != nil {
		t.Fatalf("cache-miss list record = %#v", missingCacheProfile)
	}
	_, err = executeCommand("adapter", "show", fixture.identity.TargetID)
	if err == nil || strings.Contains(err.Error(), "target.profile.not-found") {
		t.Fatalf("show on configured cache miss = %v; want configured read error", err)
	}

	warmTargetApprovalProfileCache(t, fixture)
	binding, err := pipeline.PrepareDeployedPlaceApproval(context.Background(), mustTargetWorkspace(t, fixture), fixture.identity.TargetID)
	if err != nil {
		t.Fatalf("prepare approved profile binding: %v", err)
	}
	if err := targetprofile.RecordApproval(binding); err != nil {
		t.Fatalf("record approval receipt: %v", err)
	}
	sourceURL, err := url.Parse(fixture.rawGitURL)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(sourceURL.Path, sourceURL.Path+".hidden"); err != nil {
		t.Fatalf("hide profile source: %v", err)
	}
	receiptPaths, err := filepath.Glob(filepath.Join(fixture.stateRoot, "target-approval-*.json"))
	if err != nil || len(receiptPaths) != 1 {
		t.Fatalf("approval receipt paths = %v, %v", receiptPaths, err)
	}
	_, builtinIdentity, err := targetprofile.BuiltinProfile("herdr-app")
	if err != nil {
		t.Fatal(err)
	}
	receiptBefore, err := os.ReadFile(receiptPaths[0])
	if err != nil {
		t.Fatal(err)
	}
	cacheBefore := snapshotTargetDryRunTree(t, cache.CacheDir())

	listJSON, err := executeCommand("adapter", "list", "--json")
	if err != nil {
		t.Fatalf("target list with cached profile: %v", err)
	}
	rows := decodeTargetProfileList(t, listJSON)
	builtin := findTargetProfileInspection(t, rows, builtinIdentity)
	configured := findTargetProfileInspection(t, rows, fixture.identity)
	if builtin.Enabled || builtin.Approval != "not-selected" ||
		!configured.Enabled || configured.Approval != "trusted" || configured.Profile != nil {
		t.Fatalf("list statuses for shadowed built-in/configured profile = %#v / %#v", builtin, configured)
	}
	showJSON, err := executeCommand("adapter", "show", fixture.identity.TargetID, "--json")
	if err != nil {
		t.Fatalf("target show configured profile: %v", err)
	}
	show := decodeTargetProfileShow(t, showJSON)
	if show.Identity != fixture.identity || show.Approval != "trusted" || show.Profile == nil ||
		show.Profile.Label != "Invented App" || show.Profile.Roots.User.Override != "INVENTED_APP_HOME" {
		t.Fatalf("configured show = %#v", show)
	}
	fixture.userConfigBytes = []byte(strings.Replace(
		string(fixture.userConfigBytes), "targets: ["+fixture.identity.TargetID+"]", "targets: []", 1,
	))
	if err := os.WriteFile(fixture.userConfig, fixture.userConfigBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	disabledJSON, err := executeCommand("adapter", "show", fixture.identity.TargetID, "--json")
	if err != nil {
		t.Fatalf("target show disabled profile: %v", err)
	}
	disabled := decodeTargetProfileShow(t, disabledJSON)
	if disabled.Identity != fixture.identity || disabled.Enabled || disabled.Approval != "trusted" {
		t.Fatalf("disabled configured show = %#v; want same identity, disabled, approved", disabled)
	}
	if _, err := os.Stat(sentinel); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("inspection invoked the host executable: %v", err)
	}
	assertTargetApprovalFixtureUnchanged(t, fixture, 1)
	receiptAfter, err := os.ReadFile(receiptPaths[0])
	if err != nil || !bytes.Equal(receiptBefore, receiptAfter) {
		t.Fatalf("approval receipt changed during inspection: %v", err)
	}
	if after := snapshotTargetDryRunTree(t, cache.CacheDir()); !reflect.DeepEqual(cacheBefore, after) {
		t.Fatal("profile cache changed during inspection")
	}
}

type targetProfileInspectionOutput struct {
	targetprofile.Identity
	Enabled  bool                   `json:"enabled"`
	Approval string                 `json:"approval"`
	Profile  *targetprofile.Profile `json:"profile"`
}

func assertTargetInspectionPathsAbsent(t *testing.T, home, repo, logPath string) {
	t.Helper()
	for _, path := range []string{
		filepath.Join(home, ".local", "state", "agent-marketplace"), cache.CacheDir(),
		filepath.Join(home, ".agents", "lock.yaml"), filepath.Join(home, ".agents", "lock.local.yaml"),
		filepath.Join(repo, ".agents", "lock.yaml"), filepath.Join(repo, ".agents", "lock.local.yaml"), logPath,
	} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("target inspection created %q: %v", path, err)
		}
	}
}

func decodeTargetProfileList(t *testing.T, raw string) []targetProfileInspectionOutput {
	t.Helper()
	var rows []targetProfileInspectionOutput
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		t.Fatalf("decode profile list: %v\n%s", err, raw)
	}
	return rows
}

func decodeTargetProfileShow(t *testing.T, raw string) targetProfileInspectionOutput {
	t.Helper()
	var show targetProfileInspectionOutput
	if err := json.Unmarshal([]byte(raw), &show); err != nil {
		t.Fatalf("decode profile show: %v\n%s", err, raw)
	}
	return show
}

func findTargetProfileInspection(t *testing.T, rows []targetProfileInspectionOutput, identity targetprofile.Identity) targetProfileInspectionOutput {
	t.Helper()
	for _, row := range rows {
		if row.Identity == identity {
			return row
		}
	}
	t.Fatalf("profile list omits identity %#v: %#v", identity, rows)
	return targetProfileInspectionOutput{}
}
