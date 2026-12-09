package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func combinedReleaseFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeCLIReleaseFixture(t, dir)
	cliSums, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
	if err != nil {
		t.Fatal(err)
	}
	writePackageMatrix(t, dir)
	writePackageSums(t, dir)
	guiSums, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
	if err != nil {
		t.Fatal(err)
	}
	putFile(t, dir, "SHA256SUMS", string(cliSums)+string(guiSums))
	return dir
}

func cliReleaseFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeCLIReleaseFixture(t, dir)
	return dir
}

func appendReleaseSum(t *testing.T, dir, line string) {
	t.Helper()
	path := filepath.Join(dir, "SHA256SUMS")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	putFile(t, dir, "SHA256SUMS", string(data)+line+"\n")
}

// spec: windows-contributor-foundation/green-native-ci-does-not-expand-downloads
// spec: windows-contributor-foundation/unapproved-payload-is-refused-before-upload
// spec: windows-contributor-foundation/incomplete-parity-blocks-promotion
// spec: gui-distribution/tagged-release-publishes-only-the-cli-payload
func TestApprovedReleasePayload(t *testing.T) {
	const tag = "v1.2.3"
	t.Run("approved CLI payload", func(t *testing.T) {
		dir := cliReleaseFixture(t)
		if err := run([]string{"check-release", "--dir", dir, "--tag", tag}); err != nil {
			t.Fatalf("approved payload rejected: %v", err)
		}
	})
	t.Run("GUI packages even with matching digests", func(t *testing.T) {
		if err := checkRelease(combinedReleaseFixture(t), tag); err == nil || !strings.Contains(err.Error(), "unexpected release asset") {
			t.Fatalf("GUI payload error = %v, want unexpected release asset", err)
		}
	})
	t.Run("Windows build with matching checksum", func(t *testing.T) {
		dir := cliReleaseFixture(t)
		name := "agent-marketplace-v1.2.3-windows-amd64"
		content := "unapproved Windows build"
		digest := sha256.Sum256([]byte(content))
		putFile(t, dir, name, content)
		appendReleaseSum(t, dir, fmt.Sprintf("%x  %s", digest, name))
		if err := checkRelease(dir, tag); err == nil || !strings.Contains(err.Error(), "unexpected release asset") {
			t.Fatalf("Windows payload error = %v, want unexpected release asset", err)
		}
	})
	for _, tc := range []struct {
		name   string
		mutate func(*testing.T, string)
	}{
		{"missing CLI", func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "agent-marketplace-v1.2.3-linux-amd64")); err != nil {
				t.Fatal(err)
			}
		}},
		{"late installer", func(t *testing.T, dir string) { putFile(t, dir, "windows-installer.msi", "installer") }},
		{"late archive", func(t *testing.T, dir string) { putFile(t, dir, "windows.zip", "archive") }},
		{"rogue ledger entry", func(t *testing.T, dir string) { appendReleaseSum(t, dir, strings.Repeat("0", 64)+"  rogue.zip") }},
		{"malformed ledger", func(t *testing.T, dir string) { appendReleaseSum(t, dir, "not a valid checksum line") }},
		{"invalid digest", func(t *testing.T, dir string) {
			putFile(t, dir, "SHA256SUMS", "not-a-digest  agent-marketplace-v1.2.3-linux-amd64\n")
		}},
		{"duplicate", func(t *testing.T, dir string) {
			data, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
			if err != nil {
				t.Fatal(err)
			}
			appendReleaseSum(t, dir, strings.Split(string(data), "\n")[0])
		}},
		{"incorrect digest", func(t *testing.T, dir string) { putFile(t, dir, "agent-marketplace-v1.2.3-linux-amd64", "changed") }},
		{"directory", func(t *testing.T, dir string) {
			path := filepath.Join(dir, "agent-marketplace-v1.2.3-linux-amd64")
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		{"symlink", func(t *testing.T, dir string) {
			path := filepath.Join(dir, "agent-marketplace-v1.2.3-linux-amd64")
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("agent-marketplace-v1.2.3-linux-arm64", path); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := cliReleaseFixture(t)
			tc.mutate(t, dir)
			if err := checkRelease(dir, tag); err == nil {
				t.Fatal("unapproved release payload accepted")
			}
		})
	}
}
