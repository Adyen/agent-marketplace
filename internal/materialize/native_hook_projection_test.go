package materialize

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type projectionSourceFixture struct {
	root       string
	definition string
	support    string
	resolved   resolver.ResolvedArtifact
}

func writeProjectionSource(t *testing.T, command string) projectionSourceFixture {
	t.Helper()
	root := t.TempDir()
	definition := filepath.Join(root, "hooks", "hooks.json")
	support := filepath.Join(root, "hooks", "guard.sh")
	if err := os.MkdirAll(filepath.Dir(definition), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd, _ := json.Marshal(command)
	data := []byte(`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":` + string(cmd) + `}]}]}}`)
	if err := os.WriteFile(definition, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(support, []byte("#!/bin/sh\necho witness\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cat, err := catalog.Load(root, "claude")
	if err != nil {
		t.Fatalf("catalog.Load: %v", err)
	}
	var entry *catalog.Entry
	for i := range cat.Entries {
		if cat.Entries[i].Kind == ir.KindHook {
			entry = &cat.Entries[i]
		}
	}
	if entry == nil {
		t.Fatalf("catalog entries = %#v, want one hook", cat.Entries)
	}
	return projectionSourceFixture{
		root:       root,
		definition: definition,
		support:    support,
		resolved: resolver.ResolvedArtifact{
			Entry:       *entry,
			RegistryURL: root,
			CatalogKey:  root,
			Source:      config.RepoCommitted,
			V4Kind:      config.V4SourceDirectory,
			Harnesses:   []hcc.Target{hcc.TargetFactory},
		},
	}
}

func writeFactoryProjectionDefinition(t *testing.T, data []byte) projectionSourceFixture {
	t.Helper()
	root := t.TempDir()
	definition := filepath.Join(root, ".factory", "hooks", "hooks.json")
	support := filepath.Join(root, ".factory", "hooks", "scripts", "run.sh")
	if err := os.MkdirAll(filepath.Dir(definition), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(support), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(definition, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(support, []byte("#!/bin/sh\necho witness\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cat, err := catalog.Load(root, "factory")
	if err != nil {
		t.Fatalf("catalog.Load: %v", err)
	}
	var entry *catalog.Entry
	for i := range cat.Entries {
		if cat.Entries[i].Kind == ir.KindHook {
			entry = &cat.Entries[i]
		}
	}
	if entry == nil {
		t.Fatalf("catalog entries = %#v, want one hook", cat.Entries)
	}
	return projectionSourceFixture{
		root:       root,
		definition: definition,
		support:    support,
		resolved: resolver.ResolvedArtifact{
			Entry:       *entry,
			RegistryURL: root,
			CatalogKey:  root,
			Source:      config.RepoCommitted,
			V4Kind:      config.V4SourceDirectory,
			Harnesses:   []hcc.Target{hcc.TargetFactory},
		},
	}
}

func oracleSourceKey(t *testing.T, root string) string {
	t.Helper()
	abs, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	identity := "local:" + filepath.Clean(abs)
	sum := sha256.Sum256([]byte(identity))
	raw := filepath.Base(root)
	var b strings.Builder
	lastDash := false
	for _, r := range raw {
		ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-'
		if !ok {
			if !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
			continue
		}
		b.WriteRune(r)
		lastDash = r == '-'
	}
	slug := strings.Trim(b.String(), "-.")
	if slug == "" {
		slug = "source"
	}
	return slug + "-" + hex.EncodeToString(sum[:])
}
