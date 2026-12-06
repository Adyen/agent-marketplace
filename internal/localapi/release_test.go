package localapi

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/Adyen/agent-marketplace/internal/session"
	"golang.org/x/mod/semver"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

type releaseStubTransport struct {
	calls       atomic.Int32
	status      int
	body        string
	lastRequest *http.Request
	respond     func(r *http.Request) (*http.Response, error)
}

func (s *releaseStubTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	s.calls.Add(1)
	s.lastRequest = r
	if s.respond != nil {
		return s.respond(r)
	}
	status := s.status
	if status == 0 {
		status = http.StatusOK
	}
	return &http.Response{
		StatusCode: status,
		Status:     fmt.Sprintf("%d", status),
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(s.body)),
		Request:    r,
	}, nil
}

func releaseBody(tag string) string {
	assetName := "agent-marketplace-gui-" + tag + "-macos-universal.zip"
	pageURL := "https://github.com/Adyen/agent-marketplace/releases/tag/" + tag
	return releaseBodyWithAssets(tag, pageURL, assetName, "SHA256SUMS")
}

func releaseBodyWithAssets(tag, pageURL string, names ...string) string {
	assets := make([]string, 0, len(names))
	for _, name := range names {
		assets = append(assets, fmt.Sprintf(
			`{"name":%q,"browser_download_url":%q}`,
			name,
			"https://github.com/Adyen/agent-marketplace/releases/download/"+tag+"/"+name,
		))
	}
	return fmt.Sprintf(
		`{"tag_name":%q,"draft":false,"prerelease":false,"published_at":"2026-10-30T00:00:00Z","html_url":%q,"assets":[%s]}`,
		tag,
		pageURL,
		strings.Join(assets, ","),
	)
}

func newReleaseAPI(t *testing.T, version string) (*API, *releaseStubTransport, string, string) {
	return newReleaseAPIWithPackageFormat(t, version, "macos-app")
}

func newReleaseAPIWithPackageFormat(t *testing.T, version, packageFormat string) (*API, *releaseStubTransport, string, string) {
	t.Helper()
	t.Setenv("AGENT_MARKETPLACE_NO_UPDATE_CHECK", "")
	t.Setenv("CI", "")
	home, repo := newUserAPIFixture(t, true)
	api, err := NewUser(context.Background(), home, session.DependencyLifecycle{}, nil, WithVersion(releaseTestVersion(version)), WithPackageFormat(packageFormat))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(api.Close)
	stub := &releaseStubTransport{body: releaseBody("v0.0.1")}
	api.releaseClient.Transport = stub
	return api, stub, home, repo
}

func releaseTestVersion(version string) string {
	if !strings.HasPrefix(version, "v") && semver.IsValid("v"+version) {
		return "v" + version
	}
	return version
}

func requestRelease(t *testing.T, api *API, mutate func(*http.Request)) (int, map[string]any) {
	t.Helper()
	server := httptest.NewServer(api.Handler())
	defer server.Close()
	req, err := http.NewRequest(http.MethodPost, server.URL+"/api/release", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(tokenHeader, api.Credential())
	if mutate != nil {
		mutate(req)
	}
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(body, &decoded); err != nil {
			t.Fatalf("release response is not JSON: %q", body)
		}
	}
	return resp.StatusCode, decoded
}

func postReleaseNotice(t *testing.T, api *API) string {
	t.Helper()
	status, decoded := requestRelease(t, api, nil)
	if status != http.StatusOK {
		t.Fatalf("release status = %d", status)
	}
	version, _ := decoded["latestVersion"].(string)
	return version
}

// spec: gui-shell/version-check-fails
// spec: upgrade-notice/development-builds-are-never-checked
func TestReleaseNoticeInvalidRunningVersion(t *testing.T) {
	for _, running := range []string{"dev", "", "not-a-version", "v1.0.0-2-gabcdef", "v1.0.0-dirty"} {
		api, stub, _, _ := newReleaseAPI(t, running)
		if got := postReleaseNotice(t, api); got != "" {
			t.Fatalf("running %q latestVersion = %q, want empty", running, got)
		}
		if calls := stub.calls.Load(); calls != 0 {
			t.Fatalf("running %q triggered %d requests", running, calls)
		}
	}
}
