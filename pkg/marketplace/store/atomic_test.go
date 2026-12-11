package store_test

import (
	"crypto/sha256"
	"encoding/hex"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"strings"
	"testing"
	"time"
)

func sha256Digest(data []byte) string {
	h := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(h[:])
}

func assessmentFor(t *testing.T, rev store.ResourceRevision, inspectionDigest string) store.ResourceAssessment {
	t.Helper()
	assessment, err := store.FinalizeResourceAssessment(store.ResourceAssessment{
		Coordinate: rev.Coordinate, ContentDigest: rev.ContentDigest,
		AnalyzerVersion: "test/v1", PolicyDigest: store.PolicyDigest("sha256:" + strings.Repeat("b", 64)),
		Decision: store.AssessmentDecisionAllow, InspectionManifestDigest: store.RevisionDigest(inspectionDigest), AssessedAt: time.Unix(1, 0).UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return assessment
}
