package main

import (
	"os"
	"strings"
	"sync"
	"testing"
)

var rootOnce sync.Once

func chdirRoot(t *testing.T) {
	t.Helper()
	var err error
	rootOnce.Do(func() { err = os.Chdir("../..") })
	if err != nil {
		t.Fatal(err)
	}
}

// spec: harness-tool-catalogs/stale-generated-reference-fails-the-check
func TestGeneratedReferenceIsCurrent(t *testing.T) {
	chdirRoot(t)
	doc, err := generate()
	if err != nil {
		t.Fatal(err)
	}
	current, err := os.ReadFile(docPath)
	if err != nil {
		t.Fatalf("%s is missing: run make catalog-docs", docPath)
	}
	if string(current) != string(doc) {
		t.Fatalf("%s is stale: run make catalog-docs", docPath)
	}
}

// spec: plugin-policy-catalogs/stale-plugin-support-reference-fails-the-check
func TestPluginSupportReferenceIsCurrent(t *testing.T) {
	chdirRoot(t)
	doc, err := generatePluginSupport()
	if err != nil {
		t.Fatal(err)
	}
	current, err := os.ReadFile(pluginDocPath)
	if err != nil {
		t.Fatalf("%s is missing: run make catalog-docs", pluginDocPath)
	}
	if string(current) != string(doc) {
		t.Fatalf("%s is stale: run make catalog-docs", pluginDocPath)
	}
}

// spec: plugin-policy-catalogs/the-reference-shows-differing-scope-statuses
func TestPluginSupportShowsClaudeNativeStatusByScope(t *testing.T) {
	chdirRoot(t)
	doc, err := generatePluginSupport()
	if err != nil {
		t.Fatal(err)
	}
	want := "user: verified, repo: unverified"
	if !strings.Contains(string(doc), want) {
		t.Fatalf("plugin support reference omits Claude's per-scope native status %q:\n%s", want, doc)
	}
}
