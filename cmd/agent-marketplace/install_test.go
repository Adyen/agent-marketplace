package main

import (
	"bytes"
	"github.com/Adyen/agent-marketplace/internal/cache"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMarketplaceInstallOutputShowsCompactVerifiedDetails(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	result := &pipeline.InstallResult{
		Installed:          []string{"review", "fix", "explain"},
		IsCollection:       true,
		CollectionLabel:    "coderabbit-skills",
		MarketplacePreview: "Marketplace install preview:\ncontent_digest: sha256:secret\ncollection_leaves: [{\"name\":\"review\"}]",
		MarketplaceSummary: testMarketplaceInstallSummary(),
	}

	var compact bytes.Buffer
	if err := writeInstallResult(&compact, result, pipeline.ScopeRepo, false, false); err != nil {
		t.Fatal(err)
	}
	want := "Installing coderabbit-skills · collection\n\nIncludes 3 skills:\n  explain\n  fix\n  review\n\nSource: awesome-ai\n\n✓ Installed coderabbit-skills · 3 skills\n"
	if got := compact.String(); got != want {
		t.Fatalf("compact output = %q, want %q", got, want)
	}
	for _, hidden := range []string{"sha256:secret", "collection_leaves", "content_digest"} {
		if strings.Contains(compact.String(), hidden) {
			t.Fatalf("compact output leaked %q: %s", hidden, compact.String())
		}
	}

	var verbose bytes.Buffer
	if err := writeInstallResult(&verbose, result, pipeline.ScopeRepo, true, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Includes 3 skills:", "Marketplace install preview:", "content_digest:", "collection_leaves:", "✓ Installed coderabbit-skills · 3 skills"} {
		if !strings.Contains(verbose.String(), want) {
			t.Fatalf("verbose output missing %q:\n%s", want, verbose.String())
		}
	}
}

func testMarketplaceInstallSummary() pipeline.MarketplaceInstallSummary {
	return pipeline.MarketplaceInstallSummary{
		Name: "coderabbit-skills", Kind: "collection", Sources: []string{"awesome-ai"},
		Resources:    []pipeline.MarketplaceInstallResource{{Name: "explain", Kind: "skill"}, {Name: "fix", Kind: "skill"}, {Name: "review", Kind: "skill"}},
		Findings:     []pipeline.MarketplaceInstallFinding{{Resource: "coderabbit-skills", Severity: "medium", Message: "Reviews pull requests"}, {Resource: "fix", Severity: "low", Message: "Writes source files"}},
		Capabilities: []string{"read", "write"},
	}
}

func TestInstallValidationAllowsSelectorAndBareCoordinateWithMarketplaceFlags(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	for _, flag := range []string{"--as=review-copy", "--yes", "--accept-risk"} {
		t.Run(flag, func(t *testing.T) {
			cmd := newInstallCmd()
			cmd.SetOut(io.Discard)
			if err := cmd.Flags().Set("marketplace", "public"); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(flag, "=") {
				name := strings.SplitN(flag, "=", 2)
				if err := cmd.Flags().Set(name[0][2:], name[1]); err != nil {
					t.Fatal(err)
				}
			} else if err := cmd.Flags().Set(flag[2:], "true"); err != nil {
				t.Fatal(err)
			}
			if err := cmd.Args(cmd, []string{"source/skill/review"}); err != nil {
				t.Fatalf("validation rejected %s: %v", flag, err)
			}
		})
	}
}

// spec: resource-installation/singleton-and-no-name-install-behavior-is-retained
func TestInstallCommandAddsSkillToRepoConfigAndSyncsIt(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createBareRepoWithWorkingClone(t, "example-infra-skills.git")
	writeSkill(t, working, "vm-lifecycle", "VM lifecycle", []string{"openstack", "puppet"})
	commitAndPushAll(t, working, "Add infra skills")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `
sources:
  skills:
    git: file://`+origin+`
    ref: main
`)

	withWorkingDir(t, repoRoot)

	output, err := executeCommand("install", "--scope", "repo", "vm-lifecycle")
	if err != nil {
		t.Fatalf("expected install command to succeed: %v\n%s", err, output)
	}

	if output != "Installed vm-lifecycle in this repo\n" {
		t.Fatalf("expected install output, got %q", output)
	}

	cfg, err := config.LoadRepoConfig()
	if err != nil {
		t.Fatalf("expected repo config to load after install: %v", err)
	}

	if !reflect.DeepEqual(cfg.Registries[0].Skills.Include, []string{"vm-lifecycle"}) {
		t.Fatalf("expected repo config registry to include installed skill, got %#v", cfg.Registries[0].Skills)
	}

	assertSymlinkTarget(t, filepath.Join(repoRoot, ".agents", "skills", "vm-lifecycle"), filepath.Join(cache.RegistryCachePath(origin, "main"), "vm-lifecycle"))
}

