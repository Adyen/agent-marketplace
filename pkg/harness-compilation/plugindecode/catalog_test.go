package plugindecode_test

import (
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/plugindecode"
	"testing"
)

func decodeCatalog(t *testing.T, files map[string]string, format string) (*plugindecode.Catalog, error) {
	t.Helper()
	catalog, _, err := plugindecode.DecodeCatalog(writePackage(t, files), format)
	return catalog, err
}

// spec: plugin-packages/duplicate-catalog-entry-names-are-refused
func TestDecodeCatalogDuplicateEntryNamesAreRefused(t *testing.T) {
	catalog, err := decodeCatalog(t, map[string]string{
		".claude-plugin/marketplace.json": `{"name": "team", "owner": {"name": "t"}, "plugins": [
			{"name": "dup", "source": "./plugins/one"},
			{"name": "dup", "source": {"source": "github", "repo": "org/two"}},
			{"name": "ok", "source": "./plugins/ok"}]}`,
	}, "claude-marketplace")
	if err != nil {
		t.Fatalf("DecodeCatalog() error = %v", err)
	}
	if len(catalog.Entries) != 3 {
		t.Fatalf("entries = %d, want 3", len(catalog.Entries))
	}
	duplicates := 0
	for _, entry := range catalog.Entries {
		if entry.Name == "dup" {
			duplicates++
			if entry.Installable {
				t.Fatalf("duplicate entry %q stayed installable: %#v", entry.Name, entry)
			}
			if entry.Diagnostic == nil || entry.Diagnostic.Code != "plugin.catalog.duplicate-entry" {
				t.Fatalf("duplicate entry %q diagnostic = %v, want plugin.catalog.duplicate-entry", entry.Name, entry.Diagnostic)
			}
		}
	}
	if duplicates != 2 {
		t.Fatalf("duplicate copies reported = %d, want 2", duplicates)
	}
	if !catalog.Entries[2].Installable {
		t.Fatal("the non-duplicate sibling entry must stay installable")
	}
}
