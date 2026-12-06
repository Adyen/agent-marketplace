package catalog

import (
	"errors"
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"os"
	"path/filepath"
	"testing"
)

// spec: registry-symlink-containment/primary-ingestion-refuses-foreign-payload-aliases
func TestStatOnlyBundleProbesRetainRefusal(t *testing.T) {
	for _, marker := range []string{"SKILL.md", ".factory-plugin/plugin.json"} {
		t.Run(marker, func(t *testing.T) {
			root, outside := t.TempDir(), t.TempDir()
			foreign := filepath.Join(outside, "marker")
			if err := os.WriteFile(foreign, []byte("inert foreign marker"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(filepath.Join(root, marker)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(foreign, filepath.Join(root, marker)); err != nil {
				t.Fatal(err)
			}
			source, err := fsboundary.OpenSourceFS(root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = source.Close() })
			var matched bool
			if marker == "SKILL.md" {
				matched = hasRootSkill(source)
			} else {
				matched = hasExplicitBundleMarker(source)
			}
			if matched || !errors.Is(source.Refusal(), fsboundary.ErrUnsafePath) {
				t.Fatalf("boolean marker probe lost typed refusal: matched=%v refusal=%v", matched, source.Refusal())
			}
		})
	}
}

// spec: registry-symlink-containment/contained-primary-directory-aliases-retain-factory-catalog-content
func TestLoadFactoryContainedDirectoryAliases(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"workspace/skills/good", "authored/commands"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{
		"workspace/skills/good/SKILL.md": "---\nname: good\ndescription: valid sibling\n---\n\ninert skill body\n",
		"authored/commands/probe.md":     "---\ndescription: contained command control\n---\n\ninert command body\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, target := range map[string]string{".factory": "workspace", "workspace/commands": "../authored/commands"} {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	payload := filepath.Join(root, "authored", "commands", "probe.md")
	before, err := os.Stat(payload)
	if err != nil {
		t.Fatal(err)
	}
	cat, err := Load(root, "factory")
	if err != nil {
		t.Fatal(err)
	}
	goodFound, commandFound := false, false
	for _, entry := range cat.Entries {
		goodFound = goodFound || entry.Name == "good" && entry.Description == "valid sibling"
		commandFound = commandFound || entry.Name == "probe" && entry.Description == "contained command control"
	}
	if !goodFound || !commandFound {
		t.Fatalf("contained Factory directory alias lost authored resources: %+v %+v", cat.Entries, cat.Diagnostics)
	}
	if _, err := cat.Discover(root, "factory"); err != nil {
		t.Fatalf("contained directory aliases recorded a source refusal: %v", err)
	}
	if after, err := os.Stat(payload); err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) {
		t.Fatalf("Factory alias ingestion changed source metadata: %v", err)
	}
}

// spec: registry-symlink-containment/unsafe-factory-directory-aliases-refuse-publication
func TestLoadFactoryUnsafeDirectoryAliases(t *testing.T) {
	for _, shape := range []string{"escaped", "dangling", "external-return"} {
		t.Run(shape, func(t *testing.T) {
			root, outside := t.TempDir(), t.TempDir()
			for _, dir := range []string{".factory/skills/good", "authored/commands"} {
				if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			good := []byte("---\nname: good\ndescription: valid sibling\n---\n\ninert skill body\n")
			if err := os.WriteFile(filepath.Join(root, ".factory", "skills", "good", "SKILL.md"), good, 0o644); err != nil {
				t.Fatal(err)
			}
			foreign := filepath.Join(outside, "probe.md")
			foreignBytes := []byte("---\ndescription: foreign command control\n---\n\nforeign command bytes\n")
			if err := os.WriteFile(foreign, foreignBytes, 0o640); err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat(foreign)
			if err != nil {
				t.Fatal(err)
			}
			control, err := Load(root, "factory")
			if err != nil || len(control.Entries) != 1 || control.Entries[0].Name != "good" {
				t.Fatalf("Factory sibling control failed: %+v %v", control, err)
			}
			target := outside
			switch shape {
			case "dangling":
				target = "missing"
			case "external-return":
				target = filepath.Join(outside, "return")
				if err := os.Symlink(filepath.Join(root, "authored", "commands"), target); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink(target, filepath.Join(root, ".factory", "commands")); err != nil {
				t.Fatal(err)
			}
			cat, err := Load(root, "factory")
			if err != nil && !errors.Is(err, fsboundary.ErrUnsafePath) {
				t.Fatalf("Factory directory refusal lost its typed identity: %v", err)
			}
			if err == nil {
				if len(cat.Entries) != 1 || cat.Entries[0].Name != "good" {
					t.Fatalf("unsafe Factory alias imported bytes or lost its valid sibling: %+v", cat.Entries)
				}
				if _, err := cat.Discover(root, "factory"); !errors.Is(err, fsboundary.ErrUnsafePath) {
					t.Fatalf("catalog directory refusal was downgraded: %v", err)
				}
			}
			if _, err := Discover(root, "factory"); !errors.Is(err, fsboundary.ErrUnsafePath) {
				t.Fatalf("publication directory refusal was downgraded: %v", err)
			}
			if data, err := os.ReadFile(foreign); err != nil || string(data) != string(foreignBytes) {
				t.Fatalf("Factory refusal changed external bytes: %q %v", data, err)
			}
			if after, err := os.Stat(foreign); err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) {
				t.Fatalf("Factory refusal changed external metadata: %v", err)
			}
		})
	}
}
