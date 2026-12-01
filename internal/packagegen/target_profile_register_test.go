package packagegen

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/rootkey"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
)

// spec: target-profile-register/referenced-register-generation-is-retained-by-inventory-and-ownership-references
func TestRegisterGenerationRetainedByInventoryReferences(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", base)
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "xdg-state"))
	stateRoot, err := StateRoot()
	if err != nil {
		t.Fatal(err)
	}
	files := []targetprofile.PackageFile{{
		SourcePath: "payload/plugin.js", DestinationPath: "payload/plugin.js",
		Mode: 0o644, Bytes: []byte("export default true;\n"),
	}}
	profile := targetprofile.Identity{
		TargetID: "register-app", SourceID: "builtin:agent-marketplace",
		RevisionDigest: "sha256:" + strings.Repeat("a", 64),
	}
	binding, err := targetprofile.BuildBinding(profile, files)
	if err != nil {
		t.Fatal(err)
	}
	input := RegisterInput{Binding: binding, RegistrationID: "sample", Files: files}
	generation, err := PlanRegister(input)
	if err != nil {
		t.Fatal(err)
	}
	if generation.Path != filepath.Join(stateRoot, "packages", generation.Key) {
		t.Fatalf("register generation path = %q, key %q", generation.Path, generation.Key)
	}
	if err := WithPackagesLock(context.Background(), func() error {
		published, err := PublishRegisterUnderPackagesLock(input)
		if err == nil && published != generation {
			t.Fatalf("published generation = %#v, want %#v", published, generation)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}

	for _, targetRoot := range []string{
		filepath.Join(base, "first-target"),
		filepath.Join(base, "second-target"),
	} {
		if err := os.Mkdir(targetRoot, 0o700); err != nil {
			t.Fatal(err)
		}
		store, err := ownership.Open(targetRoot, ownership.WithStateRoot(stateRoot))
		if err != nil {
			t.Fatal(err)
		}
		snapshot, err := store.SnapshotState()
		if err != nil {
			t.Fatal(err)
		}
		installation := ownership.RegisterInstallation{
			InstallationID: targetprofile.InstallationID("register-app", targetRoot, stateRoot),
			RegistrationID: "sample",
			MarketplaceID:  "test-marketplace", RegistryID: "test-registry",
			Kind: "register-app/extension", Name: "sample", Binding: binding,
			GenerationKey: generation.Key, Path: generation.Path,
		}
		prepared, err := store.PrepareRegister(snapshot, ownership.RegisterProjection{
			Installations: []ownership.RegisterInstallation{installation},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(prepared.Path), 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := dependencytxn.Commit(context.Background(),
			filepath.Join(stateRoot, "dependencies"), []dependencytxn.DesiredFile{prepared}); err != nil {
			t.Fatal(err)
		}
	}

	removed, err := GarbageCollect(false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(generation.Path); err != nil {
		t.Fatalf("generation referenced by two installations was collected: %v (removed %v)", err, removed)
	}

	pendingProfile := []byte(`apiVersion: agent-marketplace.io/target-profile/v1
id: register-app
label: Register fixture
platforms: [macos, linux]
roots: {user: {override: REGISTER_APP_HOME, default: {macos: {base: home, path: .config/register-app}, linux: {base: home, path: .config/register-app}}, allowed_bases: [home]}}
host: {executable: host}
kinds:
  extension:
    deliver: register
    identity: {file: registration.json, format: json, field: id}
    register: [host, register, --id, "{id}", --path, "{path}"]
    unregister: [host, unregister, "{id}"]
    inventory: {command: [host, inventory], items: items, id: id, path: path}
`)
	pendingProfile = append(pendingProfile, []byte("\n#"+strings.Repeat("x", (3<<20)+511))...)
	profileDigest := sha256.Sum256(pendingProfile)
	pendingIdentity := targetprofile.Identity{
		TargetID: "register-app", SourceID: "builtin:agent-marketplace",
		RevisionDigest: "sha256:" + hex.EncodeToString(profileDigest[:]),
	}
	pendingFiles := []targetprofile.PackageFile{
		{SourcePath: "registration.json", DestinationPath: "registration.json", Mode: 0o644, Bytes: []byte(`{"id":"pending"}`)},
		{SourcePath: "payload/plugin.js", DestinationPath: "payload/plugin.js", Mode: 0o644, Bytes: []byte("pending\n")},
	}
	pendingBinding, err := targetprofile.BuildBinding(pendingIdentity, pendingFiles)
	if err != nil {
		t.Fatal(err)
	}
	pendingInput := RegisterInput{Binding: pendingBinding, RegistrationID: "pending", Files: pendingFiles}
	pendingGeneration, err := PlanRegister(pendingInput)
	if err != nil {
		t.Fatal(err)
	}
	if err := WithPackagesLock(context.Background(), func() error {
		_, err := PublishRegisterUnderPackagesLock(pendingInput)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	pendingRoot := filepath.Join(base, "pending-target")
	if err := os.Mkdir(pendingRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REGISTER_APP_HOME", pendingRoot)
	pendingOwner, err := ownership.Open(pendingRoot, ownership.WithStateRoot(stateRoot))
	if err != nil {
		t.Fatal(err)
	}
	pendingSnapshot, err := pendingOwner.SnapshotState()
	if err != nil {
		t.Fatal(err)
	}
	pendingFile, err := pendingOwner.PrepareRegister(pendingSnapshot, ownership.RegisterProjection{
		Installations: []ownership.RegisterInstallation{{
			InstallationID: targetprofile.InstallationID("register-app", pendingRoot, stateRoot),
			RegistrationID: "pending", MarketplaceID: "test-marketplace", RegistryID: "test-registry",
			Kind: "register-app/extension", Name: "pending", Binding: pendingBinding,
			GenerationKey: pendingGeneration.Key, Path: pendingGeneration.Path,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	hostPath := filepath.Join(base, "host")
	hostBytes := []byte("#!/bin/sh\nprintf '{\"items\":[]}\\n'\n")
	if err := os.WriteFile(hostPath, hostBytes, 0o700); err != nil {
		t.Fatal(err)
	}
	hostDigest := sha256.Sum256(hostBytes)
	parsedProfile, err := targetprofile.Parse(pendingProfile, pendingIdentity)
	if err != nil {
		t.Fatal(err)
	}
	environment, err := targetprofile.CurrentApprovalEnvironment(stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	environment = environment.ForProfile(parsedProfile)
	canonicalRoot, usedOverride, err := targetprofile.ResolvePlaceRoot(parsedProfile, pendingIdentity, environment)
	if err != nil || canonicalRoot != pendingRoot || !usedOverride {
		t.Fatalf("resolve pending approval root = %q, override %t, %v", canonicalRoot, usedOverride, err)
	}
	approval := targetprofile.ApprovalBinding{
		OS: environment.Platform, CanonicalRoot: canonicalRoot, CanonicalStateRoot: stateRoot,
		StateRootKey: rootkey.ForCanonicalRoot(stateRoot), Profile: pendingIdentity,
		UsedOverride: usedOverride,
		CommandRoles: []string{"inventory", "register", "unregister"},
		Executable: targetprofile.ExecutableBinding{
			CanonicalPath: hostPath, SHA256: "sha256:" + hex.EncodeToString(hostDigest[:]),
		},
	}
	if err := targetprofile.RecordApproval(approval); err != nil {
		t.Fatal(err)
	}
	selectionPath := filepath.Join(base, "selection.yaml")
	selectionBytes := []byte("selected: true\n")
	if err := os.WriteFile(selectionPath, selectionBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := dependencytxn.CommitRegister(context.Background(), filepath.Join(stateRoot, "dependencies"),
		dependencytxn.RegisterIntent{
			TargetRoot: pendingRoot, InstallationID: targetprofile.InstallationID("register-app", pendingRoot, stateRoot),
			RegistrationID: "pending", Transition: "install", Approval: approval,
			DesiredPath: pendingGeneration.Path, DesiredGenerationKey: pendingGeneration.Key,
			ProfileBytes: pendingProfile, KindName: "extension",
			PackageMarketplaceID: "test-marketplace", PackageRegistryID: "test-registry",
			PackageKind: "register-app/extension", PackageName: "pending", PackageBinding: pendingBinding,
			Ownership: pendingFile,
			ReadAssertions: []dependencytxn.ReadAssertion{{
				Path: selectionPath, RequestedPath: selectionPath,
				Expected: dependencytxn.Generation{Exists: true, Digest: dependencytxn.Digest(selectionBytes)},
			}},
		},
		dependencytxn.WithFaultHook(func(point dependencytxn.FaultPoint) error {
			if point.Stage == dependencytxn.FaultRegisterBeforeCommand {
				return errors.New("leave register journal pending")
			}
			return nil
		}),
	); err != nil {
		if err.Error() != "leave register journal pending" {
			t.Fatal(err)
		}
	} else {
		t.Fatal("register transaction did not stop with its journal pending")
	}
	if _, err := os.Stat(pendingGeneration.Path); err != nil {
		t.Fatalf("pending journal generation was collected: %v", err)
	}
	if _, err := GarbageCollect(false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(pendingGeneration.Path); err != nil {
		t.Fatalf("generation referenced only by a pending register journal was collected: %v", err)
	}
}
