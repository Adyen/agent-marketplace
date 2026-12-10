package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type lifecycleLock struct {
	APIVersion string `yaml:"apiVersion"`
	Scope      string `yaml:"scope"`
	Registries []struct {
		URL    string `yaml:"url"`
		Ref    string `yaml:"ref"`
		Commit string `yaml:"commit"`
	} `yaml:"registries"`
}

func readLifecycleLock(t *testing.T, path string) ([]byte, lifecycleLock) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read lock %q: %v", path, err)
	}
	var lock lifecycleLock
	if err := yaml.Unmarshal(data, &lock); err != nil {
		t.Fatalf("parse lock %q: %v\n%s", path, err, data)
	}
	return data, lock
}

func assertMaterializedSkillContains(t *testing.T, repoRoot, name, want string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot, ".factory", "skills", name, "SKILL.md"))
	if err != nil {
		t.Fatalf("read materialized skill %q: %v", name, err)
	}
	if !strings.Contains(string(data), want) {
		t.Fatalf("materialized skill %q does not contain %q:\n%s", name, want, data)
	}
}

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
