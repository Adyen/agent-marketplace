package dependencytxn

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"github.com/Adyen/agent-marketplace/internal/rootkey"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
)

type registerTestOwnershipRecord struct {
	Version          int                        `json:"version"`
	CanonicalRoot    string                     `json:"canonical_root"`
	RootKey          string                     `json:"root_key"`
	Generation       uint64                     `json:"generation"`
	UpdatedAt        string                     `json:"updated_at"`
	Files            map[string]any             `json:"files"`
	RegisterPackages []registerTestInstallation `json:"register_packages,omitempty"`
}

type registerTestInstallation struct {
	InstallationID string                `json:"installation_id"`
	RegistrationID string                `json:"registration_id"`
	MarketplaceID  string                `json:"marketplace_id"`
	RegistryID     string                `json:"registry_id"`
	Kind           string                `json:"kind"`
	Name           string                `json:"name"`
	Binding        targetprofile.Binding `json:"binding"`
	GenerationKey  string                `json:"generation_key"`
	Path           string                `json:"path"`
}

const registerTxnProfileYAML = `apiVersion: agent-marketplace.io/target-profile/v1
id: register-app
label: Register fixture
platforms: [macos, linux]
roots: {user: {override: REGISTER_APP_HOME, default: {macos: {base: home, path: .config/register-app}, linux: {base: home, path: .config/register-app}}, allowed_bases: [home]}}
host: {executable: host}
kinds:
  plugin:
    deliver: register
    identity: {file: registration.json, format: json, field: id}
    register: [host, register, --id, "{id}", --path, "{path}"]
    unregister: [host, unregister, "{id}"]
    inventory: {command: [host, inventory], items: items, id: id, path: path}
`

type registerTxnFixture struct {
	root, stateRoot, stateDir string
	inventory, log, mode      string
	intent                    RegisterIntent
}