func TestInstallCommandAddsTagToRepoConfigAndSyncsMatchingSkills(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createBareRepoWithWorkingClone(t, "example-infra-skills.git")
	writeSkill(t, working, "k8s-app-onboarding", "Kubernetes app onboarding", []string{"k8s", "helm"})
	writeSkill(t, working, "k8s-conventions", "Kubernetes conventions", []string{"k8s"})
	writeSkill(t, working, "vm-lifecycle", "VM lifecycle", []string{"openstack"})
	commitAndPushAll(t, working, "Add infra skills")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `
sources:
  skills:
    git: file://`+origin+`
    ref: main
`)

	withWorkingDir(t, repoRoot)

	output, err := executeCommand("install", "--scope", "repo", "--tag", "k8s")
	if err != nil {
		t.Fatalf("expected tag install command to succeed: %v\n%s", err, output)
	}

	if output != "Installed k8s-app-onboarding, k8s-conventions in this repo\n" {
		t.Fatalf("expected tag install output, got %q", output)
	}

	cfg, err := config.LoadRepoConfig()
	if err != nil {
		t.Fatalf("expected repo config to load after tag install: %v", err)
	}

	if len(cfg.Tags) != 0 {
		t.Fatalf("expected no top-level tag, got %#v", cfg.Tags)
	}
	if len(cfg.Registries) != 1 || !reflect.DeepEqual(cfg.Registries[0].Tags, []string{"k8s"}) {
		t.Fatalf("expected registry-scoped tag, got %#v", cfg.Registries)
	}

	assertSymlinkTarget(t, filepath.Join(repoRoot, ".agents", "skills", "k8s-app-onboarding"), filepath.Join(cache.RegistryCachePath(origin, "main"), "k8s-app-onboarding"))
	assertSymlinkTarget(t, filepath.Join(repoRoot, ".agents", "skills", "k8s-conventions"), filepath.Join(cache.RegistryCachePath(origin, "main"), "k8s-conventions"))
}

func TestInstallCommandAddsAllDiscoveredSkillsToRepoConfigAndSyncsThem(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createBareRepoWithWorkingClone(t, "example-infra-skills.git")
	writeSkill(t, working, "k8s-app-onboarding", "Kubernetes app onboarding", []string{"k8s"})
	writeSkill(t, working, "vm-lifecycle", "VM lifecycle", []string{"openstack"})
	commitAndPushAll(t, working, "Add infra skills")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `
sources:
  skills:
    git: file://`+origin+`
    ref: main
`)

	withWorkingDir(t, repoRoot)

	output, err := executeCommand("install", "--scope", "repo", "--all")
	if err != nil {
		t.Fatalf("expected install --all command to succeed: %v\n%s", err, output)
	}

	if output != "Installed k8s-app-onboarding, vm-lifecycle in this repo\n" {
		t.Fatalf("expected install --all output, got %q", output)
	}

	cfg, err := config.LoadRepoConfig()
	if err != nil {
		t.Fatalf("expected repo config to load after install --all: %v", err)
	}

	if !reflect.DeepEqual(cfg.Registries[0].Skills.Include, []string{"k8s-app-onboarding", "vm-lifecycle"}) {
		t.Fatalf("expected repo config registry to include all discovered skills, got %#v", cfg.Registries[0].Skills)
	}

	assertSymlinkTarget(t, filepath.Join(repoRoot, ".agents", "skills", "k8s-app-onboarding"), filepath.Join(cache.RegistryCachePath(origin, "main"), "k8s-app-onboarding"))
	assertSymlinkTarget(t, filepath.Join(repoRoot, ".agents", "skills", "vm-lifecycle"), filepath.Join(cache.RegistryCachePath(origin, "main"), "vm-lifecycle"))
}

