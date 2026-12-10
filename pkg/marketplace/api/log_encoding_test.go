package api

import (
	"context"
	"errors"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

type coordinateFailureMetadata struct {
	store.MetadataStore
}

func (coordinateFailureMetadata) GetRegistryBySlug(context.Context, string) (store.Registry, error) {
	return store.Registry{ID: "registry"}, nil
}

func (coordinateFailureMetadata) GetLatestResourceRevision(context.Context, store.ResourceCoordinate) (store.AssessedResourceRevision, error) {
	return store.AssessedResourceRevision{}, errors.New("store failure")
}

func captureLogAttributes(t *testing.T) map[string]string {
	t.Helper()
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	attributes := map[string]string{}
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, attr slog.Attr) slog.Attr {
			attributes[attr.Key] = attr.Value.String()
			return attr
		},
	})))
	return attributes
}

// spec: configuration-settings/untrusted-log-values-cannot-create-records
func TestResourceFailureEncodesCoordinateLogAttribute(t *testing.T) {
	attributes := captureLogAttributes(t)
	server := &Server{mpID: "mp", meta: coordinateFailureMetadata{}}
	response := httptest.NewRecorder()
	server.handleResourceDetail(response, httptest.NewRequest(http.MethodGet, "/api/v1/resources/registry/skill/example", nil), "registry", "skill", "name\r\nforged")
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("response = %d, want 500", response.Code)
	}
	if attributes["coord"] != `mp/registry/skill/name\r\nforged` || attributes["err"] != "store failure" {
		t.Fatalf("unencoded coordinate attributes: %#v", attributes)
	}
}
