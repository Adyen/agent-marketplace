package e2e_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/gitidentity"
	"github.com/Adyen/agent-marketplace/internal/rootkey"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
)

// spec: target-profile-register/register-commands-refuse-when-executable-digest-changes
// spec: target-profile-register/unowned-same-id-registration-pointing-under-the-package-store-is-not-adopted
// spec: target-profile-register/retirement-requires-a-recorded-installation-and-interactive-confirmation
// spec: target-profile-register/target-disable-preserves-existing-host-registrations
// spec: target-profile-register/read-only-commands-refuse-a-pending-register-journal-without-replay
// spec: target-profile-register/recovery-completes-committed-ownership-when-desired-path-is-already-live
// spec: target-profile-register/deselection-unregisters-only-confirmed-owned-registrations
// spec: target-profile-place/a-changed-root-needs-new-approval-and-never-relocates
// spec: resource-installation/register-mode-install-and-upgrade-confirm-exact-generation-path-in-live-inventory
// spec: resource-removal/register-mode-deselection-refuses-when-live-inventory-path-no-longer-matches-owned-generation
// spec: backup-recovery/interrupted-register-transition-recovers-without-duplicating-host-commands-or-losing-evidence
// spec: marketplace-delivery-security/register-mode-execution-refuses-altered-executable-or-option-like-registration-id
func TestTargetProfileRegisterPublicGate(t *testing.T) {
	env := newEnv(t)
	env.InitGitRepo()

	profile := []byte(`apiVersion: agent-marketplace.io/target-profile/v1
id: example-app
label: Example App
platforms: [macos, linux]
roots: {user: {override: EXAMPLE_APP_HOME, default: {macos: {base: home, path: .config/example-app}, linux: {base: xdg-config, path: example-app}}, allowed_bases: [home, xdg-config]}}
host: {executable: example-app-host}
kinds:
  extension:
    deliver: register
    identity: {file: registration.json, format: json, field: id}
    register: [example-app-host, register, --id, "{id}", --path, "{path}"]
    unregister: [example-app-host, unregister, "{id}"]
    inventory: {command: [example-app-host, inventory], items: items, id: id, path: path}
  asset: {deliver: place, into: [assets/]}
`)
	packageRevision := `target_id: example-app
kind: example-app/extension
name: sample
files:
  - source_path: registration.json
    destination_path: registration.json
`
	placePackageRevision := `target_id: example-app
kind: example-app/asset
name: example
files:
  - source_path: example.txt
    destination_path: assets/example.txt
`
	profilePath := "-example-app.yaml"
	repoFiles := map[string]string{
		profilePath: strings.TrimSuffix(string(profile), "\n"),
		"packages/example-app/extension/sample/agent-marketplace.yaml":    packageRevision,
		"packages/example-app/extension/sample/payload/registration.json": `{"id":"sample"}`,
		"packages/example-app/asset/example/agent-marketplace.yaml":       placePackageRevision,
		"packages/example-app/asset/example/payload/example.txt":          "place payload",
		"skills/register-fixture/SKILL.md":                                "---\nname: register-fixture\ndescription: E2E source layout fixture\n---\n",
	}
	env.CreateBareRepo("register-e2e", repoFiles)
	gitServer := newGitHTTPServer(t, env.repos)
	defer gitServer.Close()
	origin := gitServer.URL + "/register-e2e.git"
	canonicalOrigin, err := gitidentity.CanonicalV1(origin)
	if err != nil {
		t.Fatal(err)
	}
	profileDigest := sha256.Sum256(profile)
	profileRevision := "sha256:" + hex.EncodeToString(profileDigest[:])
	profileSourceID := "git:" + url.QueryEscape(canonicalOrigin) + "@main#" + url.QueryEscape(profilePath)
	marketplaceConfig := writeMarketplaceConfig(t, t.TempDir(), "register-e2e", "register-source", "register-source-id", origin)
	configFile, err := os.OpenFile(marketplaceConfig, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := fmt.Fprintf(configFile, `
host_package_assessment_profiles:
  - registry_id: register-source-id
    kind: example-app/extension
    name: sample
    profile_identity:
      target_id: example-app
      source_id: %q
      revision_digest: %q
  - registry_id: register-source-id
    kind: example-app/asset
    name: example
    profile_identity:
      target_id: example-app
      source_id: %q
      revision_digest: %q
`, profileSourceID, profileRevision, profileSourceID, profileRevision)
	closeErr := configFile.Close()
	if writeErr != nil {
		t.Fatal(writeErr)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	reindex := env.RunAM("serve", "reindex", "--config", marketplaceConfig)
	env.AssertExitCode(reindex, 0)
	marketplaceConfigValue, meta, blobs := openPublicGateStores(t, marketplaceConfig)
	t.Cleanup(func() { _ = meta.Close() })
	marketplace := httptest.NewServer(mpapi.NewServer(marketplaceConfigValue, meta, blobs).PublicHandler())
	defer marketplace.Close()

	latestDigest := latestRegisterPackageDigest(t, marketplace.URL, "register-source-id", "example-app/extension", "sample")
	placeDigest := latestRegisterPackageDigest(t, marketplace.URL, "register-source-id", "example-app/asset", "example")

	consumerConfig := fmt.Sprintf(`apiVersion: agent-marketplace/v4
targets: [factory]
sources:
  register-source: {marketplace: %q}
resources:
  register-source:
    include:
      - register-source/target-profile/example-app: {revision: %q}
      - register-source/example-app%%2Fextension/sample: {revision: %q}
      - register-source/example-app%%2Fasset/example: {revision: %q}
`, marketplace.URL, profileRevision, latestDigest, placeDigest)
	env.WriteFile("/root/.agents/config.yaml", consumerConfig)
	inventory := filepath.Join(env.home, "host-inventory.json")
	log := filepath.Join(env.home, "host.log")
	argvLog := filepath.Join(env.home, "host-argv.log")
	canonicalHome, err := filepath.EvalSymlinks(env.home)
	if err != nil {
		t.Fatal(err)
	}
	binDir := t.TempDir()
	executable := filepath.Join(binDir, "example-app-host")
	hostScript := "#!/bin/sh\n" +
		"set -eu\n" +
		"printf '%s\\n' \"$*\" >> \"$HOST_LOG\"\n" +
		"printf '%s\\0' \"$@\" >> \"$HOST_ARGV_LOG\"\n" +
		"printf '\\0' >> \"$HOST_ARGV_LOG\"\n" +
		"case \"$1\" in\n" +
		"inventory) cat \"$HOST_INVENTORY\" ;;\n" +
		"register) printf '{\"items\":[{\"id\":\"%s\",\"path\":\"%s\"}]}\\n' \"$3\" \"$5\" > \"$HOST_INVENTORY\" ;;\n" +
		"unregister) printf '{\"items\":[]}\\n' > \"$HOST_INVENTORY\" ;;\n" +
		"*) exit 91 ;;\n" +
		"esac\n"
	if err := os.WriteFile(executable, []byte(hostScript), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inventory, []byte("{\"items\":[]}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	commandEnv := map[string]string{
		"EXAMPLE_APP_HOME": filepath.Join(canonicalHome, ".config", "example-app"),
		"HOST_INVENTORY":   inventory,
		"HOST_LOG":         log,
		"HOST_ARGV_LOG":    argvLog,
		"PATH":             strings.Join([]string{binDir, env.path}, string(os.PathListSeparator)),
	}
	if err := os.MkdirAll(commandEnv["EXAMPLE_APP_HOME"], 0o700); err != nil {
		t.Fatal(err)
	}
	canonicalTargetRoot, err := filepath.EvalSymlinks(commandEnv["EXAMPLE_APP_HOME"])
	if err != nil {
		t.Fatal(err)
	}
	ownershipPath := filepath.Join(env.home, ".local", "state", "agent-marketplace", "ownership",
		rootkey.ForCanonicalRoot(canonicalTargetRoot), "state.json")
	locked := env.RunAMWithEnv(commandEnv, "lock", "--scope", "user")
	if locked.ExitCode != 0 {
		t.Fatalf("create target profile lock (exit %d):\n%s", locked.ExitCode, locked.Combined)
	}
	approvalBytes, _ := runTargetPlaceConfirmationWithOutput(t, env, commandEnv, "target", "approve", "example-app", "--json")
	var approval struct {
		Status  string `json:"status"`
		Binding struct {
			InstallationID string `json:"installation_id"`
		} `json:"binding"`
	}
	if err := json.Unmarshal(approvalBytes, &approval); err != nil {
		t.Fatalf("decode target approval: %v\n%s", err, approvalBytes)
	}
	if approval.Status != "approved" || len(approval.Binding.InstallationID) != 64 {
		t.Fatalf("target approval = %s", approvalBytes)
	}
	enable := env.RunAM("target", "enable", "example-app")
	env.AssertExitCode(enable, 0)
	enabledConfig := env.ReadFile("/root/.agents/config.yaml")

	if err := os.WriteFile(executable, []byte("#!/bin/sh\nexit 91\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	refusedExecutable := env.RunAMWithEnv(commandEnv, "sync")
	if refusedExecutable.ExitCode == 0 || !strings.Contains(refusedExecutable.Combined, "target.approval.executable-mismatch") {
		t.Fatalf("sync with changed executable = %+v", refusedExecutable)
	}
	if _, err := os.Lstat(log); !os.IsNotExist(err) {
		t.Fatalf("changed executable was invoked: %v", err)
	}
	if err := os.WriteFile(executable, []byte(hostScript), 0o700); err != nil {
		t.Fatal(err)
	}

	crashEnv := map[string]string{
		"AGENT_MARKETPLACE_E2E_CRASH_AT": "register-after-command:0",
	}
	for key, value := range commandEnv {
		crashEnv[key] = value
	}
	sandboxEnv := *env
	sandboxEnv.workspace = filepath.Join(env.workspace, "register-cwd")
	if err := os.Mkdir(sandboxEnv.workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	crashed := sandboxEnv.RunAMWithEnv(crashEnv, "sync")
	if crashed.ExitCode != 137 {
		t.Fatalf("register crash witness exit = %d, want 137:\n%s", crashed.ExitCode, crashed.Combined)
	}
	movedSandbox := filepath.Join(env.workspace, "renamed-register-cwd")
	if err := os.Rename(sandboxEnv.workspace, movedSandbox); err != nil {
		t.Fatal(err)
	}
	logBeforeReadOnly, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"status"}, {"sync", "--check"}, {"sync", "--locked"}} {
		result := env.RunAMWithEnv(commandEnv, args...)
		if result.ExitCode == 0 || !strings.Contains(result.Combined, "dependency.recovery-required") {
			t.Fatalf("read-only %v result = %+v, want dependency.recovery-required", args, result)
		}
	}
	logAfterReadOnly, err := os.ReadFile(log)
	if err != nil || !bytes.Equal(logBeforeReadOnly, logAfterReadOnly) {
		t.Fatalf("read-only command replayed host operations: %v", err)
	}

	desiredPath := readRegisterInventory(t, inventory).Items[0].Path
	placeFilePath := filepath.Join(canonicalTargetRoot, "assets", "example.txt")
	pendingPlaceFile := captureRegisterFile(t, placeFilePath)
	pendingJournalPath, pendingJournal := pendingRegisterJournal(t, env.home)
	pendingOwnership := captureRegisterFile(t, ownershipPath)
	movedGenerationPath := filepath.Join(filepath.Dir(desiredPath), ".unavailable-"+filepath.Base(desiredPath))
	if err := os.Rename(desiredPath, movedGenerationPath); err != nil {
		t.Fatal(err)
	}
	assertGenerationUnavailable := func() {
		logBefore, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		result := env.RunAMWithEnv(commandEnv, "sync")
		if result.ExitCode == 0 || !strings.Contains(result.Combined, "target.register.generation-unavailable") {
			t.Fatalf("sync with unavailable desired generation = %+v", result)
		}
		logAfter, err := os.ReadFile(log)
		if err != nil || bytes.Count(logAfter, []byte("register ")) != bytes.Count(logBefore, []byte("register ")) {
			t.Fatalf("unavailable generation invoked register: %s, %v", logAfter, err)
		}
		ownershipAfter := captureRegisterFile(t, ownershipPath)
		if !sameRegisterFile(ownershipAfter, pendingOwnership) {
			t.Fatalf("unavailable generation advanced ownership: %s", ownershipAfter.bytes)
		}
		placeAfter := captureRegisterFile(t, placeFilePath)
		if !sameRegisterFile(placeAfter, pendingPlaceFile) {
			t.Fatalf("unavailable generation changed place file: %q", placeAfter.bytes)
		}
		journalAfter := captureRegisterFile(t, pendingJournalPath)
		if !sameRegisterFile(journalAfter, pendingJournal) {
			t.Fatalf("unavailable generation changed pending journal: %s", journalAfter.bytes)
		}
	}
	assertGenerationUnavailable()
	if err := os.Rename(movedGenerationPath, desiredPath); err != nil {
		t.Fatal(err)
	}
	registrationPath := filepath.Join(desiredPath, "registration.json")
	registrationBytes, err := os.ReadFile(registrationPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(registrationPath, []byte("{\"id\":\"sample\" }"), 0o644); err != nil {
		t.Fatal(err)
	}
	assertGenerationUnavailable()
	if err := os.WriteFile(registrationPath, registrationBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	recovered := env.RunAMWithEnv(commandEnv, "sync")
	if recovered.ExitCode != 0 {
		t.Fatalf("register recovery failed (exit %d):\n%s", recovered.ExitCode, recovered.Combined)
	}
	var registered struct {
		Items []struct {
			ID   string `json:"id"`
			Path string `json:"path"`
		} `json:"items"`
	}
	inventoryBytes, err := os.ReadFile(inventory)
	if err != nil || json.Unmarshal(inventoryBytes, &registered) != nil || len(registered.Items) != 1 ||
		registered.Items[0].ID != "sample" || !filepath.IsAbs(registered.Items[0].Path) {
		t.Fatalf("registered inventory = %s, %v", inventoryBytes, err)
	}
	logAfterRecovery, err := os.ReadFile(log)
	if err != nil || bytes.Count(logAfterRecovery, []byte("register ")) != 1 {
		t.Fatalf("desired-state recovery repeated register: %s, %v", logAfterRecovery, err)
	}

	originalPath := registered.Items[0].Path
	argvAfterRecovery, err := os.ReadFile(argvLog)
	if err != nil || !bytes.Contains(argvAfterRecovery,
		[]byte("register\x00--id\x00sample\x00--path\x00"+originalPath+"\x00\x00")) {
		t.Fatalf("register command argv = %q, %v", argvAfterRecovery, err)
	}
	if err := updateRegisterFixture(t, env); err != nil {
		t.Fatal(err)
	}
	reindexed := env.RunAM("serve", "reindex", "--config", marketplaceConfig)
	env.AssertExitCode(reindexed, 0)
	updatedDigest := latestRegisterPackageDigest(t, marketplace.URL, "register-source", "example-app/extension", "sample")
	if updatedDigest == latestDigest {
		t.Fatalf("reindexed package digest stayed at %q after changing package content", updatedDigest)
	}
	updatedConfig := strings.Replace(enabledConfig, latestDigest, updatedDigest, 1)
	env.WriteFile("/root/.agents/config.yaml", updatedConfig)
	refreshedLock := env.RunAMWithEnv(commandEnv, "lock", "--scope", "user")
	if refreshedLock.ExitCode != 0 {
		t.Fatalf("refresh user acquisition lock (exit %d):\n%s", refreshedLock.ExitCode, refreshedLock.Combined)
	}
	refreshedLockBytes, err := os.ReadFile(filepath.Join(env.home, ".agents", "lock.yaml"))
	if err != nil || !bytes.Contains(refreshedLockBytes, []byte(updatedDigest)) {
		t.Fatalf("refreshed user lock omitted package digest %q: %v\n%s", updatedDigest, err, refreshedLockBytes)
	}
	upgraded := env.RunAMWithEnv(commandEnv, "sync")
	if upgraded.ExitCode != 0 {
		t.Fatalf("register upgrade failed (exit %d):\n%s", upgraded.ExitCode, upgraded.Combined)
	}
	inventoryAfterUpgrade := readRegisterInventory(t, inventory)
	if len(inventoryAfterUpgrade.Items) != 1 || inventoryAfterUpgrade.Items[0].ID != "sample" ||
		inventoryAfterUpgrade.Items[0].Path == originalPath {
		ownerBytes, _ := os.ReadFile(ownershipPath)
		t.Fatalf("upgrade inventory = %#v, prior path %q, updated digest %q, owner %s, lock %s",
			inventoryAfterUpgrade, originalPath, updatedDigest, ownerBytes, refreshedLockBytes)
	}
	logAfterUpgrade, err := os.ReadFile(log)
	if err != nil || bytes.Count(logAfterUpgrade, []byte("register ")) != 2 {
		t.Fatalf("upgrade host invocation log = %s, %v", logAfterUpgrade, err)
	}
	argvAfterUpgrade, err := os.ReadFile(argvLog)
	if err != nil || !bytes.Contains(argvAfterUpgrade,
		[]byte("register\x00--id\x00sample\x00--path\x00"+inventoryAfterUpgrade.Items[0].Path+"\x00\x00")) {
		t.Fatalf("upgrade command argv = %q, %v", argvAfterUpgrade, err)
	}

	ownedInventory, err := os.ReadFile(inventory)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeRegisterInventory(t, inventory, "sample", "/external/replacement"); err != nil {
		t.Fatal(err)
	}
	deselectedConfig := strings.Replace(updatedConfig,
		fmt.Sprintf("      - register-source/example-app%%2Fextension/sample: {revision: %q}\n", updatedDigest), "", 1)
	env.WriteFile("/root/.agents/config.yaml", deselectedConfig)
	lockPath := filepath.Join(env.home, ".agents", "lock.yaml")
	if err := os.Remove(lockPath); err != nil {
		t.Fatalf("remove stale user acquisition lock after deselection: %v", err)
	}
	deselectedLock := env.RunAMWithEnv(commandEnv, "lock", "--scope", "user")
	if deselectedLock.ExitCode != 0 {
		t.Fatalf("refresh user acquisition lock after deselection (exit %d):\n%s",
			deselectedLock.ExitCode, deselectedLock.Combined)
	}
	mismatch := env.RunAMWithEnv(commandEnv, "sync")
	if mismatch.ExitCode == 0 || !strings.Contains(mismatch.Combined, "target.register.inventory-mismatch") {
		t.Fatalf("deselection with externally replaced path = %+v", mismatch)
	}
	if after := readRegisterInventory(t, inventory); len(after.Items) != 1 || after.Items[0].Path != "/external/replacement" {
		t.Fatalf("deselection changed external registration: %#v", after)
	}
	logBeforeRefusal, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Count(logBeforeRefusal, []byte("unregister ")) != 0 {
		t.Fatalf("mismatched inventory invoked unregister: %s", logBeforeRefusal)
	}
	if err := os.WriteFile(inventory, ownedInventory, 0o600); err != nil {
		t.Fatal(err)
	}

	beforeUnregister := maps.Clone(commandEnv)
	beforeUnregister["AGENT_MARKETPLACE_E2E_CRASH_AT"] = "register-before-command:0"
	inventoryBeforeUnregister, err := os.ReadFile(inventory)
	if err != nil {
		t.Fatal(err)
	}
	crashedBeforeUnregister := env.RunAMWithEnv(beforeUnregister, "sync")
	if crashedBeforeUnregister.ExitCode != 137 {
		t.Fatalf("register crash before unregister exit = %d, want 137:\n%s",
			crashedBeforeUnregister.ExitCode, crashedBeforeUnregister.Combined)
	}
	if got, err := os.ReadFile(inventory); err != nil || !bytes.Equal(got, inventoryBeforeUnregister) {
		t.Fatalf("before-command crash changed inventory: %s, %v", got, err)
	}
	logAfterBeforeUnregister, err := os.ReadFile(log)
	if err != nil || bytes.Contains(logAfterBeforeUnregister, []byte("unregister ")) {
		t.Fatalf("before-command crash invoked unregister: %s, %v", logAfterBeforeUnregister, err)
	}

	pendingJournalPath, pendingJournalBeforeUnregister := pendingRegisterJournal(t, env.home)
	gcSnapshots := map[string]registerFileSnapshot{
		inventory:          captureRegisterFile(t, inventory),
		ownershipPath:      captureRegisterFile(t, ownershipPath),
		log:                captureRegisterFile(t, log),
		argvLog:            captureRegisterFile(t, argvLog),
		pendingJournalPath: pendingJournalBeforeUnregister,
	}
	gcPreview := env.RunAMWithEnv(commandEnv, "gc", "--dry-run")
	if gcPreview.ExitCode == 0 || !strings.Contains(gcPreview.Combined, "dependency.recovery-required") {
		t.Fatalf("gc --dry-run with pending unregister = %+v, want dependency.recovery-required", gcPreview)
	}
	for path, before := range gcSnapshots {
		after := captureRegisterFile(t, path)
		if !sameRegisterFile(after, before) {
			t.Fatalf("gc --dry-run changed %s", path)
		}
	}

	changedRoot := maps.Clone(commandEnv)
	changedRoot["EXAMPLE_APP_HOME"] = filepath.Join(canonicalHome, ".config", "different-example-app")
	if err := os.MkdirAll(changedRoot["EXAMPLE_APP_HOME"], 0o700); err != nil {
		t.Fatal(err)
	}
	logBeforeChangedRoot, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	refusedChangedRoot := env.RunAMWithEnv(changedRoot, "sync")
	if got, err := os.ReadFile(log); err != nil || !bytes.Equal(got, logBeforeChangedRoot) {
		t.Fatalf("changed-root attempt invoked a host command: %s, %v", got, err)
	}
	if refusedChangedRoot.ExitCode == 0 ||
		!strings.Contains(refusedChangedRoot.Combined, "target.approval.root-mismatch") {
		t.Fatalf("register recovery under changed target root = %+v", refusedChangedRoot)
	}

	afterUnregister := maps.Clone(commandEnv)
	afterUnregister["AGENT_MARKETPLACE_E2E_CRASH_AT"] = "register-after-command:0"
	crashedAfterUnregister := env.RunAMWithEnv(afterUnregister, "sync")
	if crashedAfterUnregister.ExitCode != 137 {
		t.Fatalf("register crash after unregister exit = %d, want 137:\n%s",
			crashedAfterUnregister.ExitCode, crashedAfterUnregister.Combined)
	}
	if after := readRegisterInventory(t, inventory); len(after.Items) != 0 {
		t.Fatalf("after-command crash inventory = %#v, want absent registration", after)
	}
	if owned := readRegisterOwnership(t, ownershipPath); len(owned) != 1 ||
		owned[0].RegistrationID != "sample" {
		t.Fatalf("ownership after unregister crash = %#v, want pending owned registration", owned)
	}
	logBeforePendingStatus, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	pendingStatus := env.RunAMWithEnv(commandEnv, "status")
	if pendingStatus.ExitCode == 0 ||
		!strings.Contains(pendingStatus.Combined, "dependency.recovery-required") {
		t.Fatalf("status after unregister crash = %+v, want dependency.recovery-required", pendingStatus)
	}
	if got, err := os.ReadFile(log); err != nil || !bytes.Equal(got, logBeforePendingStatus) {
		t.Fatalf("read-only status replayed host operations: %s, %v", got, err)
	}

	deselected := env.RunAMWithEnv(commandEnv, "sync")
	if deselected.ExitCode != 0 {
		t.Fatalf("confirmed package deselection failed (exit %d):\n%s", deselected.ExitCode, deselected.Combined)
	}
	if after := readRegisterInventory(t, inventory); len(after.Items) != 0 {
		t.Fatalf("deselection inventory = %#v, want empty", after)
	}
	if owned := readRegisterOwnership(t, ownershipPath); len(owned) != 0 {
		t.Fatalf("ownership after confirmed deselection = %#v, want no register records", owned)
	}
	logAfterDeselection, err := os.ReadFile(log)
	if err != nil || bytes.Count(logAfterDeselection, []byte("unregister ")) != 1 {
		t.Fatalf("deselection host unregister count = %s, %v", logAfterDeselection, err)
	}

	packagesDir := filepath.Join(env.home, ".local", "state", "agent-marketplace", "packages")
	unownedPath := filepath.Join(packagesDir, strings.Repeat("e", 64))
	if err := os.MkdirAll(unownedPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeRegisterInventory(t, inventory, "sample", unownedPath); err != nil {
		t.Fatal(err)
	}
	env.WriteFile("/root/.agents/config.yaml", updatedConfig)
	beforeCollisionLog, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	collision := env.RunAMWithEnv(commandEnv, "sync")
	if collision.ExitCode == 0 || !strings.Contains(collision.Combined, "target.register.unowned-collision") {
		t.Fatalf("unowned same-ID registration = %+v", collision)
	}
	if after := readRegisterInventory(t, inventory); len(after.Items) != 1 ||
		after.Items[0].Path != unownedPath {
		t.Fatalf("unowned registration changed: %#v", after)
	}
	afterCollisionLog, err := os.ReadFile(log)
	if err != nil || bytes.Count(afterCollisionLog, []byte("register ")) !=
		bytes.Count(beforeCollisionLog, []byte("register ")) {
		t.Fatalf("collision invoked register: %s, %v", afterCollisionLog, err)
	}

	if err := os.WriteFile(inventory, []byte("{\"items\":[]}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	reinstalled := env.RunAMWithEnv(commandEnv, "sync")
	if reinstalled.ExitCode != 0 {
		t.Fatalf("reinstall after clearing collision failed (exit %d):\n%s", reinstalled.ExitCode, reinstalled.Combined)
	}
	inventoryBeforeDisable, err := os.ReadFile(inventory)
	if err != nil {
		t.Fatal(err)
	}
	logBeforeDisable, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	disable := env.RunAMWithEnv(commandEnv, "target", "disable", "example-app")
	env.AssertExitCode(disable, 0)
	inventoryAfterDisable, err := os.ReadFile(inventory)
	if err != nil || !bytes.Equal(inventoryBeforeDisable, inventoryAfterDisable) {
		t.Fatalf("target disable changed host inventory: %v", err)
	}
	logAfterDisable, err := os.ReadFile(log)
	if err != nil || bytes.Count(logAfterDisable, []byte("unregister ")) !=
		bytes.Count(logBeforeDisable, []byte("unregister ")) {
		t.Fatalf("target disable invoked unregister: %s, %v", logAfterDisable, err)
	}
	disabledSync := env.RunAMWithEnv(commandEnv, "sync")
	if disabledSync.ExitCode != 0 {
		t.Fatalf("sync after target disable failed (exit %d):\n%s", disabledSync.ExitCode, disabledSync.Combined)
	}
	enableAgain := env.RunAMWithEnv(commandEnv, "target", "enable", "example-app")
	env.AssertExitCode(enableAgain, 0)
	profileRemoved := strings.Replace(updatedConfig,
		fmt.Sprintf("      - register-source/target-profile/example-app: {revision: %q}\n", profileRevision), "", 1)
	env.WriteFile("/root/.agents/config.yaml", profileRemoved)
	beforeProfileRemovalLog, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	_ = env.RunAMWithEnv(commandEnv, "sync")
	afterProfileRemovalLog, err := os.ReadFile(log)
	if err != nil || bytes.Count(afterProfileRemovalLog, []byte("unregister ")) !=
		bytes.Count(beforeProfileRemovalLog, []byte("unregister ")) {
		t.Fatalf("profile removal invoked unregister: %s, %v", afterProfileRemovalLog, err)
	}
	env.WriteFile("/root/.agents/config.yaml", updatedConfig)
	disableAgain := env.RunAMWithEnv(commandEnv, "target", "disable", "example-app")
	env.AssertExitCode(disableAgain, 0)
	owned := readRegisterOwnership(t, ownershipPath)
	if len(owned) != 1 || owned[0].RegistrationID != "sample" ||
		owned[0].Path != readRegisterInventory(t, inventory).Items[0].Path {
		t.Fatalf("ownership after disable and profile removal = %#v", owned)
	}
	logBeforeNoninteractiveRetirement, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"target", "retire", approval.Binding.InstallationID},
		{"target", "retire", approval.Binding.InstallationID, "--yes"},
	} {
		refused := env.RunAMWithEnv(commandEnv, args...)
		if refused.ExitCode == 0 || !strings.Contains(refused.Combined, "target.confirmation-required") {
			t.Fatalf("non-interactive retirement %v = %+v, want target.confirmation-required", args, refused)
		}
	}
	if got, err := os.ReadFile(log); err != nil || !bytes.Equal(got, logBeforeNoninteractiveRetirement) {
		t.Fatalf("non-interactive retirement invoked host command: %s, %v", got, err)
	}
	if owned := readRegisterOwnership(t, ownershipPath); len(owned) != 1 {
		t.Fatalf("non-interactive retirement changed ownership: %#v", owned)
	}
	placeFileBeforeRetirement := captureRegisterFile(t, placeFilePath)
	if !placeFileBeforeRetirement.exists || string(placeFileBeforeRetirement.bytes) != "place payload\n" {
		t.Fatalf("place package file before retirement = %q", placeFileBeforeRetirement.bytes)
	}
	ownershipBeforeRetirement := captureRegisterFile(t, ownershipPath)
	inventoryBeforeRetirement := captureRegisterFile(t, inventory)
	logBeforeRetirement := captureRegisterFile(t, log)
	if err := writeRegisterInventory(t, inventory, "sample", "/external/replacement"); err != nil {
		t.Fatal(err)
	}
	refusedRetirement, retirementTerminal, retirementErr := runTargetPlaceConfirmationWithExitError(
		t, env, commandEnv, "target", "retire", approval.Binding.InstallationID,
	)
	retirementOutput := append(refusedRetirement, retirementTerminal...)
	if retirementErr == nil || !bytes.Contains(retirementOutput, []byte("target.register.inventory-mismatch")) {
		t.Errorf("retirement with externally replaced register path = %s, %v", retirementOutput, retirementErr)
	}
	logAfterRetirementRefusal := captureRegisterFile(t, log)
	if bytes.Count(logAfterRetirementRefusal.bytes, []byte("unregister ")) !=
		bytes.Count(logBeforeRetirement.bytes, []byte("unregister ")) {
		t.Fatalf("mismatched retirement invoked unregister: %s", logAfterRetirementRefusal.bytes)
	}
	if placeAfterRetirementRefusal := captureRegisterFile(t, placeFilePath); !sameRegisterFile(placeAfterRetirementRefusal, placeFileBeforeRetirement) {
		t.Fatalf("mismatched retirement changed place package file: %q", placeAfterRetirementRefusal.bytes)
	}
	if ownershipAfterRetirementRefusal := captureRegisterFile(t, ownershipPath); !sameRegisterFile(ownershipAfterRetirementRefusal, ownershipBeforeRetirement) {
		t.Fatalf("mismatched retirement changed ownership: %s", ownershipAfterRetirementRefusal.bytes)
	}
	if err := os.WriteFile(inventory, inventoryBeforeRetirement.bytes, inventoryBeforeRetirement.mode); err != nil {
		t.Fatal(err)
	}
	retired := runTargetPlaceConfirmation(t, env, commandEnv, "target", "retire", approval.Binding.InstallationID)
	if !bytes.Contains(retired, []byte("Retired "+approval.Binding.InstallationID)) {
		t.Fatalf("retirement output omitted installation ID:\n%s", retired)
	}
	if after := readRegisterInventory(t, inventory); len(after.Items) != 0 {
		t.Fatalf("retirement inventory = %#v, want empty", after)
	}
	argvAfterRetirement, err := os.ReadFile(argvLog)
	if err != nil || !bytes.Contains(argvAfterRetirement, []byte("unregister\x00sample\x00\x00")) {
		t.Fatalf("unregister command argv = %q, %v", argvAfterRetirement, err)
	}
	if owned := readRegisterOwnership(t, ownershipPath); len(owned) != 0 {
		t.Fatalf("ownership after retirement = %#v, want no register records", owned)
	}
	if _, err := os.Lstat(placeFilePath); !os.IsNotExist(err) {
		t.Fatalf("place package file after retirement = %v, want absent", err)
	}
	var ownershipAfterRetirement struct {
		PlacePackages    []json.RawMessage `json:"place_packages"`
		RegisterPackages []json.RawMessage `json:"register_packages"`
	}
	ownershipBytesAfterRetirement, err := os.ReadFile(ownershipPath)
	if err != nil || json.Unmarshal(ownershipBytesAfterRetirement, &ownershipAfterRetirement) != nil ||
		len(ownershipAfterRetirement.PlacePackages) != 0 || len(ownershipAfterRetirement.RegisterPackages) != 0 {
		t.Fatalf("ownership after retirement = %s, %v", ownershipBytesAfterRetirement, err)
	}
}

func readRegisterOwnership(t *testing.T, path string) []struct {
	RegistrationID string `json:"registration_id"`
	Path           string `json:"path"`
} {
	t.Helper()
	var record struct {
		RegisterPackages []struct {
			RegistrationID string `json:"registration_id"`
			Path           string `json:"path"`
		} `json:"register_packages"`
	}
	raw, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(raw, &record) != nil {
		t.Fatalf("read register ownership %s = %s, %v", path, raw, err)
	}
	return record.RegisterPackages
}

type registerFileSnapshot struct {
	bytes  []byte
	mode   os.FileMode
	exists bool
}

func captureRegisterFile(t *testing.T, path string) registerFileSnapshot {
	t.Helper()
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return registerFileSnapshot{}
	}
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	return registerFileSnapshot{bytes: raw, mode: info.Mode().Perm(), exists: true}
}

func sameRegisterFile(left, right registerFileSnapshot) bool {
	return left.exists == right.exists && left.mode == right.mode && bytes.Equal(left.bytes, right.bytes)
}

func pendingRegisterJournal(t *testing.T, home string) (string, registerFileSnapshot) {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(home, ".local", "state", "agent-marketplace", "dependencies", ".dependencytxn-*.json"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("pending register journal paths = %v, %v", paths, err)
	}
	snapshot := captureRegisterFile(t, paths[0])
	if !snapshot.exists {
		t.Fatalf("pending register journal %s is absent", paths[0])
	}
	return paths[0], snapshot
}

func latestRegisterPackageDigest(t *testing.T, endpoint, resourceID, kind, name string) string {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
		endpoint+"/api/v1/resources/"+url.PathEscape(resourceID)+"/"+url.PathEscape(kind)+"/"+url.PathEscape(name), nil)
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
		t.Fatalf("latest updated package status/body = %d/%s (%v)", response.StatusCode, raw, err)
	}
	var latest struct {
		ContentDigest string `json:"content_digest"`
	}
	if err := json.Unmarshal(raw, &latest); err != nil || !strings.HasPrefix(latest.ContentDigest, "sha256:") {
		t.Fatalf("decode updated package identity: %v, %s", err, raw)
	}
	return latest.ContentDigest
}

func updateRegisterFixture(t *testing.T, env *Env) error {
	t.Helper()
	repo := filepath.Join(env.repos, "register-update")
	run := func(args ...string) error {
		cmd := exec.Command("git", args...)
		cmd.Env = env.subprocessEnv()
		output, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("git %v: %w\n%s", args, err, output)
		}
		return nil
	}
	if err := run("clone", filepath.Join(env.repos, "register-e2e.git"), repo); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(repo, "packages", "example-app", "extension", "sample", "payload", "registration.json"),
		[]byte("{\"id\":\"sample\",\"revision\":2}"), 0o600); err != nil {
		return err
	}
	sidecarPath := filepath.Join(repo, "packages", "example-app", "extension", "sample", "agent-marketplace.yaml")
	sidecar, err := os.ReadFile(sidecarPath)
	if err != nil {
		return err
	}
	if err := os.WriteFile(sidecarPath, []byte(strings.Replace(
		string(sidecar), "destination_path: registration.json", "destination_path: registration-v2.json", 1,
	)), 0o600); err != nil {
		return err
	}
	if err := run("-C", repo, "add", "."); err != nil {
		return err
	}
	if err := run("-C", repo, "-c", "user.name=E2E Test", "-c", "user.email=e2e@test.local",
		"commit", "-m", "update register package"); err != nil {
		return err
	}
	return run("-C", repo, "push", "origin", "main")
}

func readRegisterInventory(t *testing.T, path string) struct {
	Items []struct {
		ID   string `json:"id"`
		Path string `json:"path"`
	} `json:"items"`
} {
	t.Helper()
	var inventory struct {
		Items []struct {
			ID   string `json:"id"`
			Path string `json:"path"`
		} `json:"items"`
	}
	raw, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(raw, &inventory) != nil {
		t.Fatalf("read inventory %s = %s, %v", path, raw, err)
	}
	return inventory
}

func writeRegisterInventory(t *testing.T, path, id, livePath string) error {
	t.Helper()
	raw := []byte(fmt.Sprintf("{\"items\":[{\"id\":%q,\"path\":%q}]}\n", id, livePath))
	return os.WriteFile(path, raw, 0o600)
}
