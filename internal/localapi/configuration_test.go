package localapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func postRaw(t *testing.T, api *API, path, body string) (int, map[string]any) {
	t.Helper()
	server := httptest.NewServer(api.Handler())
	t.Cleanup(server.Close)
	req, err := http.NewRequest(http.MethodPost, server.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Agent-Marketplace-Token", api.Credential())
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var decoded map[string]any
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &decoded); err != nil {
			t.Fatalf("response body is not JSON: %q", data)
		}
	}
	return resp.StatusCode, decoded
}

func awaitNotification(t *testing.T, events <-chan sessionEvent) sessionEvent {
	t.Helper()
	for {
		event := nextEvent(t, events)
		if event.Type == "notification" {
			return event
		}
	}
}

func notificationSeverity(t *testing.T, event sessionEvent) string {
	t.Helper()
	data, err := json.Marshal(event.Payload)
	if err != nil {
		t.Fatal(err)
	}
	var payload notificationPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatal(err)
	}
	return payload.Severity
}
