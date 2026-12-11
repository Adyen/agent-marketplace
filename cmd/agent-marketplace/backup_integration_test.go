package main

import (
	"github.com/Adyen/agent-marketplace/internal/backup"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// spec: backup-recovery/sync-archives-user-configuration-with-harness-backups
func TestBackupCreatedOnInstall(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createBareRepoWithWorkingClone(t, "skills.git")
	writeSkill(t, working, "backup-test-skill", "A skill for backup testing", []string{"test"})
	commitAndPushAll(t, working, "Add backup test skill")

	include := []byte("apiVersion: agent-marketplace/v4\nbackup:\n  max_days: 9\n")
	writeFile(t, filepath.Join(homeDir, ".agents", "fragments", "extra.yaml"), string(include))
	writeConfig(t, filepath.Join(homeDir, ".agents", "config.yaml"), `
apiVersion: agent-marketplace/v4
include: fragments/extra.yaml
sources:
  skills:
    git: file://`+origin+`
    ref: main
`)

	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `
apiVersion: agent-marketplace/v4
sources:
  skills:
    git: file://`+origin+`
    ref: main
`)
	withWorkingDir(t, repoRoot)

	// Install with --scope user so the skill is machine-scoped.
	output, err := executeCommand("install", "--scope", "user", "backup-test-skill")
	if err != nil {
		t.Fatalf("install failed: %v\n%s", err, output)
	}

	// First install doesn't create a backup (nothing to back up before materialization).
	// Run a second sync to capture the current state.
	backupsDir := filepath.Join(homeDir, ".agent-marketplace", "backups")
	if err := os.Remove(filepath.Join(backupsDir, ".last_backup")); err != nil && !os.IsNotExist(err) {
		t.Fatalf("remove .last_backup: %v", err)
	}
	configBytes, err := os.ReadFile(filepath.Join(homeDir, ".agents", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	lockBytes, err := os.ReadFile(filepath.Join(homeDir, ".agents", "lock.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	clearConfigArchives(t, homeDir)
	syncOutput, err := executeCommand("sync")
	if err != nil {
		t.Fatalf("sync failed: %v\n%s", err, syncOutput)
	}

	// Verify backup archive was created.
	archives, err := filepath.Glob(filepath.Join(backupsDir, "factory", "*.tar.gz"))
	if err != nil || len(archives) == 0 {
		t.Fatalf("expected backup archive in %s/factory/, got %v (err=%v)", backupsDir, archives, err)
	}
	configArchives := configArchivePaths(t, homeDir)
	if len(configArchives) != 1 {
		t.Fatalf("configuration archives = %v, want one", configArchives)
	}
	for name, want := range map[string][]byte{"config.yaml": configBytes, "lock.yaml": lockBytes, "fragments/extra.yaml": include} {
		if got := readConfigArchive(t, configArchives[0])[name]; string(got) != string(want) {
			t.Errorf("archive %s = %q, want %q", name, got, want)
		}
	}
	if info, err := os.Stat(configArchives[0]); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("configuration archive mode = %v, stat error = %v; want 0600", info, err)
	}
	t.Logf("Backup archive: %s", archives[0])
}

func TestBackupRestoreRoundTrip(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createBareRepoWithWorkingClone(t, "skills.git")
	writeSkill(t, working, "roundtrip-skill", "Skill for round-trip testing", []string{"test"})
	commitAndPushAll(t, working, "Add roundtrip skill")

	writeConfig(t, filepath.Join(homeDir, ".agents", "config.yaml"), `
apiVersion: agent-marketplace/v4
sources:
  skills:
    git: file://`+origin+`
    ref: main
`)

	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `
apiVersion: agent-marketplace/v4
sources:
  skills:
    git: file://`+origin+`
    ref: main
`)
	withWorkingDir(t, repoRoot)

	// First install — sets up the initial state.
	output, err := executeCommand("install", "--scope", "user", "roundtrip-skill")
	if err != nil {
		t.Fatalf("first install failed: %v\n%s", err, output)
	}

	// Read the original skill content from the machine-scope dir.
	factoryMachineDir := filepath.Join(homeDir, ".factory")
	skillLink := filepath.Join(factoryMachineDir, "skills", "roundtrip-skill")
	skillMD := filepath.Join(skillLink, "SKILL.md")
	originalContent, err := os.ReadFile(skillMD)
	if err != nil {
		t.Fatalf("read original skill: %v", err)
	}

	// Sync to capture the current state in a backup.
	syncOutput, err := executeCommand("sync")
	if err != nil {
		t.Fatalf("sync failed: %v\n%s", err, syncOutput)
	}

	// Corrupt: remove the symlink and replace with a regular dir containing bad content.
	if err := os.Remove(skillLink); err != nil && !os.IsNotExist(err) {
		t.Fatalf("remove skill link: %v", err)
	}
	if err := os.MkdirAll(skillLink, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skillMD, []byte("# Corrupted\n"), 0o644); err != nil {
		t.Fatalf("corrupt skill: %v", err)
	}

	// Restore from backup.
	restoreOutput, err := executeCommand("backup", "restore", "--target", "factory")
	if err != nil {
		t.Fatalf("backup restore failed: %v\n%s", err, restoreOutput)
	}
	t.Logf("Restore output: %s", restoreOutput)

	// Verify the skill content was restored.
	if info, err := os.Lstat(skillLink); err != nil {
		t.Fatalf("lstat skill link after restore: %v", err)
	} else if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected symlink after restore, got mode %v", info.Mode())
	}
	restoredContent, err := os.ReadFile(skillMD)
	if err != nil {
		t.Fatalf("read restored skill: %v", err)
	}
	if string(restoredContent) != string(originalContent) {
		t.Fatalf("restored content mismatch:\noriginal: %q\nrestored: %q", string(originalContent), string(restoredContent))
	}
}

// spec: backup-recovery/backup-list-shows-configuration-archives-in-their-own-group
func TestBackupListCommand(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createBareRepoWithWorkingClone(t, "skills.git")
	writeSkill(t, working, "list-test-skill", "Skill for list testing", []string{"test"})
	commitAndPushAll(t, working, "Add list test skill")

	writeConfig(t, filepath.Join(homeDir, ".agents", "config.yaml"), `
apiVersion: agent-marketplace/v4
sources:
  skills:
    git: file://`+origin+`
    ref: main
`)

	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `
apiVersion: agent-marketplace/v4
sources:
  skills:
    git: file://`+origin+`
    ref: main
`)
	withWorkingDir(t, repoRoot)

	// Install with --scope user to set up state, then sync to create backup.
	output, err := executeCommand("install", "--scope", "user", "list-test-skill")
	if err != nil {
		t.Fatalf("install failed: %v\n%s", err, output)
	}
	syncOutput, err := executeCommand("sync")
	if err != nil {
		t.Fatalf("sync failed: %v\n%s", err, syncOutput)
	}

	// List backups.
	listOutput, err := executeCommand("backup", "list")
	if err != nil {
		t.Fatalf("backup list failed: %v\n%s", err, listOutput)
	}
	t.Logf("List output: %s", listOutput)

	if !strings.Contains(listOutput, "factory") {
		t.Fatalf("expected 'factory' in backup list output, got: %s", listOutput)
	}
	if !strings.Contains(listOutput, "agents-config") {
		t.Fatalf("expected agents-config in backup list output, got: %s", listOutput)
	}
	configArchives := configArchivePaths(t, homeDir)
	if len(configArchives) == 0 {
		t.Fatal("expected configuration archives after sync")
	}
	groupHeader := "agents-config (" + strconv.Itoa(len(configArchives)) + "):\n  "
	groupStart := strings.Index(listOutput, groupHeader)
	if groupStart == -1 {
		t.Fatalf("expected agents-config group header %q, got: %s", strings.TrimSuffix(groupHeader, "  "), listOutput)
	}
	timestampLine := strings.SplitN(listOutput[groupStart+len(groupHeader):], "\n", 2)[0]
	matched := false
	for _, archive := range configArchives {
		if strings.TrimSuffix(filepath.Base(archive), ".tar.gz") == timestampLine {
			matched = true
			break
		}
	}
	if !matched {
		t.Fatalf("agents-config group lists %q, which is not an archive timestamp from %v", timestampLine, configArchives)
	}
}

