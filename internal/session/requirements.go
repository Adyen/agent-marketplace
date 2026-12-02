package session

import (
	"errors"
	"strings"

	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/redact"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

// PrerequisiteState is the single marker a declared prerequisite carries in
// detail views' "Requires" section.
type PrerequisiteState int

const (
	PrerequisiteMet PrerequisiteState = iota
	PrerequisiteImplied
	PrerequisitePreview
	PrerequisiteExcluded
	PrerequisiteUnmet
)

// Marker returns the canonical display label for s.
func (s PrerequisiteState) Marker() string {
	switch s {
	case PrerequisiteMet:
		return "met"
	case PrerequisiteImplied:
		return "implied"
	case PrerequisitePreview:
		return "preview"
	case PrerequisiteExcluded:
		return "excluded"
	default:
		return "unmet"
	}
}

// PrerequisiteEntry is one valid declared prerequisite of a row's resource,
// precomputed when the snapshot rows are built.
type PrerequisiteEntry struct {
	Kind        ir.ResourceKind
	Name        string
	Hint        string // redacted provider hint; empty when undeclared
	State       PrerequisiteState
	UnmetReason resolver.UnmetRequirementReason
}

func prerequisiteKey(kind ir.ResourceKind, name string) string {
	return kind.String() + "\x00" + name
}

// RequirementHint returns the redacted provider hint declared on req, if any.
// Registry-authored hints may carry URL credentials, which are stripped before
// the text ever reaches a surface.
func RequirementHint(req catalog.Requirement) string {
	var hints []string
	if strings.TrimSpace(req.Registry) != "" {
		hints = append(hints, redactRequirementHint(req.Registry))
	}
	if strings.TrimSpace(req.Path) != "" {
		hints = append(hints, redactRequirementHint(req.Path))
	}
	return strings.Join(hints, " ")
}

func redactRequirementHint(value string) string {
	if strings.Contains(value, "://") {
		return redact.URLValue(value)
	}
	return redact.URL(value)
}

// AnnotatePrerequisiteRows precomputes each resolved row's prerequisite state:
// the Requires entries detail views list in declaration order and the unmet
// flag row warning markers read. Available and malformed rows carry no
// prerequisite state. Satisfaction is by kind and name, matching the
// resolver's own rule; unmet reasons come from the typed warnings the
// resolver emitted for this resolution.
func AnnotatePrerequisiteRows(rows []Row, resolved []resolver.ResolvedArtifact, preview []resolver.ResolvedArtifact, errs []error, expansion bool) {
	selected := make(map[string]bool, len(resolved)) // key → implied
	for _, a := range resolved {
		key := prerequisiteKey(a.Kind, a.Name)
		if implied, seen := selected[key]; !seen || !implied {
			selected[key] = a.Implied
		}
	}
	previewed := make(map[string]struct{}, len(preview))
	for _, a := range preview {
		previewed[prerequisiteKey(a.Kind, a.Name)] = struct{}{}
	}
	var unmet map[string]map[string]resolver.UnmetRequirementReason
	for _, err := range errs {
		var warning *resolver.UnmetRequirementWarning
		if !errors.As(err, &warning) {
			continue
		}
		if unmet == nil {
			unmet = map[string]map[string]resolver.UnmetRequirementReason{}
		}
		requirer := prerequisiteKey(warning.ResourceKind, warning.ResourceName)
		if unmet[requirer] == nil {
			unmet[requirer] = map[string]resolver.UnmetRequirementReason{}
		}
		unmet[requirer][prerequisiteKey(warning.Requirement.Kind, warning.Requirement.Name)] = warning.Reason
	}
	for i := range rows {
		r := &rows[i]
		if r.IsAvailable || r.IsMalformed {
			continue
		}
		r.Implied = r.Artifact.Implied && !r.Artifact.PreviewOnly
		if !r.Artifact.PreviewOnly {
			r.RequiredBy = append([]resolver.ResourceRef(nil), r.Artifact.RequiredBy...)
		}
		requirements := catalog.RequirementsFromResource(r.Artifact.Resource)
		if len(requirements) == 0 {
			continue
		}
		requirer := prerequisiteKey(r.Artifact.Kind, r.Artifact.Name)
		for _, req := range requirements {
			name := strings.TrimSpace(req.Name)
			if name == "" {
				continue
			}
			key := prerequisiteKey(req.Kind, name)
			entry := PrerequisiteEntry{Kind: req.Kind, Name: name, Hint: RequirementHint(req)}
			if implied, ok := selected[key]; ok {
				if implied {
					entry.State = PrerequisiteImplied
				}
			} else if _, ok := previewed[key]; ok && !expansion && unmet[requirer][key] != resolver.UnmetReasonExcluded {
				// A preview is advisory only. It cannot satisfy a requirement
				// under enabled expansion or override an explicit exclusion.
				entry.State = PrerequisitePreview
			} else if reason, isUnmet := unmet[requirer][key]; isUnmet {
				entry.UnmetReason = reason
				entry.State = PrerequisiteUnmet
				if reason == resolver.UnmetReasonExcluded {
					entry.State = PrerequisiteExcluded
				}
			} else {
				entry.State = PrerequisiteUnmet
			}
			r.Prerequisites = append(r.Prerequisites, entry)
			if entry.State == PrerequisiteUnmet || entry.State == PrerequisiteExcluded {
				r.HasUnmetPrerequisite = true
			}
		}
	}
}
