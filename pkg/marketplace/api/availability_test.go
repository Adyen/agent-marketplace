package api

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/admin"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/config"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"strings"
	"testing"
)

type availabilityMetadata struct {
	store.MetadataStore
	store.ManagedConfigurationStore
	change store.ManagedChange
	err    error
	reads  int
}

func (m *availabilityMetadata) CurrentManagedConfiguration(context.Context, store.MarketplaceID) (store.ManagedChange, error) {
	m.reads++
	return m.change, m.err
}

func (m *availabilityMetadata) ListCurrentRequirementCandidates(context.Context, store.MarketplaceID, store.RegistryID) ([]store.RequirementCandidate, error) {
	return nil, nil
}

func (m *availabilityMetadata) GetCurrentOccurrenceRoots(context.Context, store.ResourceCoordinate) (store.CurrentOccurrenceRoots, error) {
	return store.CurrentOccurrenceRoots{}, store.ErrNotFound
}

func availabilityFixture(t testing.TB) (*Server, *availabilityMetadata, admin.Snapshot, store.AssessedResourceRevision) {
	t.Helper()
	snapshot := admin.Snapshot{Version: 1, PolicyRevision: 3, LicensePolicy: admin.LicensePolicy{Allowlist: []string{"MIT"}, Undeclared: "reject"}, Registries: []admin.Registry{{ID: "reg", Generation: 2, Lifecycle: "active", Acquisition: store.AcquisitionMirror, License: "Apache-2.0"}}}
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	meta := &availabilityMetadata{change: store.ManagedChange{Marketplace: "market", Revision: 4, Snapshot: encoded}}
	server := NewServer(config.Config{Instance: config.Instance{ID: "market"}, Management: config.Management{Mode: "database"}}, meta, nil)
	rev := store.AssessedResourceRevision{ResourceRevision: store.ResourceRevision{Coordinate: store.ResourceCoordinate{Marketplace: "market", Registry: "reg", Kind: "skill", Name: "example"}, License: "MIT", ContentDigest: store.RevisionDigest("sha256:" + strings.Repeat("a", 64)), ArchiveDigest: store.ArchiveDigest("sha256:" + strings.Repeat("b", 64))}, Assessment: store.ResourceAssessment{Decision: store.AssessmentDecisionAllow}}
	return server, meta, snapshot, rev
}

// spec: marketplace-catalog-performance/unavailable-or-invalid-authority-rejects-public-requests
func TestManagedAvailabilityRejectsCorruptSnapshots(t *testing.T) {
	for _, mutate := range []func(*admin.Snapshot){
		func(s *admin.Snapshot) { s.Version = 0 },
		func(s *admin.Snapshot) { s.PolicyRevision = 0 },
		func(s *admin.Snapshot) { s.LicensePolicy.Undeclared = "typo" },
		func(s *admin.Snapshot) { s.DistributionPolicy.RejectedResources = "permit" },
		func(s *admin.Snapshot) { s.Registries[0].RejectedResources = "permit" },
		func(s *admin.Snapshot) { s.Registries[0].Generation = 0 },
		func(s *admin.Snapshot) { s.Registries[0].Lifecycle = "unknown" },
		func(s *admin.Snapshot) { s.Registries[0].Acquisition = "unknown" },
		func(s *admin.Snapshot) { s.Registries = append(s.Registries, s.Registries[0]) },
	} {
		server, meta, snapshot, _ := availabilityFixture(t)
		mutate(&snapshot)
		meta.change.Snapshot, _ = json.Marshal(snapshot)
		if _, err := server.loadAvailability(context.Background()); !errors.Is(err, store.ErrManagedStateCorrupt) {
			t.Fatalf("got %v", err)
		}
	}
}
