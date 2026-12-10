package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func loadEffectiveForTest(ctx context.Context, opts LoadEffectiveOptions) EffectiveConfig {
	if opts.RepoRoot == "" {
		for _, path := range []string{opts.RepoPath, opts.LocalPath, opts.GlobalPath, opts.OrganizationPath} {
			if path != "" {
				opts.RepoRoot = filepath.Dir(path)
				break
			}
		}
	}
	if opts.LocalConfigDir == "" {
		opts.LocalConfigDir = opts.RepoRoot
	}
	intent := ReadIntent(ctx, opts)
	ev := Evidence{}
	for _, source := range intentLayerOrder {
		doc, reads, errs := deployedLayerEvidence(intent.Layers[source], source, opts)
		ev.Locks[source] = doc
		ev.errors[source] = errs
		ev.reads[source] = reads
		ev.Reads = append(ev.Reads, reads...)
	}
	ec := bindLayers(intent, ev)
	if ec.Organization.Config != nil && len(ec.Organization.Errors) == 0 && organizationHasRemoteRequirements(ec.Organization.Config) {
		if trustErr := ValidateOrganizationTrustUnit(ec.Organization.Path, true, true); trustErr != nil {
			ev.errors[Organization] = append(ev.errors[Organization], trustErr)
			ec.Organization.Config = nil
			ec.Organization.Errors = append(ec.Organization.Errors, trustErr)
		}
	}
	return finishBind(intent, ev, ec)
}

// spec: consumer-config-format/explicit-non-v4-root-versions-are-refused
func TestLoadEffectiveRefusesLegacyUserAndRepoRoots(t *testing.T) {
	for _, version := range []string{"agent-marketplace/v2", "agent-marketplace/v3"} {
		t.Run(version, func(t *testing.T) {
			dir := t.TempDir()
			userPath := filepath.Join(dir, "user.yaml")
			repoPath := filepath.Join(dir, "repo.yaml")
			before := "apiVersion: " + version + "\nregistries:\n  - url: https://example.test/shared.git\n    ref: main\n"
			writeFile(t, userPath, before)
			writeFile(t, repoPath, before)
			ec := loadEffectiveForTest(context.Background(), LoadEffectiveOptions{
				OrganizationPath: filepath.Join(dir, "missing-org.yaml"), GlobalPath: userPath,
				RepoPath: repoPath, LocalPath: filepath.Join(dir, "missing-local.yaml"),
			})
			if len(ec.Errors) != 2 || ec.User.Config != nil || ec.Repo.Config != nil || len(ec.Merged.Registries) != 0 {
				t.Fatalf("unsupported roots were interpreted: errors=%v merged=%#v", ec.Errors, ec.Merged)
			}
			for i, path := range []string{userPath, repoPath} {
				var validation *V4ValidationError
				if !errors.As(ec.Errors[i], &validation) || validation.Code != "v4.api-version" || validation.Path != path || validation.Line != 1 {
					t.Fatalf("error %d = %v, want path-specific format refusal", i, ec.Errors[i])
				}
				if got, err := os.ReadFile(path); err != nil || string(got) != before {
					t.Fatalf("refusal changed %s: %q %v", path, got, err)
				}
			}
		})
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir parent: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
}

// spec: configuration-intent/reading-authored-selections-without-acquisition
func TestReadIntentPerformsNoLockIO(t *testing.T) {
	dir := t.TempDir()
	userDir := filepath.Join(dir, "user")
	userPath := filepath.Join(userDir, "config.yaml")
	writeFile(t, userPath, `apiVersion: agent-marketplace/v4
sources: {m: {marketplace: https://market.example}}
resources:
  m:
    include: [main/collection/onboarding]
`)
	if err := os.MkdirAll(filepath.Join(userDir, "lock.yaml"), 0o755); err != nil {
		t.Fatal(err)
	}
	opts := LoadEffectiveOptions{
		RepoRoot:         dir,
		LocalConfigDir:   dir,
		OrganizationPath: filepath.Join(dir, "missing-org.yaml"),
		GlobalPath:       userPath,
		RepoPath:         filepath.Join(dir, "missing-repo.yaml"),
		LocalPath:        filepath.Join(dir, "missing-local.yaml"),
	}
	intent := ReadIntent(context.Background(), opts)
	if len(intent.Errors) != 0 {
		t.Fatalf("intent errors = %v", intent.Errors)
	}
	if !intent.Layers[UserPersonal].NeedsMarketplaceLock() {
		t.Fatal("expected user layer to need a Marketplace lock")
	}
	for _, read := range intent.Layers[UserPersonal].Reads {
		if read.AcquisitionLock {
			t.Fatalf("ReadIntent recorded acquisition lock read %#v", read)
		}
	}
	effective := Bind(intent, Evidence{})
	var validation *V4ValidationError
	if !errors.As(errors.Join(effective.Errors...), &validation) || validation.Code != "v4.marketplace-lock-required" {
		t.Fatalf("errors = %v, want v4.marketplace-lock-required", effective.Errors)
	}
}
