package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"reflect"

	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
)

func DecodeAdvisoryReports(data string) ([]AdvisoryReport, error) {
	if data == "[]" {
		return nil, nil
	}
	var reports []AdvisoryReport
	if err := jsonv2.Unmarshal([]byte(data), &reports, jsonv2.RejectUnknownMembers(true)); err != nil {
		return nil, fmt.Errorf("unmarshal advisory reports: %w", err)
	}
	if len(reports) == 0 {
		return nil, nil
	}
	return reports, nil
}

// Validate returns an error if d is not a supported assessment decision.
func (d AssessmentDecision) Validate() error {
	switch d {
	case AssessmentDecisionAllow, AssessmentDecisionWarn, AssessmentDecisionReject:
		return nil
	default:
		return fmt.Errorf("invalid assessment decision %q", d)
	}
}

// Validate returns an error if status is not a supported advisory outcome.
func (status AdvisoryStatus) Validate() error {
	switch status {
	case AdvisoryComplete, AdvisoryCompleteWithCaveats, AdvisoryPartial, AdvisoryFailed, AdvisoryNotRun:
		return nil
	default:
		return fmt.Errorf("invalid advisory status %q", status)
	}
}

// FinalizeResourceAssessment validates an assessment's registry fields and
// returns a value with its canonical content digest populated. A supplied
// AssessmentDigest must already match the canonical identity. AssessedAt is
// recorded but deliberately excluded from that identity.
func FinalizeResourceAssessment(assessment ResourceAssessment) (ResourceAssessment, error) {
	if err := validateResourceAssessmentFields(assessment); err != nil {
		return ResourceAssessment{}, err
	}

	// Do not retain the caller's mutable slice backing array in the finalized
	// value. A zero-length findings list has one canonical representation.
	assessment.Findings = append([]Finding{}, assessment.Findings...)
	for i := range assessment.Findings {
		if assessment.Findings[i].Location != nil {
			location := *assessment.Findings[i].Location
			assessment.Findings[i].Location = &location
		}
	}
	if assessment.HostPackageIdentity != nil {
		identity := *assessment.HostPackageIdentity
		assessment.HostPackageIdentity = &identity
	}
	if len(assessment.AdvisoryReports) == 0 {
		assessment.AdvisoryReports = nil
	} else {
		reports := make([]AdvisoryReport, len(assessment.AdvisoryReports))
		copy(reports, assessment.AdvisoryReports)
		for i := range reports {
			reports[i].Findings = append([]AdvisoryFinding(nil), reports[i].Findings...)
		}
		assessment.AdvisoryReports = reports
	}
	digest, err := resourceAssessmentDigest(assessment)
	if err != nil {
		return ResourceAssessment{}, err
	}
	if err := checkResourceAssessmentDigest(assessment.AssessmentDigest, digest); err != nil {
		return ResourceAssessment{}, err
	}
	assessment.AssessmentDigest = digest
	return assessment, nil
}

func (a ResourceAssessment) Equal(other ResourceAssessment) bool {
	a.AssessedAt = other.AssessedAt
	return reflect.DeepEqual(a, other)
}

// Validate checks all required assessment fields and verifies that
// AssessmentDigest matches the assessment's canonical identity.
func (a ResourceAssessment) Validate() error {
	if a.AssessmentDigest == "" {
		return fmt.Errorf("assessment digest is required")
	}
	if err := validateResourceAssessmentFields(a); err != nil {
		return err
	}
	digest, err := resourceAssessmentDigest(a)
	if err != nil {
		return err
	}
	return checkResourceAssessmentDigest(a.AssessmentDigest, digest)
}

func checkResourceAssessmentDigest(provided, computed AssessmentDigest) error {
	if provided == "" {
		return nil
	}
	if err := validateSHA256Digest("assessment digest", string(provided)); err != nil {
		return err
	}
	if provided != computed {
		return fmt.Errorf("assessment digest %q does not match canonical identity %q", provided, computed)
	}
	return nil
}

type resourceAssessmentIdentity struct {
	Coordinate               ResourceCoordinate     `json:"coordinate"`
	ContentDigest            RevisionDigest         `json:"content_digest"`
	AnalyzerVersion          string                 `json:"analyzer_version"`
	PolicyDigest             PolicyDigest           `json:"policy_digest"`
	Decision                 AssessmentDecision     `json:"decision"`
	Findings                 []Finding              `json:"findings"`
	InspectionManifestDigest RevisionDigest         `json:"inspection_manifest_digest"`
	HostPackageIdentity      *targetprofile.Binding `json:"host_package_identity,omitempty"`
	AdvisoryReports          []AdvisoryReport       `json:"advisory_reports,omitempty"`
}

func resourceAssessmentDigest(assessment ResourceAssessment) (AssessmentDigest, error) {
	findings := assessment.Findings
	if len(findings) == 0 {
		findings = []Finding{}
	}
	canonical, err := json.Marshal(resourceAssessmentIdentity{
		Coordinate:               assessment.Coordinate,
		ContentDigest:            assessment.ContentDigest,
		AnalyzerVersion:          assessment.AnalyzerVersion,
		PolicyDigest:             assessment.PolicyDigest,
		Decision:                 assessment.Decision,
		Findings:                 findings,
		InspectionManifestDigest: assessment.InspectionManifestDigest,
		HostPackageIdentity:      assessment.HostPackageIdentity,
		AdvisoryReports:          assessment.AdvisoryReports,
	})
	if err != nil {
		return "", fmt.Errorf("marshal canonical resource assessment: %w", err)
	}
	sum := sha256.Sum256(canonical)
	return AssessmentDigest("sha256:" + hex.EncodeToString(sum[:])), nil
}