// spec: backup-recovery/sync-without-backup-writes-no-configuration-archive
func TestSyncNoBackupFlag(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createBareRepoWithWorkingClone(t, "skills.git")
	writeSkill(t, working, "no-backup-skill", "Skill for --no-backup testing", []string{"test"})
	commitAndPushAll(t, working, "Add no-backup skill")

	writeConfig(t, filepath.Join(homeDir, ".agents", "config.yaml"), `
apiVersion: agent-marketplace/v4
sources:
  skills:
    git: file://`+origin+`
    ref: main
`)

	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `
apiVersion: agent-marketplace/v4
sources:
  skills:
    git: file://`+origin+`
    ref: main
resources:
  skills:
    include: [skill/no-backup-skill]
`)
	withWorkingDir(t, repoRoot)

	factoryMachineDir := filepath.Join(homeDir, ".factory")
	if err := os.MkdirAll(filepath.Join(factoryMachineDir, "skills", "existing-skill"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(factoryMachineDir, "skills", "existing-skill", "SKILL.md"), []byte("# Existing\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	output, err := executeCommand("install", "--scope", "user", "no-backup-skill")
	if err != nil {
		t.Fatalf("install failed: %v\n%s", err, output)
	}

	backupsDir := filepath.Join(homeDir, ".agent-marketplace", "backups")
	syncOutput, err := executeCommand("sync")
	if err != nil {
		t.Fatalf("initial sync failed: %v\n%s", err, syncOutput)
	}
	configArchives, err := filepath.Glob(filepath.Join(backupsDir, "agents-config", "*.tar.gz"))
	if err != nil || len(configArchives) == 0 {
		t.Fatalf("expected initial sync config archive, got %v (err=%v)", configArchives, err)
	}
	if err := backup.Create(map[hcc.Target]backup.ManagedPaths{
		hcc.TargetFactory: {Root: factoryMachineDir, RelPaths: []string{"skills"}},
	}); err != nil {
		t.Fatal(err)
	}
	initialArchives, err := filepath.Glob(filepath.Join(backupsDir, "factory", "*.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	if len(initialArchives) == 0 {
		t.Fatal("expected initial backup create to produce an archive")
	}

	syncOutput, err = executeCommand("sync", "--no-backup")
	if err != nil {
		t.Fatalf("sync --no-backup failed: %v\n%s", err, syncOutput)
	}

	archives, err := filepath.Glob(filepath.Join(backupsDir, "factory", "*.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	if len(archives) != len(initialArchives) {
		t.Fatalf("expected --no-backup to leave archive count unchanged: before=%d after=%d", len(initialArchives), len(archives))
	}
	configArchivesAfter, err := filepath.Glob(filepath.Join(backupsDir, "agents-config", "*.tar.gz"))
	if err != nil || len(configArchivesAfter) != len(configArchives) {
		t.Fatalf("--no-backup changed configuration archives: before=%v after=%v (err=%v)", configArchives, configArchivesAfter, err)
	}
}

// spec: backup-recovery/disabled-backups-write-no-configuration-archive
func TestBackupDisabledViaConfig(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createBareRepoWithWorkingClone(t, "skills.git")
	writeSkill(t, working, "disabled-skill", "Skill for disabled backup testing", []string{"test"})
	commitAndPushAll(t, working, "Add disabled skill")

	// User config with backup disabled.
	writeConfig(t, filepath.Join(homeDir, ".agents", "config.yaml"), `
apiVersion: agent-marketplace/v4
backup:
  enabled: false
sources:
  skills:
    git: file://`+origin+`
    ref: main
`)

	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `
apiVersion: agent-marketplace/v4
sources:
  skills:
    git: file://`+origin+`
    ref: main
`)
	withWorkingDir(t, repoRoot)

	output, err := executeCommand("install", "--scope", "user", "disabled-skill")
	if err != nil {
		t.Fatalf("install failed: %v\n%s", err, output)
	}

	backupsDir := filepath.Join(homeDir, ".agent-marketplace", "backups")
	syncOutput, err := executeCommand("sync")
	if err != nil {
		t.Fatalf("sync failed: %v\n%s", err, syncOutput)
	}

	// Verify NO backup was created.
	archives, _ := filepath.Glob(filepath.Join(backupsDir, "factory", "*.tar.gz"))
	if len(archives) > 0 {
		t.Fatalf("expected no backups when disabled, got %d", len(archives))
	}
	configArchives, err := filepath.Glob(filepath.Join(backupsDir, "agents-config", "*.tar.gz"))
	if err != nil || len(configArchives) > 0 {
		t.Fatalf("expected no configuration archives when backups are disabled, got %v (err=%v)", configArchives, err)
	}
}

// spec: backup-recovery/backup-create-names-the-configuration-archive
// spec: backup-recovery/configuration-archives-are-rotated-by-the-per-day-cap
func TestBackupCreateOnDemand(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	origin, working := createBareRepoWithWorkingClone(t, "skills.git")
	writeSkill(t, working, "on-demand-skill", "Skill for on-demand backup testing", []string{"test"})
	commitAndPushAll(t, working, "Add on-demand skill")

	writeConfig(t, filepath.Join(homeDir, ".agents", "config.yaml"), `
apiVersion: agent-marketplace/v4
sources:
  skills:
    git: file://`+origin+`
    ref: main
`)

	repoRoot := filepath.Join(t.TempDir(), "repo")
	writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `
apiVersion: agent-marketplace/v4
sources:
  skills:
    git: file://`+origin+`
    ref: main
`)
	withWorkingDir(t, repoRoot)

	// Install a skill so there's something to back up.
	output, err := executeCommand("install", "--scope", "user", "on-demand-skill")
	if err != nil {
		t.Fatalf("install failed: %v\n%s", err, output)
	}

	backupsDir := filepath.Join(homeDir, ".agent-marketplace", "backups")
	configPath := filepath.Join(homeDir, ".agents", "config.yaml")
	configBytes, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, configPath, string(append(configBytes, []byte("\nbackup:\n  max_days: 1\n  max_per_day: 2\n")...)))
	clearConfigArchives(t, homeDir)
	oldConfigArchive := filepath.Join(backupsDir, "agents-config", "2000-01-01-000000.tar.gz")
	writeFile(t, oldConfigArchive, "")

	// No backup should exist yet (install doesn't create one).
	archives, _ := filepath.Glob(filepath.Join(backupsDir, "factory", "*.tar.gz"))
	if len(archives) > 0 {
		t.Fatalf("expected no backups before 'backup create', got %d", len(archives))
	}

	// Run on-demand backup create.
	createOutput, err := executeCommand("backup", "create")
	if err != nil {
		t.Fatalf("backup create failed: %v\n%s", err, createOutput)
	}
	if !strings.Contains(createOutput, "Backup created for:") {
		t.Fatalf("expected success message in output, got: %s", createOutput)
	}
	if !strings.Contains(createOutput, "agents-config") {
		t.Fatalf("backup create did not name the configuration archive: %s", createOutput)
	}

	// Verify backup archive was created.
	archives, err = filepath.Glob(filepath.Join(backupsDir, "factory", "*.tar.gz"))
	if err != nil || len(archives) == 0 {
		t.Fatalf("expected backup archive after 'backup create', got %v (err=%v)", archives, err)
	}
	first := configArchivePaths(t, homeDir)
	if len(first) != 1 {
		t.Fatalf("configuration archives after first create = %v", first)
	}
	for range 2 {
		if output, err := executeCommand("backup", "create"); err != nil {
			t.Fatalf("backup create: %v\n%s", err, output)
		}
	}
	if archives := configArchivePaths(t, homeDir); len(archives) != 2 {
		t.Fatalf("configuration archives after rotation = %v, want two", archives)
	}
	if _, err := os.Stat(oldConfigArchive); !os.IsNotExist(err) {
		t.Fatalf("old configuration archive remains after max_days rotation: %v", err)
	}
	if _, err := os.Stat(first[0]); !os.IsNotExist(err) {
		t.Fatalf("oldest configuration archive remains after rotation: %v", err)
	}
}
