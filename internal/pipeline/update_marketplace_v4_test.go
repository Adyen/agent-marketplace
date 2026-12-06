package pipeline

import (
	"context"
	"github.com/Adyen/agent-marketplace/internal/config"
	"testing"
)

func installV4MarketplaceLayer(t *testing.T, repo, configPath string, entry config.MarketplaceEntry, pins ...[]config.MarketplaceResourcePin) {
	t.Helper()
	if _, err := MutateMarketplaceLayer(context.Background(), repo, repo, configPath, config.UserPersonal, func(m *MarketplaceLayerMutation) error {
		for _, batch := range pins {
			if err := m.IncludePins(entry, batch); err != nil {
				return err
			}
		}
		return nil
	}, nil); err != nil {
		t.Fatalf("install: %v", err)
	}
}
