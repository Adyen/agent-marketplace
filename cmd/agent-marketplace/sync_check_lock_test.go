package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// stateTreeSnapshot renders every path under the state root with its size, so a
// test can assert that a read-only command changed nothing at all.
func stateTreeSnapshot(t *testing.T, root string) string {
	t.Helper()
	var sb strings.Builder
	err := filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		if info.IsDir() {
			fmt.Fprintf(&sb, "%s dir\n", rel)
			return nil
		}
		fmt.Fprintf(&sb, "%s %d\n", rel, info.Size())
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return sb.String()
}
