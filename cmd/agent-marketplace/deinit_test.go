package main

import (
	"github.com/Adyen/agent-marketplace/internal/cache"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeinitTable(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	tests := []struct {
		name            string
		args            []string
		seedCache       bool
		wantErr         bool
		wantErrContains string
		wantContains    []string
		wantNotContains []string
		cacheRemoved    bool
		configScope     string // "user", "repo", "local" — which config to check deletion of
		configDeleted   bool
	}{
		{
			name:         "user scope removes cache",
			args:         []string{"deinit"},
			seedCache:    true,
			wantContains: []string{"Removed cache"},
			cacheRemoved: true,
		},
		{
			name:         "user scope dry-run preserves cache",
			args:         []string{"deinit", "--dry-run"},
			seedCache:    true,
			wantContains: []string{"Would remove cache"},
			cacheRemoved: false,
		},
		{
			name:            "repo scope does not touch cache",
			args:            []string{"deinit", "--scope", "repo"},
			seedCache:       true,
			wantNotContains: []string{"cache"},
			cacheRemoved:    false,
		},
		{
			name:            "local scope does not touch cache",
			args:            []string{"deinit", "--scope", "local"},
			seedCache:       true,
			wantNotContains: []string{"cache"},
			cacheRemoved:    false,
		},
		{
			name:          "user purge-config removes global config",
			args:          []string{"deinit", "--purge-config"},
			wantContains:  []string{"Removed config"},
			configScope:   "user",
			configDeleted: true,
			cacheRemoved:  false,
		},
		{
			name:          "repo purge-config removes project config",
			args:          []string{"deinit", "--scope", "repo", "--purge-config"},
			wantContains:  []string{"Removed config"},
			configScope:   "repo",
			configDeleted: true,
		},
		{
			name:          "local purge-config removes local config",
			args:          []string{"deinit", "--scope", "local", "--purge-config"},
			wantContains:  []string{"Removed config"},
			configScope:   "local",
			configDeleted: true,
		},
		{
			name:          "dry-run purge-config does not delete config",
			args:          []string{"deinit", "--purge-config", "--dry-run"},
			wantContains:  []string{"Would remove config"},
			configScope:   "user",
			configDeleted: false,
			cacheRemoved:  false,
		},
		{
			name:            "invalid scope returns error",
			args:            []string{"deinit", "--scope", "galaxy"},
			wantErr:         true,
			wantErrContains: "unknown scope",
		},
		{
			name:         "no artifacts reports zero",
			args:         []string{"deinit", "--scope", "repo"},
			wantContains: []string{"No managed artifacts to remove"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			homeDir := t.TempDir()
			t.Setenv("HOME", homeDir)

			repoRoot := filepath.Join(t.TempDir(), "repo")
			writeConfig(t, filepath.Join(homeDir, ".agents", "config.yaml"), `apiVersion: agent-marketplace/v4`)
			writeConfig(t, filepath.Join(repoRoot, ".agents", "config.yaml"), `apiVersion: agent-marketplace/v4`)
			// Create local config for local scope tests.
			localCfg := filepath.Join(repoRoot, ".agents", "config.local.yaml")
			writeFile(t, localCfg, "apiVersion: agent-marketplace/v4\n")

			if tt.seedCache {
				cacheEntry := filepath.Join(cache.CacheDir(), cache.HashURL("ssh://git@example.com/skills.git"), "main")
				writeFile(t, filepath.Join(cacheEntry, ".gitkeep"), "cached\n")
			}

			withWorkingDir(t, repoRoot)

			output, err := executeCommand(tt.args...)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if tt.wantErrContains != "" && !strings.Contains(err.Error(), tt.wantErrContains) {
					t.Fatalf("expected error containing %q, got: %v", tt.wantErrContains, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v\n%s", err, output)
			}

			for _, want := range tt.wantContains {
				if !strings.Contains(output, want) {
					t.Errorf("expected output to contain %q, got:\n%s", want, output)
				}
			}
			for _, notWant := range tt.wantNotContains {
				if strings.Contains(output, notWant) {
					t.Errorf("expected output NOT to contain %q, got:\n%s", notWant, output)
				}
			}

			if tt.seedCache {
				// GarbageCollect removes orphaned cache subdirectories, not the root.
				seededHash := cache.HashURL("ssh://git@example.com/skills.git")
				seededPath := filepath.Join(cache.CacheDir(), seededHash)
				_, seededErr := os.Stat(seededPath)
				if tt.cacheRemoved && seededErr == nil {
					t.Error("expected seeded cache subdirectory to be removed")
				}
				if !tt.cacheRemoved && seededErr != nil {
					t.Errorf("expected seeded cache subdirectory to remain: %v", seededErr)
				}
			}

			if tt.configScope != "" {
				var cfgPath string
				switch tt.configScope {
				case "user":
					cfgPath = filepath.Join(homeDir, ".agents", "config.yaml")
				case "repo":
					cfgPath = filepath.Join(repoRoot, ".agents", "config.yaml")
				case "local":
					cfgPath = localCfg
				}
				_, statErr := os.Stat(cfgPath)
				if tt.configDeleted && statErr == nil {
					t.Errorf("expected config %s to be deleted", cfgPath)
				}
				if !tt.configDeleted && statErr != nil {
					t.Errorf("expected config %s to remain: %v", cfgPath, statErr)
				}
			}
		})
	}
}

func assertSkillLinkPresent(t *testing.T, root, name string) {
	t.Helper()
	path := filepath.Join(root, ".factory", "skills", name)
	if info, err := os.Lstat(path); err != nil {
		t.Fatalf("expected skill symlink to exist at %s: %v", path, err)
	} else if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected skill symlink at %s to be a symlink", path)
	}
	if _, err := os.Stat(filepath.Join(path, "SKILL.md")); err != nil {
		t.Fatalf("expected preserved skill symlink target to be reachable at %s: %v", path, err)
	}
}

func assertSkillLinkAbsent(t *testing.T, root, name string) {
	t.Helper()
	path := filepath.Join(root, ".factory", "skills", name)
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("expected skill symlink to be absent at %s", path)
	}
}
