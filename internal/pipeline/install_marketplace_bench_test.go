package pipeline

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Adyen/agent-marketplace/internal/cache"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

func BenchmarkMarketplaceInstallWarmRegistries(b *testing.B) {
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	b.Cleanup(func() { slog.SetDefault(previousLogger) })
	opts, ec, plan, fetches := marketplaceInstallWarmRegistryFixture(b, time.Millisecond)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := checkMarketplaceInstallCollision(context.Background(), opts, ec, plan); err != nil {
			b.Fatal(err)
		}
		if _, err := syncAfterInstall(context.Background(), opts, nil, silentSyncOptsForInstall(opts)...); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(fetches.Load())/float64(b.N), "refreshes/op")
}

func marketplaceInstallWarmRegistryFixture(tb testing.TB, fetchDelay time.Duration) (InstallOptions, *config.EffectiveConfig, *marketplace.PreparedInstall, *atomic.Int32) {
	tb.Helper()
	home := tb.TempDir()
	repo := tb.TempDir()
	tb.Setenv("HOME", home)
	config.SetTestOrganizationConfigPath(tb, filepath.Join(home, "missing-org.yaml"))
	registryURL := "https://example.com/registry.git"
	registryCache := cache.RegistryCachePath(registryURL, "main")
	if err := os.MkdirAll(registryCache, 0o755); err != nil {
		tb.Fatal(err)
	}
	configPath := config.ProjectConfigPath(repo)
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte("apiVersion: agent-marketplace/v4\nharnesses: [factory]\nsources:\n  warm: {git: "+registryURL+", ref: main}\nresources:\n  warm: {all: true}\n"), 0o644); err != nil {
		tb.Fatal(err)
	}
	var fetches atomic.Int32
	opts := InstallOptions{
		RepoRoot: repo,
		CatalogOption: []catalog.LoadOption{
			catalog.WithCloneOrPull(func(url, _ string) (string, error) {
				if url == registryURL {
					fetches.Add(1)
					time.Sleep(fetchDelay)
				}
				return registryCache, nil
			}),
			catalog.WithDiscoverFunc(func(string, string) (catalog.LoadedCatalog, error) { return catalog.LoadedCatalog{}, nil }),
		},
	}
	cfg := &config.Config{APIVersion: config.APIVersionV4, Harnesses: []string{"factory"}, Registries: []config.RegistryEntry{{URL: registryURL, Ref: "main", V4Kind: config.V4SourceGit, Default: true}}}
	plan := &marketplace.PreparedInstall{
		Entry:    config.MarketplaceEntry{URL: "https://market.example", InstanceID: "mp"},
		Pin:      config.MarketplaceResourcePin{RegistryID: "src", Kind: "skill", Name: "review"},
		Resolved: resolver.ResolvedArtifact{Entry: catalog.Entry{Kind: ir.KindSkill, Name: "review"}},
	}
	return opts, &config.EffectiveConfig{Merged: cfg}, plan, &fetches
}