func TestInstallCommandAddsAllDiscoveredSkillsForSingleRegistryWhenRegistryFlagIsSet(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	infraOrigin, infraWorking := createBareRepoWithWorkingClone(t, "example-infra-skills.git")
	writeSkill(t, infraWorking, "vm-lifecycle", "VM lifecycle", []string{"openstack"})
	writeSkill(t, infraWorking, "network-change-workflow", "Network change workflow", []string{"network"})
	commitAndPushAll(t, infraWorking, "Add infra skills")

	securityOrigin, securityWorking := createBareRepoWithWorkingClone(t, "example-security-skills.git")
	writeSkill(t, securityWorking, "secret-scanning", "Secret scanning", []string{"security"})
	commitAndPushAll(t, securityWorking, "Add security skills")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `
sources:
  infra:
    git: file://`+infraOrigin+`
    ref: main
  security:
    git: file://`+securityOrigin+`
    ref: main
`)

	withWorkingDir(t, repoRoot)

	output, err := executeCommand("install", "--scope", "repo", "--all", "--registry", securityOrigin)
	if err != nil {
		t.Fatalf("expected install --all --registry command to succeed: %v\n%s", err, output)
	}

	if output != "Installed secret-scanning in this repo\n" {
		t.Fatalf("expected install --all --registry output, got %q", output)
	}

	cfg, err := config.LoadRepoConfig()
	if err != nil {
		t.Fatalf("expected repo config to load after registry-scoped install --all: %v", err)
	}

	if got := cfg.Registries[0].Skills; !got.IsZero() {
		t.Fatalf("expected non-targeted registry skills to remain unset, got %#v", got)
	}

	if got := cfg.Registries[1].Skills.Include; !reflect.DeepEqual(got, []string{"secret-scanning"}) {
		t.Fatalf("expected targeted registry skills to include all discovered skills, got %#v", got)
	}

	assertSymlinkTarget(t, filepath.Join(repoRoot, ".agents", "skills", "secret-scanning"), filepath.Join(cache.RegistryCachePath(securityOrigin, "main"), "secret-scanning"))
	if _, err := os.Lstat(filepath.Join(repoRoot, ".agents", "skills", "vm-lifecycle")); !os.IsNotExist(err) {
		t.Fatalf("expected non-targeted registry skill to remain unsynced, got err=%v", err)
	}
}

