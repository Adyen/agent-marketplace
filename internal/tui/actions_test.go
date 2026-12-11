package tui

import (
	"context"
	pkgcatalog "github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/session"
	"github.com/Adyen/agent-marketplace/internal/skill"
)

func readSnapshot(ctx context.Context, repoRoot, homeDir string, mode catalogLoadMode) snapshotLoadedMsg {
	return readSnapshotForWorkspace(ctx, defaultTUIWorkspace(repoRoot), homeDir, mode)
}

func swapDiscoverSkills(fn func(dir string) ([]pkgcatalog.Entry, []skill.MalformedSkill, error)) func() {
	prev := session.DiscoverCatalog
	session.DiscoverCatalog = func(dir, sourceHarness string) (session.CatalogInfo, error) {
		entries, malformed, err := fn(dir)
		if err != nil {
			return session.CatalogInfo{}, err
		}
		return session.CatalogInfo{
			Entries:   entries,
			Malformed: malformed,
			Resources: pkgcatalog.EntriesResources(entries),
		}, nil
	}
	return func() {
		session.DiscoverCatalog = prev
	}
}
