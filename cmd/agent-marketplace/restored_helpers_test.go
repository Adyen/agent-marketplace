package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func exactCacheTreeSnapshot(t *testing.T, root string) string {
	t.Helper()
	var entries []string
	if err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		content := ""
		switch {
		case info.Mode().IsRegular():
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			content = fmt.Sprintf("%x", data)
		case info.Mode()&os.ModeSymlink != 0:
			content, err = os.Readlink(path)
			if err != nil {
				return err
			}
		}
		entries = append(entries, fmt.Sprintf("%s|%s|%d|%d|%s", rel, info.Mode(), info.Size(), info.ModTime().UnixNano(), content))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	sort.Strings(entries)
	return strings.Join(entries, "\n")
}

func brokenSkillFrontmatter(name string) string {
	return `---
name: ` + name + `
description: [unterminated
metadata:
  tags:
    - broken
---

# Broken
`
}
