package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/internal/session"
	"github.com/Adyen/agent-marketplace/internal/skill"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

func ks(v ...string) config.KindSelector {
	if len(v) == 0 {
		return config.KindSelector{}
	}
	return config.KindSelector{Include: v}
}

func buildBenchRows(n int) []row {
	registries := []struct{ url, name string }{
		{"git@example.com:security.git", "security"},
		{"git@example.com:infra.git", "infra"},
		{"git@example.com:platform.git", "platform"},
		{"git@example.com:team-frontend.git", "team-frontend"},
		{"git@example.com:team-backend.git", "team-backend"},
	}
	tagPools := [][]string{
		{"security", "audit", "compliance"},
		{"k8s", "helm", "infra"},
		{"platform", "observability", "metrics"},
		{"frontend", "react", "a11y"},
		{"backend", "go", "grpc"},
	}

	rows := make([]row, 0, n)
	for i := 0; i < n; i++ {
		reg := registries[i%len(registries)]
		tags := tagPools[i%len(tagPools)]
		name := fmt.Sprintf("skill-%s-%04d", reg.name, i)
		rows = append(rows, row{
			Artifact: resolver.ResolvedArtifact{
				Entry: catalog.Entry{
					Name: name,
					Tags: tags,
					Path: "/cache/" + name,
				},
				RegistryURL: reg.url,
			},
			RegistryURL:    reg.url,
			RegistryName:   reg.name,
			EnabledProject: i%3 == 0,
			IsAvailable:    i%3 != 0,
		})
	}
	return rows
}

func writeCaptureFixture(tb testing.TB, root, name string, size int) catalog.Entry {
	tb.Helper()
	path := filepath.Join(root, name+".md")
	content := name + strings.Repeat("x", size-len(name))
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		tb.Fatal(err)
	}
	return catalog.Entry{Kind: ir.KindSkill, Name: name, Path: path}
}

func captureTraversalFixture(tb testing.TB, count, size int) ([]resolver.ResolvedArtifact, map[string]session.CatalogInfo) {
	tb.Helper()
	root := tb.TempDir()
	selected := writeCaptureFixture(tb, root, "resolved", size-7)
	resolved := []resolver.ResolvedArtifact{{Entry: selected}, {Entry: selected}}
	catalogs := make(map[string]session.CatalogInfo)
	for _, key := range []string{"b", "a"} {
		loaded := session.CatalogInfo{}
		for i := count - 1; i >= 0; i-- {
			loaded.Entries = append(loaded.Entries, writeCaptureFixture(tb, root, fmt.Sprintf("%s-%02d", key, i), size))
		}
		for i := 1; i >= 0; i-- {
			entry := writeCaptureFixture(tb, root, fmt.Sprintf("%s-malformed-%d", key, i), size)
			loaded.Malformed = append(loaded.Malformed, skill.MalformedSkill{DirName: entry.Name, Path: entry.Path})
		}
		loaded.Entries = append(loaded.Entries, selected, catalog.Entry{})
		catalogs[key] = loaded
	}
	return resolved, catalogs
}
