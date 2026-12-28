package harnesscompile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// spec: harness-compilation/sdk-refuses-a-backslash-artifact-path-before-writing
func TestMaterializeRefusesBackslashArtifactPathBeforeWriting(t *testing.T) {
	for _, parentExists := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing-parent", true: "existing-parent"}[parentExists], func(t *testing.T) {
			root := t.TempDir()
			if parentExists {
				if err := os.Mkdir(filepath.Join(root, "refs"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			result := &Result{Artifacts: []Artifact{
				{Path: "a/first.txt", Bytes: []byte("first")},
				{Path: `refs/a\b.txt`, Bytes: []byte("second")},
			}}
			if _, err := Materialize(result, root); err == nil {
				t.Fatal("backslash artifact path: Materialize succeeded")
			}
			if _, err := os.Stat(filepath.Join(root, "a", "first.txt")); !os.IsNotExist(err) {
				t.Fatalf("backslash artifact path published sibling: %v", err)
			}
			if _, err := os.Stat(filepath.Join(root, "refs", "a", "b.txt")); !os.IsNotExist(err) {
				t.Fatalf("backslash artifact path published nested Windows interpretation: %v", err)
			}
			if _, err := os.Stat(filepath.Join(root, "refs", `a\b.txt`)); !os.IsNotExist(err) {
				t.Fatalf("backslash artifact path published Unix literal name: %v", err)
			}
			refs := filepath.Join(root, "refs")
			if parentExists {
				refEntries, err := os.ReadDir(refs)
				if err != nil {
					t.Fatal(err)
				}
				if len(refEntries) != 0 {
					t.Fatalf("backslash artifact path wrote into existing refs: %v", refEntries)
				}
			} else if _, err := os.Stat(refs); !os.IsNotExist(err) {
				t.Fatalf("backslash artifact path created refs: %v", err)
			}
			entries, err := os.ReadDir(root)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), ".tmp-") {
					t.Fatalf("backslash artifact path left staging directory %s", entry.Name())
				}
			}
		})
	}

	root := t.TempDir()
	result := &Result{Artifacts: []Artifact{
		{Path: "a/first.txt", Bytes: []byte("first")},
		{Path: "refs/plain.txt", Bytes: []byte("second")},
	}}
	if _, err := Materialize(result, root); err != nil {
		t.Fatalf("slash-separated artifact paths: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(root, "a", "first.txt")); err != nil || string(got) != "first" {
		t.Fatalf("slash-separated sibling = %q, %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(root, "refs", "plain.txt")); err != nil || string(got) != "second" {
		t.Fatalf("slash-separated artifact = %q, %v", got, err)
	}
}
