package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/targetprofile"
)

// spec: target-profile-import/curated-package-directory-validates-directly-with-target-dry-run
func TestTargetDryRunCuratedPackage(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	profile := []byte(strings.Replace(
		targetApproveProfileYAML,
		"kinds: {mod: {deliver: place, into: [mods/]}}",
		"aggregates: {keys: {file: keys.json, format: json, fragment: keys.json, containers: [global, \"mod:*\"], on_edit: cede}}\nkinds: {mod: {deliver: place, into: [mods/], aggregates: [keys]}}",
		1,
	))
	if bytes.Equal(profile, []byte(targetApproveProfileYAML)) {
		t.Fatal("aggregate profile fixture was not constructed")
	}
	fixture := newTargetDryRunFixture(t, profile, targetDryRunManifestYAML)
	packageDir := filepath.Join(fixture.root, "curated-package")
	payloadDir := filepath.Join(packageDir, "payload", "mods", "sample-links")
	if err := os.MkdirAll(payloadDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mainBytes := []byte("export const value = 7;\n")
	fragmentBytes := []byte(`{"global":{"sample":{"key":"alt+x"}}}`)
	const validRequirements = `  requires:
    - "invented-app/mod:sample-tabs"
    - {kind: invented-app/mod, name: sample-menu, registry: community, path: mods/sample-menu}
`
	sidecar := `adapter_id: invented-app
kind: invented-app/mod
name: sample-links
files:
  - source_path: mods/sample-links/main.js
    destination_path: mods/sample-links/main.js
fragments:
  - aggregate: keys
    source_path: keys.json
display_files: [README.md]
metadata:
` + validRequirements + `  manual_setup: ["Bind the sample key."]
`
	writeTargetDryRunFile(t, filepath.Join(packageDir, "agent-marketplace.yaml"), []byte(sidecar), 0o644)
	writeTargetDryRunFile(t, filepath.Join(payloadDir, "main.js"), mainBytes, 0o644)
	writeTargetDryRunFile(t, filepath.Join(packageDir, "payload", "keys.json"), fragmentBytes, 0o644)
	writeTargetDryRunFile(t, filepath.Join(packageDir, "README.md"), []byte("Curated package notes.\n"), 0o644)
	refreshTargetDryRunSnapshot(t, &fixture)

	stdout, stderr, err := executeTargetAuthorCommand(
		"resource", "validate",
		"--adapter", fixture.profile,
		"--resource", packageDir,
		"--destination", fixture.destination,
		"--json",
	)
	if err != nil {
		t.Fatalf("curated package dry-run failed: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
	}
	var report targetDryRunReport
	if err := json.Unmarshal(stdout, &report); err != nil {
		t.Fatalf("decode curated package report: %v\nstdout:\n%s", err, stdout)
	}
	if report.Status != "valid" || report.Profile.ID != "invented-app" ||
		report.Package.Kind != "invented-app/mod" || report.Package.Name != "sample-links" ||
		len(report.Mappings) != 1 ||
		report.Mappings[0].SourcePath != "mods/sample-links/main.js" ||
		report.Mappings[0].DestinationPath != "mods/sample-links/main.js" ||
		len(report.Fragments) != 1 || report.Fragments[0].Aggregate != "keys" ||
		report.Fragments[0].SourcePath != "keys.json" ||
		len(report.Requirements) != 2 || report.Requirements[0].Ref != "invented-app/mod:sample-tabs" ||
		report.Requirements[1].Ref != `invented-app/mod:sample-menu [registry="community", path="mods/sample-menu"]` ||
		len(report.ManualSetup) != 1 || report.ManualSetup[0].Text != "Bind the sample key." ||
		len(report.ExcludedFiles) != 1 || report.ExcludedFiles[0].SourcePath != "README.md" ||
		report.ExcludedFiles[0].Reason != "display" ||
		report.DestinationCheck.Status != "checked" {
		t.Fatalf("curated package report = %#v", report)
	}
	assertTargetDryRunFixtureUnchanged(t, fixture)

	invalidDir := filepath.Join(fixture.root, "invalid-curated-package")
	if err := os.MkdirAll(invalidDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTargetDryRunFile(t, filepath.Join(invalidDir, "agent-marketplace.yaml"),
		[]byte(strings.Replace(sidecar, "name: sample-links", "name: other-package", 1)), 0o644)
	stdout, stderr, err = executeTargetAuthorCommand(
		"resource", "validate", "--adapter", fixture.profile, "--resource", invalidDir, "--json",
	)
	if err == nil {
		t.Fatal("invalid curated package was accepted")
	}
	if err := json.Unmarshal(stdout, &report); err != nil ||
		report.Status != "refused" || len(report.Diagnostics) != 1 ||
		report.Diagnostics[0].Code != "target.import.package-invalid" {
		t.Fatalf("invalid package report = %#v, %v\nstdout:\n%s\nstderr:\n%s", report, err, stdout, stderr)
	}

	stdout, stderr, err = executeTargetAuthorCommand(
		"resource", "validate",
		"--adapter", fixture.profile, "--resource", packageDir,
		"--source", fixture.source, "--import", fixture.manifest, "--json",
	)
	if err == nil {
		t.Fatalf("curated and import modes were accepted together:\n%s", stdout)
	}
	if err := json.Unmarshal(stdout, &report); err != nil ||
		report.Status != "refused" || len(report.Diagnostics) != 1 ||
		report.Diagnostics[0].Code != "target.import.mode-conflict" {
		t.Fatalf("mode exclusivity report = %#v, %v\nstdout:\n%s\nstderr:\n%s", report, err, stdout, stderr)
	}

	for _, test := range []struct {
		args []string
		code string
	}{
		{args: []string{"--resource", "", "--source", fixture.source, "--import", fixture.manifest}, code: "target.import.mode-conflict"},
		{args: []string{"--resource", ""}, code: "target.import.package-invalid"},
	} {
		args := append([]string{"resource", "validate", "--adapter", fixture.profile, "--json"}, test.args...)
		stdout, stderr, err = executeTargetAuthorCommand(args...)
		if err == nil || json.Unmarshal(stdout, &report) != nil ||
			report.Status != "refused" || len(report.Diagnostics) != 1 ||
			report.Diagnostics[0].Code != test.code {
			t.Fatalf("empty package refusal = %#v, %v\nstdout:\n%s\nstderr:\n%s", report, err, stdout, stderr)
		}
	}

	// spec: target-profile-import/curated-dry-run-refuses-malformed-package-requirements
	t.Run("malformed requirement", func(t *testing.T) {
		writeTargetDryRunFile(t, filepath.Join(packageDir, "agent-marketplace.yaml"), []byte(strings.Replace(sidecar, validRequirements, "  requires: [123]\n", 1)), 0o644)
		refreshTargetDryRunSnapshot(t, &fixture)
		stdout, stderr, err := executeTargetAuthorCommand("resource", "validate", "--adapter", fixture.profile, "--resource", packageDir, "--json")
		var report targetDryRunReport
		if err == nil || json.Unmarshal(stdout, &report) != nil || report.Status != "refused" || len(report.Diagnostics) != 1 || report.Diagnostics[0].Code != "target.import.package-invalid" || !strings.Contains(report.Diagnostics[0].Message, "metadata.requires") {
			t.Fatalf("invalid requirement report = %#v, %v\nstdout:\n%s\nstderr:\n%s", report, err, stdout, stderr)
		}
		assertTargetDryRunFixtureUnchanged(t, fixture)
	})
}

// spec: target-profile-import/target-pack-writes-a-curated-registry-package-from-a-validated-import
func TestTargetPackRoundTrip(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	profileBytes, _, err := targetprofile.BuiltinProfile("herdr-app")
	if err != nil {
		t.Fatal(err)
	}
	manifest := `apiVersion: agent-marketplace.io/resource-import/v1
adapter_id: herdr-app
kind: herdr-app/mod
name: sample-links
mappings:
  - source_path: mods/sample-links/main.js
    destination_path: mods/sample-links/main.js
  - source_path: mods/sample-links/mod.json
    destination_path: mods/sample-links/mod.json
display_files: [README.md]
metadata:
  requires: ["herdr-app/mod:other-mod"]
  manual_setup: ["Restart Herdr App after placement."]
`
	fixture := newTargetDryRunFixture(t, profileBytes, manifest)
	mainPath := filepath.Join(fixture.source, "mods", "sample-links", "main.js")
	mainBytes := []byte("export const value = 'packed';\n")
	writeTargetDryRunFile(t, mainPath, mainBytes, 0o755)
	if err := os.Chmod(mainPath, 0o755); err != nil {
		t.Fatal(err)
	}
	modBytes := []byte("{\"name\":\"sample-links\",\"version\":1}\n")
	writeTargetDryRunFile(t, filepath.Join(fixture.source, "mods", "sample-links", "mod.json"), modBytes, 0o644)
	out := filepath.Join(fixture.root, "registry")

	stdout, stderr, err := executeTargetPack(fixture, fixture.manifest, out)
	if err != nil {
		t.Fatalf("target pack failed: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
	}
	packageDir := filepath.Join(out, "resources", "herdr-app", "mod", "sample-links")
	for rel, want := range map[string][]byte{
		"payload/mods/sample-links/main.js":  mainBytes,
		"payload/mods/sample-links/mod.json": modBytes,
		"README.md":                          []byte("display\n"),
	} {
		got, err := os.ReadFile(filepath.Join(packageDir, rel))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s bytes = %q, %v; want %q", rel, got, err, want)
		}
	}
	for rel, want := range map[string]os.FileMode{
		"payload/mods/sample-links/main.js":  0o755,
		"payload/mods/sample-links/mod.json": 0o644,
	} {
		info, err := os.Stat(filepath.Join(packageDir, rel))
		if err != nil || info.Mode().Perm() != want {
			t.Errorf("%s mode = %v, %v; want %v", rel, info, err, want)
		}
	}
	if _, err := os.Stat(filepath.Join(packageDir, "payload", "notes", "idea.md")); !os.IsNotExist(err) {
		t.Errorf("unselected source file was packed: %v", err)
	}

	stdout, stderr, err = executeTargetAuthorCommand(
		"resource", "validate",
		"--adapter", "builtin:herdr-app",
		"--resource", packageDir,
		"--json",
	)
	if err != nil {
		t.Fatalf("packed directory failed curated dry-run: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
	}
	var report targetDryRunReport
	if err := json.Unmarshal(stdout, &report); err != nil || report.Status != "valid" ||
		report.Package.TargetID != "herdr-app" || report.Package.Kind != "herdr-app/mod" ||
		report.Package.Name != "sample-links" ||
		len(report.Mappings) != 2 || len(report.Requirements) != 1 ||
		report.Requirements[0].Ref != "herdr-app/mod:other-mod" ||
		len(report.ManualSetup) != 1 ||
		report.ManualSetup[0].Text != "Restart Herdr App after placement." {
		t.Fatalf("packed package report = %#v, %v\nstdout:\n%s", report, err, stdout)
	}
}

// spec: target-profile-import/target-pack-refuses-invalid-imports-or-existing-package-directories-without-partial-writes
// spec: target-profile-import/target-pack-writes-a-curated-registry-package-from-a-validated-import
func TestTargetPackRegisterIdentity(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	manifest := `apiVersion: agent-marketplace.io/resource-import/v1
adapter_id: invented-app
kind: invented-app/extension
name: sample-extension
mappings:
  - source_path: registration.json
    destination_path: registration.json
`
	fixture := newTargetDryRunFixture(t, []byte(targetRegisterTestProfileYAML), manifest)
	writeTargetDryRunFile(t, filepath.Join(fixture.source, "registration.json"), []byte("{\"id\":\"invalid id\"}\n"), 0o644)
	refreshTargetDryRunSnapshot(t, &fixture)
	out := filepath.Join(fixture.root, "register-registry")
	_, stderr, err := executeTargetPackWithProfile(fixture, fixture.profile, fixture.manifest, out)
	if err == nil || !strings.Contains(string(stderr), "target.register.identity-invalid") {
		t.Fatalf("invalid registration identity result = %v, %s", err, stderr)
	}
	if _, err := os.Lstat(out); !os.IsNotExist(err) {
		t.Fatalf("invalid registration identity created output: %v", err)
	}
	assertTargetDryRunFixtureUnchanged(t, fixture)

	writeTargetDryRunFile(t, filepath.Join(fixture.source, "registration.json"), []byte("{\"id\":\"sample-registration\"}\n"), 0o644)
	stdout, stderr, err := executeTargetPackWithProfile(fixture, fixture.profile, fixture.manifest, out)
	if err != nil {
		t.Fatalf("valid registration package failed: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
	}
	packageDir := filepath.Join(out, "resources", "invented-app", "extension", "sample-extension")
	stdout, stderr, err = executeTargetAuthorCommand(
		"resource", "validate", "--adapter", fixture.profile, "--resource", packageDir, "--json",
	)
	var report targetDryRunReport
	if err != nil || json.Unmarshal(stdout, &report) != nil || report.Status != "valid" {
		t.Fatalf("valid registration package dry-run = %#v, %v\nstdout:\n%s\nstderr:\n%s", report, err, stdout, stderr)
	}
}

// spec: target-profile-import/target-pack-refuses-invalid-imports-or-existing-package-directories-without-partial-writes
func TestTargetPackRefuses(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	profileBytes, _, err := targetprofile.BuiltinProfile("herdr-app")
	if err != nil {
		t.Fatal(err)
	}
	manifest := `apiVersion: agent-marketplace.io/resource-import/v1
adapter_id: herdr-app
kind: herdr-app/mod
name: sample-links
mappings:
  - source_path: mods/sample-links/main.js
    destination_path: mods/sample-links/main.js
`
	fixture := newTargetDryRunFixture(t, profileBytes, manifest)

	invalidManifest := filepath.Join(fixture.root, "invalid-import.yaml")
	writeTargetDryRunFile(t, invalidManifest, []byte(strings.Replace(manifest, "name: sample-links", "name: bad/name", 1)), 0o600)
	invalidOut := filepath.Join(fixture.root, "invalid-output")
	_, stderr, err := executeTargetPack(fixture, invalidManifest, invalidOut)
	if err == nil {
		t.Fatal("target pack accepted an invalid import")
	}
	if !strings.Contains(string(stderr), "target.import.identity-invalid") {
		t.Fatalf("invalid import was refused for an unrelated reason: %s", stderr)
	}
	if _, err := os.Lstat(invalidOut); !os.IsNotExist(err) {
		t.Errorf("invalid import created output path: %v", err)
	}

	writeTargetDryRunFile(t, filepath.Join(fixture.source, "agent-marketplace.yaml"), []byte("not a sidecar\n"), 0o644)
	invalidSidecarImport := filepath.Join(fixture.root, "invalid-sidecar-import.yaml")
	writeTargetDryRunFile(t, invalidSidecarImport,
		[]byte(strings.Replace(manifest, "mappings:\n", "display_files: [agent-marketplace.yaml]\nmappings:\n", 1)), 0o600)
	invalidSidecarOut := filepath.Join(fixture.root, "invalid-sidecar-output")
	_, stderr, err = executeTargetPack(fixture, invalidSidecarImport, invalidSidecarOut)
	if err == nil || !strings.Contains(string(stderr), "target.pack.sidecar-invalid") {
		t.Fatalf("invalid generated sidecar result: %v, %s", err, stderr)
	}
	if _, err := os.Lstat(invalidSidecarOut); !os.IsNotExist(err) {
		t.Errorf("invalid sidecar created output path: %v", err)
	}

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(fixture.root); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(cwd) }()
	beforeEmptyOut := snapshotTargetDryRunTree(t, fixture.root)
	_, stderr, err = executeTargetPack(fixture, fixture.manifest, "")
	if err == nil || !strings.Contains(string(stderr), "target.pack.destination-invalid") {
		t.Fatalf("empty output path result = %v, %s", err, stderr)
	}
	if after := snapshotTargetDryRunTree(t, fixture.root); !reflect.DeepEqual(beforeEmptyOut, after) {
		t.Fatalf("empty output path changed files: before=%#v after=%#v", beforeEmptyOut, after)
	}

	imported, err := targetprofile.ImportLocalPackage(profileBytes, fixture.source, []byte(manifest), targetImportPackageLimits())
	if err != nil {
		t.Fatalf("import valid package: %v", err)
	}
	normalizedPackage := imported
	normalizedPackage.Files = []targetprofile.PackageFile{
		{
			SourcePath:      "mods/sample-links/assets/Upper/first.js",
			DestinationPath: "mods/sample-links/first.js",
			Mode:            0o644,
			Bytes:           []byte("export const first = true;\n"),
		},
		{
			SourcePath:      "mods/sample-links/assets/upper/second.js",
			DestinationPath: "mods/sample-links/second.js",
			Mode:            0o644,
			Bytes:           []byte("export const second = true;\n"),
		},
	}
	normalizedPackage.Binding, err = targetprofile.BuildBinding(normalizedPackage.Identity, normalizedPackage.Files)
	if err != nil {
		t.Fatalf("bind normalized package: %v", err)
	}
	normalizedSidecar, err := targetprofile.EncodePackageSidecar(normalizedPackage)
	if err != nil {
		t.Fatalf("encode normalized package: %v", err)
	}
	normalizedPackage.Files[0].SourcePath = "mods/sample-links/assets/upper/first.js"
	normalizedOut := filepath.Join(fixture.root, "normalized-output")
	beforeNormalized := snapshotTargetDryRunTree(t, fixture.root)
	delete(beforeNormalized, ".")
	err = publishTargetPackage(normalizedOut, normalizedPackage, normalizedSidecar, profileBytes)
	if err == nil || !strings.Contains(err.Error(), "target.pack.staged-package-invalid") {
		t.Fatalf("staged path normalization result = %v, want staged package validation error", err)
	}
	if _, err := os.Lstat(normalizedOut); !os.IsNotExist(err) {
		t.Fatalf("staged path normalization published output: %v", err)
	}
	afterNormalized := snapshotTargetDryRunTree(t, fixture.root)
	delete(afterNormalized, ".")
	if !reflect.DeepEqual(beforeNormalized, afterNormalized) {
		t.Fatalf("staged path normalization left output or staging files: before=%#v after=%#v", beforeNormalized, afterNormalized)
	}

	existingOut := filepath.Join(fixture.root, "existing-output")
	existingPackage := filepath.Join(existingOut, "resources", "herdr-app", "mod", "sample-links")
	if err := os.MkdirAll(existingPackage, 0o755); err != nil {
		t.Fatal(err)
	}
	before := snapshotTargetDryRunTree(t, existingOut)
	_, stderr, err = executeTargetPack(fixture, fixture.manifest, existingOut)
	if err == nil {
		t.Fatal("target pack overwrote an existing empty package directory")
	}
	if !strings.Contains(string(stderr), "target.pack.destination-exists") {
		t.Fatalf("existing package was refused for an unrelated reason: %s", stderr)
	}
	if after := snapshotTargetDryRunTree(t, existingOut); !reflect.DeepEqual(before, after) {
		t.Fatalf("existing output inventory changed: before=%#v after=%#v", before, after)
	}

	external := filepath.Join(fixture.root, "external")
	if err := os.MkdirAll(external, 0o755); err != nil {
		t.Fatal(err)
	}
	externalBytes := []byte("external data\n")
	writeTargetDryRunFile(t, filepath.Join(external, "keep.txt"), externalBytes, 0o644)
	linkedOut := filepath.Join(fixture.root, "linked-output")
	if err := os.MkdirAll(filepath.Join(linkedOut, "resources"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(linkedOut, "resources", "herdr-app")); err != nil {
		t.Fatal(err)
	}
	beforeExternal := snapshotTargetDryRunTree(t, external)
	beforeLinked := snapshotTargetDryRunTree(t, linkedOut)
	_, stderr, err = executeTargetPack(fixture, fixture.manifest, linkedOut)
	if err == nil {
		t.Fatal("target pack followed a symlinked destination ancestor")
	}
	if !strings.Contains(string(stderr), "target.pack.destination-invalid") {
		t.Fatalf("symlinked ancestor was refused for an unrelated reason: %s", stderr)
	}
	if after := snapshotTargetDryRunTree(t, external); !reflect.DeepEqual(beforeExternal, after) {
		t.Fatalf("external output changed through symlink: before=%#v after=%#v", beforeExternal, after)
	}
	if after := snapshotTargetDryRunTree(t, linkedOut); !reflect.DeepEqual(beforeLinked, after) {
		t.Fatalf("linked output inventory changed: before=%#v after=%#v", beforeLinked, after)
	}
	if got, err := os.ReadFile(filepath.Join(external, "keep.txt")); err != nil || !bytes.Equal(got, externalBytes) {
		t.Fatalf("external bytes = %q, %v; want %q", got, err, externalBytes)
	}
}

func executeTargetAuthorCommand(args ...string) ([]byte, []byte, error) {
	cmd := newRootCmd()
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return stdout.Bytes(), stderr.Bytes(), err
}

func executeTargetPack(fixture targetDryRunFixture, manifest, out string) ([]byte, []byte, error) {
	return executeTargetPackWithProfile(fixture, "builtin:herdr-app", manifest, out)
}

func executeTargetPackWithProfile(fixture targetDryRunFixture, profile, manifest, out string) ([]byte, []byte, error) {
	return executeTargetAuthorCommand(
		"resource", "pack", "--adapter", profile,
		"--source", fixture.source, "--import", manifest, "--out", out,
	)
}