func validateResourceAssessmentFields(assessment ResourceAssessment) error {
	coordinateParts := [...]struct {
		label string
		value string
	}{
		{label: "marketplace", value: string(assessment.Coordinate.Marketplace)},
		{label: "registry", value: string(assessment.Coordinate.Registry)},
		{label: "kind", value: assessment.Coordinate.Kind},
		{label: "name", value: assessment.Coordinate.Name},
	}
	for _, part := range coordinateParts {
		if part.value == "" {
			return fmt.Errorf("resource coordinate %s is required", part.label)
		}
	}
	_, _, scoped := nameutil.SplitPlaceKind(assessment.Coordinate.Kind)
	if scoped {
		if !nameutil.IsPlacePackageName(assessment.Coordinate.Name) {
			return fmt.Errorf("invalid place package name %q", assessment.Coordinate.Name)
		}
		if assessment.HostPackageIdentity == nil {
			return fmt.Errorf("host package identity is required for scoped resource kind %q", assessment.Coordinate.Kind)
		}
		if err := assessment.HostPackageIdentity.ValidateFor(assessment.Coordinate.Kind, string(assessment.ContentDigest)); err != nil {
			return fmt.Errorf("invalid host package identity: %w", err)
		}
	} else {
		if assessment.HostPackageIdentity != nil {
			return fmt.Errorf("host package identity is only valid for scoped resource kinds")
		}
		if assessment.Coordinate.Kind == nameutil.TargetProfileKind && !nameutil.IsTargetIdentifier(assessment.Coordinate.Name) {
			return fmt.Errorf("invalid target profile name %q", assessment.Coordinate.Name)
		}
		if !IsMarketplaceResourceKind(assessment.Coordinate.Kind) && assessment.Coordinate.Kind != nameutil.TargetProfileKind {
			return fmt.Errorf("unsupported resource kind %q", assessment.Coordinate.Kind)
		}
	}
	if err := validateSHA256Digest("content digest", string(assessment.ContentDigest)); err != nil {
		return err
	}
	if assessment.AnalyzerVersion == "" {
		return fmt.Errorf("analyzer version is required")
	}
	if err := validateSHA256Digest("policy digest", string(assessment.PolicyDigest)); err != nil {
		return err
	}
	if err := assessment.Decision.Validate(); err != nil {
		return err
	}
	if err := validateSHA256Digest("inspection manifest digest", string(assessment.InspectionManifestDigest)); err != nil {
		return err
	}
	for i, finding := range assessment.Findings {
		if finding.Code == "" || finding.Severity == "" {
			return fmt.Errorf("finding %d requires code and severity", i)
		}
		if finding.Location != nil {
			location := finding.Location
			if location.Path == "" || location.Line < 0 || location.Column < 0 || location.StartByte < 0 || location.EndByte < location.StartByte {
				return fmt.Errorf("finding %d has invalid location", i)
			}
		}
	}
	if len(assessment.AdvisoryReports) > 0 && assessment.Coordinate.Kind != "skill" {
		return fmt.Errorf("advisory reports are only supported for skills")
	}
	seenTools := make(map[string]struct{}, len(assessment.AdvisoryReports))
	for i, report := range assessment.AdvisoryReports {
		if report.Tool == "" {
			return fmt.Errorf("advisory report %d requires a tool", i)
		}
		if _, exists := seenTools[report.Tool]; exists {
			return fmt.Errorf("duplicate advisory report tool %q", report.Tool)
		}
		seenTools[report.Tool] = struct{}{}
		if err := report.Status.Validate(); err != nil {
			return fmt.Errorf("advisory report %d: %w", i, err)
		}
		if (report.Status == AdvisoryFailed || report.Status == AdvisoryNotRun) && len(report.Findings) > 0 {
			return fmt.Errorf("advisory report %d with status %q cannot contain findings", i, report.Status)
		}
		for j, finding := range report.Findings {
			if finding.Code == "" || finding.Severity == "" || finding.Summary == "" {
				return fmt.Errorf("advisory report %d finding %d requires code, severity, and summary", i, j)
			}
		}
	}
	if assessment.AssessedAt.IsZero() {
		return fmt.Errorf("assessed at is required")
	}
	return nil
}

func validateSHA256Digest(label, digest string) error {
	const prefix = "sha256:"
	if len(digest) != len(prefix)+sha256.Size*2 || digest[:len(prefix)] != prefix {
		return fmt.Errorf("%s must be sha256:<64 lowercase hex>", label)
	}
	for _, c := range digest[len(prefix):] {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return fmt.Errorf("%s must be sha256:<64 lowercase hex>", label)
		}
	}
	return nil
}

func RestoreAssessmentBinding(a *ResourceAssessment, encoded sql.NullString) error {
	_, _, scoped := nameutil.SplitPlaceKind(a.Coordinate.Kind)
	if !scoped && !encoded.Valid {
		return nil
	}
	if encoded.Valid {
		if err := json.Unmarshal([]byte(encoded.String), &a.HostPackageIdentity); err != nil {
			return fmt.Errorf("decode assessment host package identity: %w", err)
		}
	}
	if !encoded.Valid || a.HostPackageIdentity == nil {
		return fmt.Errorf("missing assessment host package identity")
	}
	return a.Validate()
}
