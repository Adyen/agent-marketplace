package marketplace

import (
	"encoding/json"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"net/http"
	"strings"
	"time"
)

func assessedRevision(revision store.ResourceRevision, inspectionDigest ...string) store.AssessedResourceRevision {
	inspection := "sha256:" + strings.Repeat("d", 64)
	if len(inspectionDigest) > 0 {
		inspection = inspectionDigest[0]
	}
	assessment, err := store.FinalizeResourceAssessment(store.ResourceAssessment{
		Coordinate: revision.Coordinate, ContentDigest: revision.ContentDigest,
		AnalyzerVersion: "test-analyzer", PolicyDigest: store.PolicyDigest("sha256:" + strings.Repeat("c", 64)),
		Decision: store.AssessmentDecisionAllow, InspectionManifestDigest: store.RevisionDigest(inspection),
		AssessedAt: time.Unix(1, 0).UTC(),
	})
	if err != nil {
		panic(err)
	}
	return store.AssessedResourceRevision{
		ResourceRevision: revision,
		Assessment:       assessment,
		Occurrence: store.ResourceOccurrence{
			Coordinate: revision.Coordinate, ContentDigest: revision.ContentDigest,
			Commit: strings.Repeat("a", 40), ManifestDigest: store.RevisionDigest("sha256:" + strings.Repeat("b", 64)),
		},
	}
}

func assessedRevisionOccurrence(revision store.ResourceRevision, commit, manifestDigest string) store.AssessedResourceRevision {
	assessed := assessedRevision(revision)
	assessed.Occurrence.Commit = commit
	assessed.Occurrence.ManifestDigest = store.RevisionDigest(manifestDigest)
	return assessed
}

func writeTestWellKnown(w http.ResponseWriter, instanceID string) {
	_ = json.NewEncoder(w).Encode(mpapi.DefaultWellKnown(instanceID, "https://example.com", "https://example.com"))
}

func writeTestRegistry(w http.ResponseWriter, src store.Registry) {
	_ = json.NewEncoder(w).Encode(mpapi.RegistryDTO{
		ID: src.ID, Slug: src.Slug, Aliases: src.Aliases, Origins: src.Origins,
		Ref: src.Ref, Roots: src.Roots, Acquisition: src.Acquisition,
		License: src.License, Listed: src.Listed,
	})
}
