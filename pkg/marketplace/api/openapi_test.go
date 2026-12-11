package api

import (
	"github.com/Adyen/agent-marketplace/pkg/marketplace/inspection"
	"gopkg.in/yaml.v3"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func readOpenAPIDocument(t *testing.T) map[string]any {
	t.Helper()
	repoRoot, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	// The OpenAPI file lives at repo-root/api/openapi.yaml; the test package is
	// three levels deep under pkg/marketplace/api.
	for i := 0; i < 3; i++ {
		repoRoot = filepath.Dir(repoRoot)
	}

	data, err := os.ReadFile(filepath.Join(repoRoot, "api", "openapi.yaml"))
	if err != nil {
		t.Fatalf("read openapi: %v", err)
	}

	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("unmarshal openapi: %v", err)
	}
	return doc
}

// spec: marketplace-api/openapi-document-declares-the-marketplace-paths-and-schemas
func TestOpenAPIYAMLIsValidAndContainsRoutes(t *testing.T) {
	doc := readOpenAPIDocument(t)
	paths, ok := doc["paths"].(map[string]any)
	if !ok {
		t.Fatalf("openapi paths missing or not a map")
	}

	requiredPaths := []string{
		"/.well-known/agent-marketplace.json",
		"/api/v1/capabilities",
		"/api/v1/catalog",
		"/api/v1/instance",
		"/api/v1/search",
		"/api/v1/registries",
		"/api/v1/registries/{registry}",
		"/api/v1/registries/{registry}/history",
		"/api/v1/registries/{registry}/occurrences/{commit}",
		"/api/v1/resources/{registry}/{kind}/{name}",
		"/api/v1/resources/{registry}/{kind}/{name}/revisions",
		"/api/v1/resources/{registry}/{kind}/{name}/revisions/{revision}",
		"/api/v1/manifests/{registry-revision}",
		"/api/v1/assessments/sha256/{digest}",
		"/api/v1/inspection/sha256/{digest}",
		"/api/v1/content/sha256/{digest}",
		"/api/v1/resources/{registry}/{kind}/{name}/revisions/{revision}/inspection",
		"/api/v1/resources/{registry}/{kind}/{name}/revisions/{revision}/inspection/content",
		"/api/v1/resources/{registry}/{kind}/{name}/revisions/{revision}/inspection/content/{digest}",
		"/api/v1/artifacts/sha256/{digest}",
		"/api/v1/archives/sha256/{digest}",
		"/r/{registry}/{kind}/{name}",
		"/r/{registry}/{kind}/{name}/revisions/{revision}",
		"/healthz",
	}
	for _, p := range requiredPaths {
		if _, ok := paths[p]; !ok {
			t.Errorf("openapi missing required path %q", p)
		}
	}

	components, ok := doc["components"].(map[string]any)
	if !ok {
		t.Fatalf("openapi components missing")
	}
	schemas, ok := components["schemas"].(map[string]any)
	if !ok {
		t.Fatalf("openapi schemas missing")
	}
	for _, name := range []string{"Capabilities", "WellKnown", "Marketplace", "Registry", "RegistryOccurrence", "ExactRegistryOccurrence", "SearchResult", "ResourceListItem", "ResourceRevision", "ResourceAssessment", "AssessmentFinding", "ResourceOccurrence", "Revocation", "ResourceCoordinate", "InspectionManifest", "InspectionFile", "CatalogKeysetCursor", "CatalogETag", "CatalogIfNoneMatch", "CatalogPage", "CatalogResource", "CatalogSource", "CatalogCollection", "CatalogCollectionResourceReference", "CatalogCollectionIncludeReference", "CatalogUnresolvedReference"} {
		if _, ok := schemas[name]; !ok {
			t.Errorf("openapi missing required schema %q", name)
		}
	}
}

