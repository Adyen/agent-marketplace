package config

import (
	"os/exec"
	"testing"
)

func BenchmarkProbeGitRoot(b *testing.B) {
	repo := b.TempDir()
	cmd := exec.Command("git", "init", "-q", repo)
	if out, err := cmd.CombinedOutput(); err != nil {
		b.Fatalf("git init: %v\n%s", err, out)
	}
	b.ReportAllocs()
	for b.Loop() {
		root, ok := probeGitRoot(repo)
		if !ok || root == "" {
			b.Fatalf("probeGitRoot(%q) = %q, %t", repo, root, ok)
		}
	}
}
