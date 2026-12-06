package api

import (
	"github.com/Adyen/agent-marketplace/pkg/marketplace/config"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/fsblob"
	"net/http/httptest"
	"strings"
	"testing"
)

// spec: marketplace-api/api-lifecycle-owns-refresh-work
func TestDisabledInstallationMetricsCreatesNoWorker(t *testing.T) {
	_, _, _, meta := adoptionSearchSetup(t, adoptionSearchSamples(), false)
	server := NewServer(config.Config{
		Instance: config.Instance{ID: "mp", Name: "Marketplace", CanonicalURL: "https://example.com"},
	}, meta, fsblob.New(t.TempDir()))
	if server.installations != nil {
		t.Fatal("NewServer created an installation reader without a metrics URL")
	}
	public := httptest.NewServer(server.PublicHandler())
	t.Cleanup(public.Close)
	result, body := getSearch(t, public.URL, "?sort=installations")
	if len(result.Items) == 0 || strings.Contains(body, "installation_count") {
		t.Fatalf("disabled metrics changed search: %s", body)
	}
}
