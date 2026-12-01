package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/packagegen"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
)

const targetRegisterTestProfileYAML = `apiVersion: agent-marketplace.io/target-profile/v1
id: invented-app
label: Invented App
platforms: [macos, linux]
roots: {user: {override: INVENTED_APP_HOME, default: {macos: {base: home, path: .config/invented-app}, linux: {base: home, path: .config/invented-app}}, allowed_bases: [home]}}
host: {executable: target-register-fixture}
kinds:
  extension:
    deliver: register
    identity: {file: registration.json, format: json, field: id}
    register: [target-register-fixture, register, --id, "{id}", --path, "{path}"]
    unregister: [target-register-fixture, unregister, "{id}"]
    inventory: {command: [target-register-fixture, inventory], items: items, id: id, path: path}
`

// spec: target-profile-register/option-like-registration-id-is-refused-before-host-command-execution
func TestRegisterRejectsOptionLikeIdentity(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	identity := targetprofile.Identity{
		TargetID: "invented-app", SourceID: "builtin:agent-marketplace",
		RevisionDigest: "sha256:" + strings.Repeat("a", 64),
	}
	files := []targetprofile.PackageFile{{
		SourcePath: "registration.json", DestinationPath: "registration.json",
		Mode: 0o644, Bytes: []byte("{\"id\":\"--all\"}\n"),
	}}
	binding, err := targetprofile.BuildBinding(identity, files)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := packagegen.PlanRegister(packagegen.RegisterInput{
		Binding: binding, RegistrationID: "sample", Files: files,
	}); err != nil {
		t.Fatalf("safe registration ID control failed: %v", err)
	}
	_, err = packagegen.PlanRegister(packagegen.RegisterInput{
		Binding: binding, RegistrationID: "--all", Files: files,
	})
	if err == nil || !strings.Contains(err.Error(), "target.register.identity-invalid") {
		t.Fatalf("unsafe registration ID error = %v", err)
	}
	packages := filepath.Join(base, "state", "agent-marketplace", "packages")
	if _, err := os.Lstat(packages); !os.IsNotExist(err) {
		t.Fatalf("unsafe registration ID created package storage: %v", err)
	}
}

// spec: target-profile-register/inline-placeholder-concatenation-in-register-argv-refuses-at-profile-validation
func TestRegisterRejectsInlinePlaceholderConcatenation(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	profileBytes := []byte(strings.Replace(
		targetRegisterTestProfileYAML,
		"target-register-fixture, register, --id, \"{id}\", --path, \"{path}\"",
		"target-register-fixture, register, \"--id={id}\", --path, \"{path}\"",
		1,
	))
	sum := sha256.Sum256(profileBytes)
	identity := targetprofile.Identity{
		TargetID: "invented-app", SourceID: "builtin:agent-marketplace",
		RevisionDigest: "sha256:" + hex.EncodeToString(sum[:]),
	}
	_, err := targetprofile.Parse(profileBytes, identity)
	if err == nil || !strings.Contains(err.Error(), "target.register.argv-placeholder") {
		t.Fatalf("inline placeholder profile error = %v", err)
	}
}

func TestRegisterCommandsUseBoundExecutableToken(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	validProfile := []byte(targetRegisterTestProfileYAML)
	validSum := sha256.Sum256(validProfile)
	validIdentity := targetprofile.Identity{
		TargetID: "invented-app", SourceID: "builtin:agent-marketplace",
		RevisionDigest: "sha256:" + hex.EncodeToString(validSum[:]),
	}
	if _, err := targetprofile.Parse(validProfile, validIdentity); err != nil {
		t.Fatalf("bound executable profile control failed: %v", err)
	}
	profileBytes := []byte(strings.Replace(
		targetRegisterTestProfileYAML,
		"target-register-fixture, register",
		"other-host, register",
		1,
	))
	identity := targetprofile.Identity{
		TargetID: "invented-app", SourceID: "builtin:agent-marketplace",
		RevisionDigest: "sha256:" + strings.Repeat("a", 64),
	}
	sum := sha256.Sum256(profileBytes)
	identity.RevisionDigest = "sha256:" + hex.EncodeToString(sum[:])
	if _, err := targetprofile.Parse(profileBytes, identity); err == nil {
		t.Fatal("profile command using a different executable was accepted")
	}
}

// spec: target-profile-register/retirement-requires-a-recorded-installation-and-interactive-confirmation
func TestRetireRequiresRecordedInstallation(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	if err := os.MkdirAll(filepath.Join(base, "state", "agent-marketplace"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, err = pipeline.PrepareRegisterRetirement(t.Context(), strings.Repeat("f", 64))
	if err == nil || !strings.Contains(err.Error(), "target.register.installation-unavailable") {
		t.Fatalf("unknown register installation error = %v", err)
	}
}
