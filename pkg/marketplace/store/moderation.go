package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
)

var (
	// ErrStaleResourceReview means the resource evidence or moderation state changed.
	ErrStaleResourceReview = errors.New("marketplace/store: stale resource review")

	// ErrInvalidModeration means the requested moderation action is unsupported.
	ErrInvalidModeration = errors.New("marketplace/store: invalid resource moderation action")
)

// ResourceModerationAction names one per-resource moderation operation.
type ResourceModerationAction string

const (
	// ResourceModerationAccept accepts the current content and security evidence.
	ResourceModerationAccept ResourceModerationAction = "accept"

	// ResourceModerationReject rejects the resource coordinate.
	ResourceModerationReject ResourceModerationAction = "reject"

	// ResourceModerationLift clears the coordinate's rejection.
	ResourceModerationLift ResourceModerationAction = "lift"
)

// ResourceModeration is the durable decision for one resource coordinate.
type ResourceModeration struct {
	AcceptedContentDigest  RevisionDigest
	AcceptedEvidenceDigest string
	Rejected               bool
}

// Apply returns moderation state after one authorized action.
func (m ResourceModeration) Apply(action ResourceModerationAction, content RevisionDigest, evidence string) (ResourceModeration, error) {
	switch action {
	case ResourceModerationAccept:
		m.AcceptedContentDigest, m.AcceptedEvidenceDigest = content, evidence
	case ResourceModerationReject:
		m.Rejected = true
	case ResourceModerationLift:
		m.Rejected = false
	default:
		return ResourceModeration{}, ErrInvalidModeration
	}
	return m, nil
}

// ResourceModerationReview combines current source evidence with its decision.
type ResourceModerationReview struct {
	Resource       AssessedResourceRevision
	Status         string
	EvidenceDigest string
	ReviewToken    string
}

// NewResourceModerationReview derives current status, evidence, and review token.
func NewResourceModerationReview(resource AssessedResourceRevision, moderation ResourceModeration) ResourceModerationReview {
	evidenceDigest := ResourceEvidenceDigest(resource.Assessment)
	status := "unreviewed"
	if moderation.Rejected {
		status = "rejected"
	} else if moderation.AcceptedContentDigest == resource.ContentDigest &&
		moderation.AcceptedEvidenceDigest == evidenceDigest {
		status = "accepted"
	}
	tokenData, _ := json.Marshal(struct {
		Coordinate             ResourceCoordinate `json:"coordinate"`
		ContentDigest          RevisionDigest     `json:"content_digest"`
		EvidenceDigest         string             `json:"evidence_digest"`
		AcceptedContentDigest  RevisionDigest     `json:"accepted_content_digest"`
		AcceptedEvidenceDigest string             `json:"accepted_evidence_digest"`
		Rejected               bool               `json:"rejected"`
	}{
		resource.Coordinate, resource.ContentDigest, evidenceDigest,
		moderation.AcceptedContentDigest, moderation.AcceptedEvidenceDigest, moderation.Rejected,
	})
	token := sha256.Sum256(tokenData)
	return ResourceModerationReview{
		Resource: resource, Status: status,
		EvidenceDigest: evidenceDigest, ReviewToken: "sha256:" + hex.EncodeToString(token[:]),
	}
}

func ResourceEvidenceDigest(assessment ResourceAssessment) string {
	findings := append([]Finding{}, assessment.Findings...)
	sort.Slice(findings, func(i, j int) bool {
		return jsonKey(findings[i]) < jsonKey(findings[j])
	})
	reports := make([]AdvisoryReport, len(assessment.AdvisoryReports))
	for i, report := range assessment.AdvisoryReports {
		reports[i] = report
		reports[i].Findings = append([]AdvisoryFinding{}, report.Findings...)
		sort.Slice(reports[i].Findings, func(a, b int) bool {
			return jsonKey(reports[i].Findings[a]) < jsonKey(reports[i].Findings[b])
		})
	}
	sort.Slice(reports, func(i, j int) bool {
		return jsonKey(reports[i]) < jsonKey(reports[j])
	})
	projection, _ := json.Marshal(struct {
		ContentDigest   RevisionDigest   `json:"content_digest"`
		AnalyzerVersion string           `json:"analyzer_version"`
		Findings        []Finding        `json:"findings"`
		AdvisoryReports []AdvisoryReport `json:"advisory_reports"`
	}{
		assessment.ContentDigest, assessment.AnalyzerVersion, findings, reports,
	})
	digest := sha256.Sum256(projection)
	return "sha256:" + hex.EncodeToString(digest[:])
}

func jsonKey(value any) string {
	data, _ := json.Marshal(value)
	return string(data)
}
