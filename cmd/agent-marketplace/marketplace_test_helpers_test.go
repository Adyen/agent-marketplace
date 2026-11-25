package main

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

func testAssessedMarketplaceRevision(t testing.TB, revision store.ResourceRevision) store.AssessedResourceRevision {
	t.Helper()
	assessment, err := store.FinalizeResourceAssessment(store.ResourceAssessment{
		Coordinate:               revision.Coordinate,
		ContentDigest:            revision.ContentDigest,
		AnalyzerVersion:          "agent-marketplace-test/v1",
		PolicyDigest:             store.PolicyDigest("sha256:" + strings.Repeat("c", 64)),
		Decision:                 store.AssessmentDecisionAllow,
		InspectionManifestDigest: store.RevisionDigest("sha256:" + strings.Repeat("d", 64)),
		AssessedAt:               time.Unix(1, 0).UTC(),
	})
	if err != nil {
		t.Fatalf("finalize Marketplace test assessment: %v", err)
	}
	return store.AssessedResourceRevision{
		ResourceRevision: revision,
		Assessment:       assessment,
		Occurrence: store.ResourceOccurrence{
			Coordinate:     revision.Coordinate,
			ContentDigest:  revision.ContentDigest,
			Commit:         strings.Repeat("e", 40),
			ManifestDigest: store.RevisionDigest("sha256:" + strings.Repeat("f", 64)),
		},
	}
}

func writeMarketplaceRevision(w io.Writer, revision store.AssessedResourceRevision) error {
	availability := mpapi.AvailabilityAvailable
	if revision.Revocation != nil {
		availability = mpapi.AvailabilityRevoked
	}
	return json.NewEncoder(w).Encode(struct {
		store.AssessedResourceRevision
		CurrentAvailability map[string]mpapi.Availability `json:"current_availability"`
	}{
		AssessedResourceRevision: revision,
		CurrentAvailability:      map[string]mpapi.Availability{"availability": availability},
	})
}