func newRegisterTxnFixture(t *testing.T, livePath, desiredPath, mode string) registerTxnFixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "target")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	stateRoot := filepath.Join(base, "state", "agent-marketplace")
	t.Setenv("XDG_STATE_HOME", filepath.Dir(stateRoot))
	if err := os.MkdirAll(stateRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if livePath != "" && !filepath.IsAbs(livePath) {
		livePath = filepath.Join(stateRoot, livePath)
	}
	if !filepath.IsAbs(desiredPath) {
		desiredPath = filepath.Join(stateRoot, desiredPath)
	}
	inventory := filepath.Join(base, "inventory.json")
	if livePath == "" {
		if err := os.WriteFile(inventory, []byte("{\"items\":[]}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	} else if err := writeRegisterInventory(inventory, "sample", livePath); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(base, "host.log")
	modePath := filepath.Join(base, "host.mode")
	if err := os.WriteFile(modePath, []byte(mode), 0o600); err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(base, "host")
	script := "#!/bin/sh\n" +
		"set -eu\n" +
		"printf '%s\\n' \"$*\" >> " + registerShellQuote(logPath) + "\n" +
		"case \"$1\" in\n" +
		"inventory) cat " + registerShellQuote(inventory) + " ;;\n" +
		"register)\n" +
		"  if [ \"$(cat " + registerShellQuote(modePath) + ")\" = fail ]; then exit 17; fi\n" +
		"  if [ \"$(cat " + registerShellQuote(modePath) + ")\" = unexpected ]; then\n" +
		"    printf '{\"items\":[{\"id\":\"%s\",\"path\":\"/outside/plugin\"}]}\\n' \"$3\" > " + registerShellQuote(inventory) + "\n" +
		"  else\n" +
		"    printf '{\"items\":[{\"id\":\"%s\",\"path\":\"%s\"}]}\\n' \"$3\" \"$5\" > " + registerShellQuote(inventory) + "\n" +
		"  fi\n" +
		"  ;;\n" +
		"unregister) printf '{\"items\":[]}\\n' > " + registerShellQuote(inventory) + " ;;\n" +
		"*) exit 91 ;;\n" +
		"esac\n"
	if err := os.WriteFile(executable, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(script))
	profileBytes := []byte(registerTxnProfileYAML)
	profileSum := sha256.Sum256(profileBytes)
	identity := targetprofile.Identity{
		TargetID: "register-app", SourceID: "builtin:agent-marketplace",
		RevisionDigest: "sha256:" + hex.EncodeToString(profileSum[:]),
	}
	t.Setenv("HOME", base)
	t.Setenv("REGISTER_APP_HOME", root)
	profile, err := targetprofile.Parse(profileBytes, identity)
	if err != nil {
		t.Fatal(err)
	}
	environment, err := targetprofile.CurrentApprovalEnvironment(stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	environment = environment.ForProfile(profile)
	canonicalRoot, usedOverride, err := targetprofile.ResolvePlaceRoot(profile, identity, environment)
	if err != nil || canonicalRoot != root || !usedOverride {
		t.Fatalf("resolve fixture approval root = %q, override %t, %v", canonicalRoot, usedOverride, err)
	}
	binding := targetprofile.ApprovalBinding{
		OS: environment.Platform, CanonicalRoot: canonicalRoot, CanonicalStateRoot: stateRoot,
		StateRootKey: rootkey.ForCanonicalRoot(stateRoot), Profile: identity,
		UsedOverride: usedOverride,
		CommandRoles: []string{"inventory", "register", "unregister"},
		Executable: targetprofile.ExecutableBinding{
			CanonicalPath: executable, SHA256: "sha256:" + hex.EncodeToString(sum[:]),
		},
	}
	if err := targetprofile.RecordApproval(binding); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(stateRoot, "dependencies")
	ownerPath := filepath.Join(stateRoot, "ownership", rootkey.ForCanonicalRoot(root), "state.json")
	marketplaceID, registryID := "test-marketplace", "test-registry"
	var expected Generation
	var expectedMode os.FileMode
	registrationBytes := []byte(`{"id":"sample"}`)
	if err := os.MkdirAll(desiredPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(desiredPath, "registration.json"), registrationBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	profileBinding, err := targetprofile.BuildBinding(identity, []targetprofile.PackageFile{{
		SourcePath: "registration.json", DestinationPath: "registration.json",
		Mode: 0o644, Bytes: registrationBytes,
	}})
	if err != nil {
		t.Fatal(err)
	}
	installationID := registerTestInstallationID(identity.TargetID, root, stateRoot)
	ownershipBytes := registerTestOwnershipBytes(t, root, registerTestInstallation{
		InstallationID: installationID, RegistrationID: "sample", MarketplaceID: marketplaceID,
		RegistryID: registryID, Kind: "register-app/plugin", Name: "sample", Binding: profileBinding,
		GenerationKey: strings.Repeat("d", 64), Path: desiredPath,
	})
	if livePath != "" {
		prior := registerTestOwnershipBytes(t, root, registerTestInstallation{
			InstallationID: installationID, RegistrationID: "sample", MarketplaceID: marketplaceID,
			RegistryID: registryID, Kind: "register-app/plugin", Name: "sample", Binding: profileBinding,
			GenerationKey: strings.Repeat("c", 64), Path: livePath,
		})
		if err := os.MkdirAll(filepath.Dir(ownerPath), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(ownerPath, prior, 0o600); err != nil {
			t.Fatal(err)
		}
		expected = Generation{Exists: true, Digest: Digest(prior)}
		expectedMode = 0o600
	}
	intent := RegisterIntent{
		TargetRoot: root, InstallationID: installationID,
		RegistrationID: "sample", Transition: "install",
		Approval:     binding,
		PreviousPath: livePath, DesiredPath: desiredPath,
		DesiredGenerationKey: strings.Repeat("d", 64),
		ProfileBytes:         profileBytes, KindName: "plugin",
		PackageMarketplaceID: marketplaceID, PackageRegistryID: registryID,
		PackageKind: "register-app/plugin", PackageName: "sample", PackageBinding: profileBinding,
		Ownership: DesiredFile{Path: ownerPath, Expected: expected, ExpectedMode: expectedMode, Bytes: ownershipBytes, Mode: 0o600},
	}
	selectionPath := filepath.Join(base, "selection.yaml")
	selectionBytes := []byte("selected: true\n")
	if err := os.WriteFile(selectionPath, selectionBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	intent.ReadAssertions = []ReadAssertion{{
		Path: selectionPath, RequestedPath: selectionPath,
		Expected: Generation{Exists: true, Digest: Digest(selectionBytes)},
	}}
	if livePath != "" {
		intent.Transition = "upgrade"
		intent.PreviousGenerationKey = strings.Repeat("c", 64)
	}
	return registerTxnFixture{
		root: root, stateRoot: stateRoot, stateDir: stateDir, inventory: inventory,
		log: logPath, mode: modePath, intent: intent,
	}
}

func registerTestInstallationID(targetID, root, stateRoot string) string {
	sum := sha256.Sum256([]byte("agent-marketplace/place-installation/v1\x00" +
		targetID + "\x00" + root + "\x00" + stateRoot))
	return hex.EncodeToString(sum[:])
}

func registerTestOwnershipBytes(t *testing.T, root string, installations ...registerTestInstallation) []byte {
	t.Helper()
	raw, err := json.Marshal(registerTestOwnershipRecord{
		Version: 1, CanonicalRoot: root, RootKey: rootkey.ForCanonicalRoot(root),
		Generation: 1, UpdatedAt: "2026-12-01T00:00:00Z", Files: map[string]any{},
		RegisterPackages: installations,
	})
	if err != nil {
		t.Fatal(err)
	}
	return append(raw, '\n')
}

func writeRegisterInventory(path, id, livePath string) error {
	return os.WriteFile(path, []byte(fmt.Sprintf(
		"{\"items\":[{\"id\":%q,\"path\":%q}]}\n", id, livePath,
	)), 0o600)
}

func registerShellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func registerHostLog(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// spec: target-profile-register/unowned-same-id-registration-pointing-under-the-package-store-is-not-adopted
func TestRegisterNeverAdoptsStorePathAlone(t *testing.T) {
	desired := filepath.Join("packages", strings.Repeat("d", 64))
	unowned := filepath.Join("packages", strings.Repeat("e", 64))
	fixture := newRegisterTxnFixture(t, unowned, desired, "success")
	if err := os.Remove(fixture.intent.Ownership.Path); err != nil {
		t.Fatal(err)
	}
	fixture.intent.PreviousPath = ""
	fixture.intent.PreviousGenerationKey = ""
	fixture.intent.Transition = "install"
	fixture.intent.Ownership.Expected = Generation{}
	fixture.intent.Ownership.ExpectedMode = 0
	before := registerHostLog(t, fixture.log)
	err := CommitRegister(context.Background(), fixture.stateDir, fixture.intent)
	if err == nil || !strings.Contains(err.Error(), "target.register.unowned-collision") {
		t.Fatalf("unowned package-store registration error = %v", err)
	}
	after := registerHostLog(t, fixture.log)
	if strings.Count(after, "register ") != strings.Count(before, "register ") {
		t.Fatalf("unowned registration invoked register: %s", after)
	}
	if err := CheckPending(fixture.stateDir); err != nil {
		t.Fatalf("unowned collision wrote a transaction journal: %v", err)
	}
}

// spec: backup-recovery/interrupted-register-transition-recovers-without-duplicating-host-commands-or-losing-evidence
func TestRegisterRefusesWithoutRetryAuthority(t *testing.T) {
	desired := filepath.Join("packages", strings.Repeat("d", 64))
	fixture := newRegisterTxnFixture(t, "", desired, "success")
	fixture.intent.ReadAssertions = nil

	err := CommitRegister(context.Background(), fixture.stateDir, fixture.intent)
	if err == nil || !strings.Contains(err.Error(), "target.register.retry-authority-unavailable") {
		t.Fatalf("register without retry authority error = %v", err)
	}
	if got := registerHostLog(t, fixture.log); got != "" {
		t.Fatalf("register without retry authority invoked host commands: %q", got)
	}
	if _, err := os.Lstat(fixture.intent.Ownership.Path); !os.IsNotExist(err) {
		t.Fatalf("register without retry authority wrote ownership: %v", err)
	}
	if err := CheckPending(fixture.stateDir); err != nil {
		t.Fatalf("register without retry authority wrote a journal: %v", err)
	}
}

// Register transitions share one live-inventory preflight before mutation.
// spec: backup-recovery/interrupted-register-transition-recovers-without-duplicating-host-commands-or-losing-evidence
func TestRegisterRefusesUnavailableInventory(t *testing.T) {
	previous := filepath.Join("packages", strings.Repeat("c", 64))
	desired := filepath.Join("packages", strings.Repeat("d", 64))
	tests := []struct {
		name        string
		diagnostic  string
		unavailable bool
	}{
		{
			name:        "unavailable",
			diagnostic:  "target.register.inventory-unavailable",
			unavailable: true,
		},
		{
			name:       "invalid",
			diagnostic: "target.register.inventory-invalid",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newRegisterTxnFixture(t, previous, desired, "success")
			ownerBefore, err := os.ReadFile(fixture.intent.Ownership.Path)
			if err != nil {
				t.Fatal(err)
			}
			if test.unavailable {
				if err := os.Rename(fixture.inventory, fixture.inventory+".unavailable"); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(fixture.inventory, []byte("{invalid json}\n"), 0o600); err != nil {
				t.Fatal(err)
			}

			err = CommitRegister(context.Background(), fixture.stateDir, fixture.intent)
			if err == nil || !strings.Contains(err.Error(), test.diagnostic) {
				t.Fatalf("register with %s inventory error = %v", test.name, err)
			}
			if got := registerHostLog(t, fixture.log); got != "inventory\n" {
				t.Fatalf("register with %s inventory host log = %q, want inventory preflight only", test.name, got)
			}
			if err := CheckPending(fixture.stateDir); err != nil {
				t.Fatalf("register with %s inventory wrote a journal: %v", test.name, err)
			}
			ownerAfter, err := os.ReadFile(fixture.intent.Ownership.Path)
			if err != nil || Digest(ownerAfter) != Digest(ownerBefore) {
				t.Fatalf("register with %s inventory changed ownership: %v", test.name, err)
			}
		})
	}
}

// spec: target-profile-register/failed-upgrade-leaving-previous-generation-stays-pending-for-recovery
func TestRegisterPreviousDesiredStateRecovery(t *testing.T) {
	previous := filepath.Join("packages", strings.Repeat("c", 64))
	desired := filepath.Join("packages", strings.Repeat("d", 64))
	fixture := newRegisterTxnFixture(t, previous, desired, "fail")
	if err := CommitRegister(context.Background(), fixture.stateDir, fixture.intent); err == nil {
		t.Fatal("failed host upgrade unexpectedly committed")
	}
	if err := CheckPending(fixture.stateDir); err == nil {
		t.Fatal("failed host upgrade did not leave a recovery journal")
	}
	if owner, err := os.ReadFile(fixture.intent.Ownership.Path); err != nil ||
		Digest(owner) != fixture.intent.Ownership.Expected.Digest {
		t.Fatalf("pending upgrade ownership did not retain previous state: %v", err)
	}
	if registration, err := os.ReadFile(filepath.Join(fixture.intent.DesiredPath, "registration.json")); err != nil ||
		!bytes.Equal(registration, []byte(`{"id":"sample"}`)) {
		t.Fatalf("pending upgrade desired registration = %q, %v", registration, err)
	}
	if err := os.WriteFile(fixture.mode, []byte("success"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Recover(context.Background(), fixture.stateDir); err != nil {
		t.Fatalf("recover previous register state: %v", err)
	}
	owner, err := os.ReadFile(fixture.intent.Ownership.Path)
	if err != nil || !bytes.Equal(owner, fixture.intent.Ownership.Bytes) {
		t.Fatalf("recovered ownership = %q, %v", owner, err)
	}
	raw, err := os.ReadFile(fixture.inventory)
	if err != nil || !strings.Contains(string(raw), desired) {
		t.Fatalf("recovered inventory = %s, %v", raw, err)
	}
	if err := CheckPending(fixture.stateDir); err != nil {
		t.Fatalf("recovered journal remains pending: %v", err)
	}
}

// spec: target-profile-register/read-only-commands-refuse-a-pending-register-journal-without-replay
func TestReadOnlyRegisterRecoveryDoesNotReplay(t *testing.T) {
	desired := filepath.Join("packages", strings.Repeat("d", 64))
	fixture := newRegisterTxnFixture(t, "", desired, "success")
	crash := fmt.Errorf("injected interruption")
	err := CommitRegister(context.Background(), fixture.stateDir, fixture.intent,
		WithFaultHook(func(point FaultPoint) error {
			if point.Stage == FaultRegisterBeforeCommand {
				return crash
			}
			return nil
		}),
	)
	if err == nil || !strings.Contains(err.Error(), crash.Error()) {
		t.Fatalf("interrupted register transition = %v", err)
	}
	before := registerHostLog(t, fixture.log)
	if err := CheckPending(fixture.stateDir); err == nil {
		t.Fatal("read-only pending check succeeded")
	}
	after := registerHostLog(t, fixture.log)
	if after != before {
		t.Fatalf("read-only pending check invoked host: before %q, after %q", before, after)
	}
	if raw, err := os.ReadFile(fixture.inventory); err != nil || strings.Contains(string(raw), desired) {
		t.Fatalf("read-only pending check changed host inventory: %s, %v", raw, err)
	}
}

// spec: target-profile-register/unexpected-live-inventory-path-halts-transition-without-retry-or-rollback
func TestUnexpectedInventoryPathStaysPending(t *testing.T) {
	desired := filepath.Join("packages", strings.Repeat("d", 64))
	fixture := newRegisterTxnFixture(t, "", desired, "unexpected")
	err := CommitRegister(context.Background(), fixture.stateDir, fixture.intent)
	if err == nil || !strings.Contains(err.Error(), "target.register.unexpected-inventory-path") {
		t.Fatalf("unexpected inventory transition = %v", err)
	}
	before := registerHostLog(t, fixture.log)
	if err := Recover(context.Background(), fixture.stateDir); err == nil ||
		!strings.Contains(err.Error(), "target.register.unexpected-inventory-path") {
		t.Fatalf("recover unexpected inventory = %v", err)
	}
	after := registerHostLog(t, fixture.log)
	if strings.Count(before, "register ") != 1 || strings.Count(after, "register ") != 1 ||
		strings.Contains(after, "unregister ") {
		t.Fatalf("unexpected-path recovery retried or unregistered: before %q, after %q", before, after)
	}
	if err := CheckPending(fixture.stateDir); err == nil {
		t.Fatal("unexpected inventory path cleared its journal")
	}
}

func TestRegisterOwnershipIsCheckedBeforeHostMutation(t *testing.T) {
	previous := filepath.Join("packages", strings.Repeat("c", 64))
	desired := filepath.Join("packages", strings.Repeat("d", 64))
	t.Run("missing previous ownership", func(t *testing.T) {
		fixture := newRegisterTxnFixture(t, previous, desired, "success")
		if err := os.Remove(fixture.intent.Ownership.Path); err != nil {
			t.Fatal(err)
		}
		if err := CommitRegister(context.Background(), fixture.stateDir, fixture.intent); err == nil {
			t.Fatal("upgrade without previous ownership was accepted")
		}
		if got := registerHostLog(t, fixture.log); strings.Contains(got, "register ") {
			t.Fatalf("upgrade without previous ownership invoked register: %s", got)
		}
	})
	t.Run("unrelated participant", func(t *testing.T) {
		fixture := newRegisterTxnFixture(t, previous, desired, "success")
		fixture.intent.Ownership.Path = filepath.Join(fixture.root, ".agent-marketplace-owner.json")
		if err := CommitRegister(context.Background(), fixture.stateDir, fixture.intent); err == nil {
			t.Fatal("unrelated ownership path was accepted")
		}
		if got := registerHostLog(t, fixture.log); strings.Contains(got, "register ") {
			t.Fatalf("unrelated ownership path invoked register: %s", got)
		}
	})
}

func TestRegisterRecoveryRechecksOwnershipBeforeRetry(t *testing.T) {
	previous := filepath.Join("packages", strings.Repeat("c", 64))
	desired := filepath.Join("packages", strings.Repeat("d", 64))
	for _, edit := range []string{"missing", "edited"} {
		t.Run(edit, func(t *testing.T) {
			fixture := newRegisterTxnFixture(t, previous, desired, "fail")
			stop := errors.New("stop before host command")
			err := CommitRegister(context.Background(), fixture.stateDir, fixture.intent, WithFaultHook(func(point FaultPoint) error {
				if point.Stage == FaultRegisterBeforeCommand {
					return stop
				}
				return nil
			}))
			if !errors.Is(err, stop) {
				t.Fatalf("interrupted transaction error = %v", err)
			}
			before := registerHostLog(t, fixture.log)
			if edit == "missing" {
				if err := os.Remove(fixture.intent.Ownership.Path); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(fixture.intent.Ownership.Path, []byte("{\"edited\":true}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(fixture.mode, []byte("success"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := Recover(context.Background(), fixture.stateDir); err == nil {
				t.Fatal("recovery accepted changed ownership")
			}
			after := registerHostLog(t, fixture.log)
			if strings.Count(after, "register ") != strings.Count(before, "register ") {
				t.Fatalf("recovery retried register after ownership changed: before %q, after %q", before, after)
			}
			if err := CheckPending(fixture.stateDir); err == nil {
				t.Fatal("changed ownership cleared the pending journal")
			}
		})
	}
}

// spec: target-profile-register/recovery-completes-committed-ownership-when-desired-path-is-already-live
func TestRegisterOwnershipPublicationRecoversFromOneJournal(t *testing.T) {
	desired := filepath.Join("packages", strings.Repeat("d", 64))
	fixture := newRegisterTxnFixture(t, "", desired, "success")
	stop := errors.New("stop after ownership publication")
	err := CommitRegister(context.Background(), fixture.stateDir, fixture.intent, WithFaultHook(func(point FaultPoint) error {
		if point.Stage == FaultAfterPublish && point.Path == fixture.intent.Ownership.Path {
			return stop
		}
		return nil
	}))
	if !errors.Is(err, stop) {
		t.Fatalf("interrupted register ownership publication = %v", err)
	}
	journals, err := os.ReadDir(fixture.stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(journals) != 1 || !isJournalEntry(journals[0]) {
		t.Fatalf("pending register journal entries = %#v", journals)
	}
	before := registerHostLog(t, fixture.log)
	if strings.Count(before, "register ") != 1 {
		t.Fatalf("host register calls before recovery = %q", before)
	}
	syncFailure := errors.New("sync ownership parent")
	err = Recover(context.Background(), fixture.stateDir, func(o *options) {
		o.syncPruneParent = func(*fsboundary.Dir) error { return syncFailure }
	})
	if !errors.Is(err, syncFailure) {
		t.Fatalf("recover published ownership after parent sync failure = %v", err)
	}
	journals, err = os.ReadDir(fixture.stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(journals) != 1 || !isJournalEntry(journals[0]) {
		t.Fatalf("pending register journal after parent sync failure = %#v", journals)
	}
	if err := Recover(context.Background(), fixture.stateDir); err != nil {
		t.Fatalf("recover published ownership: %v", err)
	}
	after := registerHostLog(t, fixture.log)
	if strings.Count(after, "register ") != 1 {
		t.Fatalf("recovery repeated register: %q", after)
	}
	owner, err := os.ReadFile(fixture.intent.Ownership.Path)
	if err != nil || !bytes.Equal(owner, fixture.intent.Ownership.Bytes) {
		t.Fatalf("recovered ownership = %q, %v", owner, err)
	}
	if err := CheckPending(fixture.stateDir); err != nil {
		t.Fatalf("published ownership journal remains pending: %v", err)
	}
}
