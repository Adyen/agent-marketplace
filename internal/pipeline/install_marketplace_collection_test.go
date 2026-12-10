package pipeline

import (
	"context"
	"github.com/Adyen/agent-marketplace/internal/config"
	"path/filepath"
)

func mutateRollbackMarketplace(path string, entry config.MarketplaceEntry, pins []config.MarketplaceResourcePin, sync func() ([]error, error)) ([]error, error) {
	repo := filepath.Dir(filepath.Dir(path))
	return MutateMarketplaceLayer(context.Background(), repo, repo, path, config.RepoCommitted, func(m *MarketplaceLayerMutation) error {
		return m.IncludePins(entry, pins)
	}, sync)
}
