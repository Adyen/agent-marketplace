package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// createV4GitRegistry gives the local bare fixture a hostless file:// origin,
// keeping Git acquisition distinct from a live v4 directory source.
func createV4GitRegistry(t *testing.T, bareName string) (string, string) {
	t.Helper()
	origin, working := createBareRepoWithWorkingClone(t, bareName)
	return "file://" + filepath.ToSlash(origin), working
}

// writeCollection creates a COLLECTION.yaml file at
// <repoDir>/collections/<dirName>/COLLECTION.yaml.
func writeCollection(t *testing.T, repoDir, dirName, content string) {
	t.Helper()
	colDir := filepath.Join(repoDir, "collections", dirName)
	writeFile(t, filepath.Join(colDir, "COLLECTION.yaml"), strings.TrimSpace(content)+"\n")
}
