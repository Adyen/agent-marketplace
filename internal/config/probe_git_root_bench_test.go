package config

import (
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/testutil"
)

func BenchmarkProbeGitRoot(b *testing.B) {
	testutil.IsolateGitEnvironment(b)
	repo := b.TempDir()
	cmd := exec.Command("git", "init", "-q", repo)
	if out, err := cmd.CombinedOutput(); err != nil {
		b.Fatalf("git init: %v\n%s", err, out)
	}
	want, err := filepath.EvalSymlinks(repo)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		root, ok := probeGitRoot(repo)
		if !ok || root != want {
			b.Fatalf("probeGitRoot(%q) = %q, %t; want canonical %q", repo, root, ok, want)
		}
	}
}
