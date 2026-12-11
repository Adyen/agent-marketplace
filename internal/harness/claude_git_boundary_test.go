package harness

import (
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"os"
	"path/filepath"
	"testing"
)

// spec: claude-native-configuration/nonadministrative-roots-remain-eligible
func TestClaudeConfigurationGitBoundaryPreservesDisjointRoots(t *testing.T) {
	for _, ancestor := range []bool{false, true} {
		t.Run(map[bool]string{false: "repo-sibling", true: "ancestor"}[ancestor], func(t *testing.T) {
			home, repo := t.TempDir(), t.TempDir()
			admin := filepath.Join(repo, ".git")
			if err := os.MkdirAll(admin, 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("HOME", home)
			t.Setenv("GIT_DIR", admin)
			t.Setenv("GIT_COMMON_DIR", "")
			root := filepath.Join(repo, "account")
			if ancestor {
				root = repo
			}
			t.Setenv("CLAUDE_CONFIG_DIR", root)
			if destinations, err := ResolveDestinations(hcc.TargetClaude, true, repo); err != nil || len(destinations) != 2 {
				t.Fatalf("nonadministrative root refused: %v, %+v", err, destinations)
			}
		})
	}
}
