package pipeline

import (
	"context"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
)

// spec: herdr-app-target/curated-herdr-source-shapes-place-through-the-generic-engine
func TestDeployedPlaceProfileReaderReturnsExactBuiltInProfile(t *testing.T) {
	raw, identity, err := targetprofile.BuiltinProfile("herdr-app")
	if err != nil {
		t.Fatal(err)
	}
	reader := deployedPlaceProfileReader(config.Intent{}, config.Evidence{}, nil, marketplace.DefaultCache())
	got, err := reader(context.Background(), identity, resolver.MarketplaceResolveModeCachedNoFetch)
	if err != nil || string(got) != string(raw) {
		t.Fatalf("built-in place profile = %q, %v", got, err)
	}
	identity.RevisionDigest = "sha256:0000000000000000000000000000000000000000000000000000000000000000"
	if _, err := reader(context.Background(), identity, resolver.MarketplaceResolveModeCachedNoFetch); err == nil {
		t.Fatal("built-in reader accepted a different exact profile identity")
	}
}
