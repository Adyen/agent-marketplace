package plugindecode_test

import (
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/plugindecode"
	"path/filepath"
	"testing"
)

// decodeCatalogEntry decodes the catalog rooted in files and decodes the
// named entry's plugin root through the catalog's entry-overlay policy.
func decodeCatalogEntry(t *testing.T, files map[string]string, format, entryName string) (*ir.Plugin, []*diag.Diagnostic, error) {
	t.Helper()
	root := writePackage(t, files)
	catalog, _, err := plugindecode.DecodeCatalog(root, format)
	if err != nil {
		t.Fatalf("DecodeCatalog() error = %v", err)
	}
	for i := range catalog.Entries {
		entry := &catalog.Entries[i]
		if entry.Name != entryName {
			continue
		}
		pluginRoot := root
		if entry.Source.Kind == "path" && entry.Source.Path != "." {
			pluginRoot = filepath.Join(root, filepath.FromSlash(entry.Source.Path))
		}
		return plugindecode.DecodeEntry(pluginRoot, format, *entry)
	}
	t.Fatalf("catalog entry %q not found", entryName)
	return nil, nil, nil
}

func memberKeySet(p *ir.Plugin) map[string]bool {
	set := map[string]bool{}
	for _, m := range p.Members {
		set[m.Key()] = true
	}
	return set
}

// spec: plugin-packages/relative-entry-resolves-against-the-catalog-root
func TestDecodeEntryStrictFalseWithoutComponentsKeepsManifest(t *testing.T) {
	plugin, _, err := decodeCatalogEntry(t, map[string]string{
		".claude-plugin/marketplace.json": `{"name": "team", "plugins": [
			{"name": "plain", "source": "./plain", "strict": false, "description": "entry description"}]}`,
		"plain/.claude-plugin/plugin.json": `{"name": "plain", "description": "manifest description"}`,
		"plain/skills/a/SKILL.md":          "---\nname: a\ndescription: d\n---\nbody\n",
	}, "claude-marketplace", "plain")
	if err != nil {
		t.Fatalf("DecodeEntry() error = %v", err)
	}
	keys := memberKeySet(plugin)
	if len(keys) != 1 || !keys["skill/a"] {
		t.Fatalf("member keys = %v, want only skill/a", keys)
	}
}