// spec: marketplace-admin-auth/published-contract-matches-browser-and-json-behavior
func TestOpenAPIAdminAuthDocumentsBrowserAndJSONErrors(t *testing.T) {
	paths := readOpenAPIDocument(t)["paths"].(map[string]any)
	wantErrors := map[string]map[string][]string{
		"/api/v1/admin/auth/login": {
			"400": {"authentication_request_invalid"},
			"403": {"origin_rejected"},
			"503": {"authentication_unavailable", "admin_unavailable"},
		},
		"/api/v1/admin/auth/callback": {
			"400": {"authentication_request_invalid"},
			"401": {"authentication_rejected"},
			"403": {"forbidden", "origin_rejected"},
			"503": {"authentication_unavailable", "admin_unavailable"},
		},
	}
	for path, statuses := range wantErrors {
		operation := paths[path].(map[string]any)["get"].(map[string]any)
		responses := operation["responses"].(map[string]any)
		redirect := responses["303"].(map[string]any)["description"].(string)
		if !strings.Contains(redirect, "instance.browser_base") || strings.Contains(redirect, "fixed same-origin /marketplace/auth/error") {
			t.Errorf("%s 303 description does not derive the browser error page from instance.browser_base: %q", path, redirect)
		}
		var acceptFound bool
		var nextDescription string
		for _, parameter := range operation["parameters"].([]any) {
			p := parameter.(map[string]any)
			if p["name"] == "Accept" && p["in"] == "header" {
				acceptFound = true
			}
			if p["name"] == "next" && p["in"] == "query" {
				nextDescription, _ = p["description"].(string)
			}
		}
		if !acceptFound {
			t.Errorf("%s does not document the Accept negotiation header", path)
		}
		if path == "/api/v1/admin/auth/login" && (!strings.Contains(nextDescription, "instance.browser_base") || !strings.Contains(nextDescription, "/admin") || !strings.Contains(nextDescription, "/marketplace/admin")) {
			t.Errorf("%s does not document configured and legacy administration destinations: %q", path, nextDescription)
		}
		for status, codes := range statuses {
			response, ok := responses[status].(map[string]any)
			if !ok {
				t.Errorf("%s %s error response missing", path, status)
				continue
			}
			description, _ := response["description"].(string)
			for _, code := range codes {
				if !strings.Contains(description, code) {
					t.Errorf("%s %s description omits code %q: %q", path, status, code, description)
				}
			}
			media, ok := response["content"].(map[string]any)["application/json"]
			if !ok {
				t.Errorf("%s %s lacks an application/json error body", path, status)
				continue
			}
			schema, ok := media.(map[string]any)["schema"].(map[string]any)
			if !ok || schema["type"] != "object" {
				t.Errorf("%s %s error schema is not an object: %v", path, status, media)
				continue
			}
			properties, _ := schema["properties"].(map[string]any)
			for _, field := range []string{"code", "message"} {
				property, ok := properties[field].(map[string]any)
				if !ok || property["type"] != "string" {
					t.Errorf("%s %s error schema property %q is not a string schema: %v", path, status, field, properties[field])
				}
				required, _ := schema["required"].([]any)
				if !slices.ContainsFunc(required, func(item any) bool { return item == field }) {
					t.Errorf("%s %s error schema does not require %q", path, status, field)
				}
			}
		}
	}
}

// spec: marketplace-api/capabilities-document-matches-the-openapi-contract
func TestDefaultCapabilitiesMatchOpenAPIEnums(t *testing.T) {
	caps := DefaultCapabilities()
	if !slices.Equal(caps.APIVersions, []string{"v1"}) {
		t.Errorf("APIVersions = %v, want [v1]", caps.APIVersions)
	}
	if !slices.Equal(caps.ArtifactSchemaVersions, []string{"v1"}) {
		t.Errorf("ArtifactSchemaVersions = %v, want [v1]", caps.ArtifactSchemaVersions)
	}
	properties := readOpenAPIDocument(t)["components"].(map[string]any)["schemas"].(map[string]any)["Capabilities"].(map[string]any)["properties"].(map[string]any)
	enum := properties["resource_kinds"].(map[string]any)["items"].(map[string]any)["enum"].([]any)
	if !sameAnyStrings(enum, caps.ResourceKinds) {
		t.Errorf("Capabilities.resource_kinds enum = %v, DefaultCapabilities().ResourceKinds = %v", enum, caps.ResourceKinds)
	}
}

func sameAnyStrings(raw []any, want []string) bool {
	if len(raw) != len(want) {
		return false
	}
	for index, value := range raw {
		if value != want[index] {
			return false
		}
	}
	return true
}

// spec: marketplace-api/inspection-content-routes-serve-the-public-media-types
func TestOpenAPIMediaTypesMatchInspectionContract(t *testing.T) {
	doc := readOpenAPIDocument(t)
	paths := doc["paths"].(map[string]any)
	for _, route := range []string{
		"/api/v1/content/sha256/{digest}",
		"/api/v1/resources/{registry}/{kind}/{name}/revisions/{revision}/inspection/content",
		"/api/v1/resources/{registry}/{kind}/{name}/revisions/{revision}/inspection/content/{digest}",
	} {
		operation := paths[route].(map[string]any)["get"].(map[string]any)
		response := operation["responses"].(map[string]any)["200"].(map[string]any)
		content := response["content"].(map[string]any)
		got := make(map[string]bool, len(content))
		for mediaType := range content {
			got[mediaType] = true
		}
		want := make(map[string]bool, len(inspection.PublicMediaTypes))
		for _, mediaType := range inspection.PublicMediaTypes {
			want[mediaType] = true
		}
		if len(got) != len(want) {
			t.Fatalf("%s media types = %#v, want %#v", route, got, want)
		}
		for mediaType := range want {
			if !got[mediaType] {
				t.Errorf("%s missing media type %q", route, mediaType)
			}
		}
	}
}

// spec: marketplace-api/placeholder-archive-route-is-documented
func TestOpenAPIPlaceholderArchiveRouteIsDocumented(t *testing.T) {
	doc := readOpenAPIDocument(t)
	paths := doc["paths"].(map[string]any)
	path, ok := paths["/api/v1/archives/sha256/{digest}"].(map[string]any)
	if !ok {
		t.Fatal("openapi missing placeholder archive path")
	}
	responses := path["get"].(map[string]any)["responses"].(map[string]any)
	if _, ok := responses["200"].(map[string]any)["content"].(map[string]any)["application/vnd.agent-marketplace.artifact.v1.tar+gzip"]; !ok {
		t.Fatal("placeholder archive 200 response lacks the artifact media type")
	}
	for _, code := range []string{"403", "404", "410", "500"} {
		if _, ok := responses[code]; !ok {
			t.Fatalf("placeholder archive route missing %s response", code)
		}
	}
}