func TestInstallFromFlagInstallsNamedResourceFromAdHocRegistry(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createBareRepoWithWorkingClone(t, "example-infra-skills.git")
	writeSkill(t, working, "vm-lifecycle", "VM lifecycle", []string{"openstack"})
	writeSkill(t, working, "k8s-onboarding", "Kubernetes onboarding", []string{"k8s"})
	commitAndPushAll(t, working, "Add infra skills")

	// Start with a minimal config so FindRepoRoot can locate the repo.
	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `
sources: {}
`)

	withWorkingDir(t, repoRoot)

	output, err := executeCommand("install", "--scope", "repo", "vm-lifecycle", "--from", origin, "--ref", "main")
	if err != nil {
		t.Fatalf("expected install --from to succeed: %v\n%s", err, output)
	}

	if !strings.Contains(output, "Installed vm-lifecycle") {
		t.Fatalf("expected install output for vm-lifecycle, got %q", output)
	}

	cfg, err := config.LoadRepoConfig()
	if err != nil {
		t.Fatalf("expected repo config to load after install --from: %v", err)
	}

	if len(cfg.Registries) != 1 {
		t.Fatalf("expected 1 registry entry, got %d", len(cfg.Registries))
	}
	if cfg.Registries[0].URL != "file://"+origin {
		t.Fatalf("expected registry URL %q, got %q", origin, cfg.Registries[0].URL)
	}
	if !reflect.DeepEqual(cfg.Registries[0].Skills.Include, []string{"vm-lifecycle"}) {
		t.Fatalf("expected registry to include vm-lifecycle, got %#v", cfg.Registries[0].Skills)
	}

	assertSymlinkTarget(t, filepath.Join(repoRoot, ".agents", "skills", "vm-lifecycle"), filepath.Join(cache.RegistryCachePath(origin, "main"), "vm-lifecycle"))
}

func TestInstallFromFlagWithKindFilter(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createBareRepoWithWorkingClone(t, "example-agents-resources.git")
	writeSkill(t, working, "deploy-helper", "Deploy helper", []string{"deploy"})
	writeSubagent(t, working, "worker-generic", "Worker", []string{"Read"})
	commitAndPushAll(t, working, "Add mixed resources")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `
sources: {}
`)

	withWorkingDir(t, repoRoot)

	output, err := executeCommand("install", "--scope", "repo", "--from", origin, "--ref", "main", "--kind", "subagent")
	if err != nil {
		t.Fatalf("expected install --from --kind subagent to succeed: %v\n%s", err, output)
	}

	if !strings.Contains(output, "Installed worker-generic") {
		t.Fatalf("expected only subagent installed, got %q", output)
	}

	cfg, err := config.LoadRepoConfig()
	if err != nil {
		t.Fatalf("expected repo config to load: %v", err)
	}

	// Bundle mode with --kind uses default:true; --kind only filters reported names.
	if !cfg.Registries[0].Default {
		t.Fatalf("expected registry entry to have default=true (bundle mode with --kind), got false")
	}
}

func TestInstallFromFlagWithWebURLInfersResourceName(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createBareRepoWithWorkingClone(t, "example-infra-skills.git")
	// Each skill lives in its own subdirectory that acts as a bundle root
	// (contains skills/ dir), so --path can target a specific skill.
	writeSkill(t, filepath.Join(working, "vm-lifecycle"), "vm-lifecycle", "VM lifecycle", []string{"openstack"})
	writeSkill(t, filepath.Join(working, "k8s-onboarding"), "k8s-onboarding", "Kubernetes onboarding", []string{"k8s"})
	commitAndPushAll(t, working, "Add infra skills")

	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `
sources: {}
`)
	withWorkingDir(t, repoRoot)

	// Install without a name arg — the skill name should be inferred from the URL path.
	// We simulate a web URL by using --from with --path pointing to a specific bundle dir.
	output, err := executeCommand("install", "--scope", "repo", "--from", origin, "--ref", "main", "--path", "vm-lifecycle")
	if err != nil {
		t.Fatalf("expected install --from --path (name inference) to succeed: %v\n%s", err, output)
	}

	if !strings.Contains(output, "Installed vm-lifecycle") {
		t.Fatalf("expected vm-lifecycle installed via name inference, got %q", output)
	}

	cfg, err := config.LoadRepoConfig()
	if err != nil {
		t.Fatalf("expected repo config to load: %v", err)
	}

	if len(cfg.Registries) != 1 {
		t.Fatalf("expected 1 registry entry, got %d", len(cfg.Registries))
	}
	if !reflect.DeepEqual(cfg.Registries[0].Skills.Include, []string{"vm-lifecycle"}) {
		t.Fatalf("expected only vm-lifecycle included (not bundle mode), got %#v", cfg.Registries[0].Skills)
	}
}
