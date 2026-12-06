package main

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

func requestGUIAPI(t *testing.T, app *App, method, path, body string, withToken bool) (int, []byte) {
	t.Helper()
	var requestBody io.Reader
	if body != "" {
		requestBody = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, requestBody)
	if withToken {
		req.Header.Set("X-Agent-Marketplace-Token", app.Bootstrap().Credential)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	app.handler().ServeHTTP(recorder, req)
	return recorder.Code, recorder.Body.Bytes()
}
