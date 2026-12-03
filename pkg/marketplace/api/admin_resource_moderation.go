package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

type adminResourceReview struct {
	RegistryID         store.RegistryID         `json:"registry_id"`
	Kind               string                   `json:"kind"`
	Name               string                   `json:"name"`
	Status             string                   `json:"status"`
	ContentDigest      store.RevisionDigest     `json:"content_digest"`
	EvidenceDigest     string                   `json:"evidence_digest"`
	ReviewToken        string                   `json:"review_token"`
	AssessmentDecision store.AssessmentDecision `json:"assessment_decision"`
	Findings           []store.Finding          `json:"findings"`
	AdvisoryReports    []store.AdvisoryReport   `json:"advisory_reports"`
}

func (s *Server) handleAdminResourceModeration(w http.ResponseWriter, r *http.Request, route string) bool {
	parts := strings.Split(route, "/")
	if parts[0] != "registries" {
		return false
	}
	if len(parts) == 3 && parts[1] != "" && parts[2] == "resources" {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeAdminError(w, http.StatusMethodNotAllowed, "method_not_allowed", "This resource administration operation is not supported.")
			return true
		}
		s.handleAdminResourceList(w, r, store.RegistryID(parts[1]))
		return true
	}
	if len(parts) == 6 && parts[1] != "" && parts[2] == "resources" &&
		parts[3] != "" && parts[4] != "" && parts[5] == "moderation" {
		if r.Method != http.MethodPost {
			writeAdminError(w, http.StatusMethodNotAllowed, "method_not_allowed", "This resource administration operation is not supported.")
			return true
		}
		s.handleAdminResourceAction(w, r, store.ResourceCoordinate{
			Marketplace: s.mpID, Registry: store.RegistryID(parts[1]), Kind: parts[3], Name: parts[4],
		})
		return true
	}
	return false
}

func (s *Server) handleAdminResourceList(w http.ResponseWriter, r *http.Request, registry store.RegistryID) {
	moderationStore, ok := s.meta.(store.ResourceModerationStore)
	if !ok {
		writeAdminError(w, http.StatusServiceUnavailable, "persistence_unavailable", "Administration persistence is unavailable.")
		return
	}
	reviews, err := moderationStore.ListCurrentResourceModeration(r.Context(), s.mpID, registry)
	if err != nil {
		writeAdminServiceError(w, err)
		return
	}
	resources := make([]adminResourceReview, 0, len(reviews))
	for _, review := range reviews {
		resources = append(resources, adminResourceReviewDTO(review))
	}
	writeAdminJSON(w, r, http.StatusOK, struct {
		Resources []adminResourceReview `json:"resources"`
	}{resources})
}

func (s *Server) handleAdminResourceAction(w http.ResponseWriter, r *http.Request, coordinate store.ResourceCoordinate) {
	action, token, err := decodeAdminResourceModeration(r)
	if err != nil {
		writeAdminServiceError(w, err)
		return
	}
	moderationStore, ok := s.meta.(store.ResourceModerationStore)
	if !ok {
		writeAdminError(w, http.StatusServiceUnavailable, "persistence_unavailable", "Administration persistence is unavailable.")
		return
	}
	review, err := moderationStore.ApplyResourceModeration(r.Context(), coordinate, action, token)
	if err != nil {
		writeAdminServiceError(w, err)
		return
	}
	writeAdminJSON(w, r, http.StatusOK, adminResourceReviewDTO(review))
}

func decodeAdminResourceModeration(r *http.Request) (store.ResourceModerationAction, string, error) {
	var body struct {
		Action      store.ResourceModerationAction `json:"action"`
		ReviewToken string                         `json:"review_token"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		return "", "", errAdminJSON
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return "", "", errAdminJSON
	}
	if body.ReviewToken == "" || len(body.ReviewToken) > 256 {
		return "", "", errAdminJSON
	}
	if body.Action != store.ResourceModerationAccept && body.Action != store.ResourceModerationReject &&
		body.Action != store.ResourceModerationLift {
		return "", "", store.ErrInvalidModeration
	}
	return body.Action, body.ReviewToken, nil
}

func adminResourceReviewDTO(review store.ResourceModerationReview) adminResourceReview {
	resource := review.Resource
	return adminResourceReview{
		RegistryID: resource.Coordinate.Registry, Kind: resource.Coordinate.Kind, Name: resource.Coordinate.Name,
		Status: review.Status, ContentDigest: resource.ContentDigest, EvidenceDigest: review.EvidenceDigest,
		ReviewToken: review.ReviewToken, AssessmentDecision: resource.Assessment.Decision,
		Findings:        append([]store.Finding{}, resource.Assessment.Findings...),
		AdvisoryReports: append([]store.AdvisoryReport{}, resource.Assessment.AdvisoryReports...),
	}
}
