package main

import (
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"os"
	"testing"
)

func readExactManifestLock(t *testing.T, name string) lockfile.Document {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := lockfile.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func writeExactManifestLock(t *testing.T, name string, doc lockfile.Document) {
	t.Helper()
	data, err := lockfile.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, data, 0o644); err != nil {
		t.Fatal(err)
	}
}
