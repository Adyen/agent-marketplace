package api

import (
	"context"
	"errors"
	"fmt"

	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

func (s *Server) publishedPlaceEvidence(ctx context.Context, revision store.AssessedResourceRevision) (*PublishedEvidence, error) {
	binding := revision.Assessment.HostPackageIdentity
	if binding == nil {
		return nil, fmt.Errorf("place revision has no published profile binding")
	}
	profileBytes, identity, err := targetprofile.BuiltinProfile(binding.ProfileIdentity.TargetID)
	if err != nil || identity != binding.ProfileIdentity {
		return nil, nil
	}
	profile, err := targetprofile.Parse(profileBytes, identity)
	if err != nil {
		return nil, err
	}
	limit := s.artifactLimit()
	raw, err := s.readPayloadBlob(ctx, revision.ArchiveDigest, limit)
	var manualSetup []string
	switch {
	case errors.Is(err, store.ErrNotFound):
		return nil, nil
	case errors.Is(err, errPayloadReadLimit):
		// The profile and indexed revision still provide evidence.
	case err != nil:
		return nil, err
	case int64(len(raw)) <= limit:
		archive, err := hccartifact.DecodeContentArchive(raw)
		if err != nil {
			return nil, err
		}
		manualSetup, err = archive.PlaceManualSetup()
		if err != nil {
			return nil, err
		}
	}
	targetID, localKind, scoped := nameutil.SplitPlaceKind(revision.Coordinate.Kind)
	if !scoped || targetID != identity.TargetID {
		return nil, fmt.Errorf("place revision kind does not match its profile")
	}
	kind, ok := profile.Kinds[localKind]
	if !ok {
		return nil, fmt.Errorf("place revision kind %q is not supported by its profile", revision.Coordinate.Kind)
	}
	evidence := &PublishedEvidence{
		TargetID: targetID, ProfileRevision: identity.RevisionDigest,
		PackageRevision: string(revision.ContentDigest), ManualSetup: manualSetup,
		Verification: PublishedVerification{Outcome: "not-configured", Verified: false},
		Findings:     append([]store.Finding(nil), revision.Assessment.Findings...),
	}
	if kind.Verify != "" {
		if check, exists := profile.Checks[kind.Verify]; exists {
			evidence.Check = &PublishedCheck{Name: kind.Verify, Scope: check.Scope}
			evidence.Verification.Outcome = "declared"
		}
	}
	for _, observation := range profile.Host.Verified {
		evidence.HostObservations = append(evidence.HostObservations, PublishedHostObservation{
			Range: observation.Range, Date: observation.Date, Evidence: observation.Evidence,
		})
	}
	if requires, err := exactPlaceResourceRequirements(revision, targetID); err != nil {
		return nil, err
	} else if requires != nil {
		evidence.Requires = *requires
	}
	return evidence, nil
}
