package api

import (
	"bytes"
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/admin"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/config"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/sqlite"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"time"
)

// testAdminSessionSecret is the test-only session signing secret, resolved
// through MARKETPLACE_ADMIN_SESSION_SECRET like production configuration.
var testAdminSessionSecret = strings.Repeat("s", 48)

const (
	testSecureLoginCookie   = "__Host-marketplace_admin_login"
	testSecureSessionCookie = "__Host-marketplace_admin_session"
)

// testOIDCIssuer is an in-process OIDC issuer that signs real RS256 ID tokens.
type testOIDCIssuer struct {
	server *httptest.Server
	key    *rsa.PrivateKey
	kid    string
	// claims applied to the next issued ID token; nonce must be set from the
	// decoded login transaction before the callback runs.
	claims     map[string]any
	omitClaims map[string]bool
	// verifierSeen records that token exchange presented PKCE material.
	verifierSeen          bool
	tokenCalls            int
	discoveryBody         []byte
	discoveryCode         int
	jwksBody              []byte
	jwksCode              int
	tokenBody             []byte
	tokenCode             int
	tokenAuthorization    string
	tokenClientID         string
	discoveryRedirectSize int
	discoveryWritten      chan int
}

func newTestOIDCIssuer(t *testing.T) *testOIDCIssuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	issuer := &testOIDCIssuer{key: key, kid: "test-key", claims: map[string]any{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if issuer.discoveryCode != 0 {
			w.WriteHeader(issuer.discoveryCode)
		}
		if issuer.discoveryRedirectSize > 0 {
			chunk := []byte(strings.Repeat("x", 64<<10))
			written := 0
			for written < issuer.discoveryRedirectSize {
				remaining := issuer.discoveryRedirectSize - written
				if remaining < len(chunk) {
					chunk = chunk[:remaining]
				}
				n, err := w.Write(chunk)
				written += n
				if err != nil {
					break
				}
			}
			issuer.discoveryWritten <- written
			return
		}
		if issuer.discoveryBody != nil {
			_, _ = w.Write(issuer.discoveryBody)
			return
		}
		if issuer.discoveryCode != 0 {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": issuer.server.URL, "authorization_endpoint": issuer.server.URL + "/authorize",
			"token_endpoint": issuer.server.URL + "/token", "jwks_uri": issuer.server.URL + "/jwks",
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if issuer.jwksCode != 0 {
			w.WriteHeader(issuer.jwksCode)
		}
		if issuer.jwksBody != nil {
			_, _ = w.Write(issuer.jwksBody)
			return
		}
		if issuer.jwksCode != 0 {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]any{{
			"kty": "RSA", "kid": issuer.kid, "alg": "RS256", "use": "sig",
			"n": base64.RawURLEncoding.EncodeToString(issuer.key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(issuer.key.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		issuer.tokenCalls++
		w.Header().Set("Content-Type", "application/json")
		if issuer.tokenCode != 0 {
			w.WriteHeader(issuer.tokenCode)
		}
		if issuer.tokenBody != nil {
			_, _ = w.Write(issuer.tokenBody)
			return
		}
		if issuer.tokenCode != 0 {
			_, _ = w.Write([]byte(`{"error":"temporarily_unavailable"}`))
			return
		}
		if err := r.ParseForm(); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		issuer.tokenAuthorization = r.Header.Get("Authorization")
		issuer.tokenClientID = r.Form.Get("client_id")
		if r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("code") == "" ||
			r.Form.Get("redirect_uri") == "" || len(r.Form.Get("code_verifier")) < 43 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		issuer.verifierSeen = true
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "test-access", "token_type": "Bearer", "expires_in": 300,
			"id_token": issuer.signIDToken(t, "marketplace-admin"),
		})
	})
	issuer.server = httptest.NewServer(mux)
	t.Cleanup(issuer.server.Close)
	return issuer
}

func (i *testOIDCIssuer) signIDToken(t *testing.T, audience string) string {
	t.Helper()
	now := time.Now()
	claims := map[string]any{
		"iss": i.server.URL, "aud": audience, "sub": "okta-subject-1",
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(), "nonce": "",
	}
	for key, value := range i.claims {
		claims[key] = value
	}
	for key := range i.omitClaims {
		delete(claims, key)
	}
	header, _ := json.Marshal(map[string]any{"alg": "RS256", "kid": i.kid, "typ": "JWT"})
	payload, _ := json.Marshal(claims)
	signing := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	digest := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, i.key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// rotateSigningKey replaces the signing key and key ID so subsequently issued
// tokens reference a key ID the verifier has not seen in its cached JWKS.
func (i *testOIDCIssuer) rotateSigningKey(t *testing.T) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	i.key = key
	i.kid = "rotated-key"
}

// sealAdminPayload signs a cookie payload exactly like the authenticator so
// tests can construct expired or malformed transactions and sessions.
func sealAdminPayload(t *testing.T, payload any) string {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, []byte(testAdminSessionSecret))
	_, _ = mac.Write(body)
	return base64.RawURLEncoding.EncodeToString(body) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func adminOIDCFixture(t *testing.T, issuer *testOIDCIssuer, mutate func(*config.Administration)) (*Server, http.Handler) {
	t.Helper()
	return adminOIDCFixtureWithBrowserBase(t, issuer, "", mutate)
}

func adminOIDCFixtureWithBrowserBase(t *testing.T, issuer *testOIDCIssuer, browserBase string, mutate func(*config.Administration)) (*Server, http.Handler) {
	t.Helper()
	t.Setenv("MARKETPLACE_ADMIN_SESSION_SECRET", testAdminSessionSecret)
	meta := sqlite.New(":memory:")
	if err := meta.Open(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = meta.Close() })
	cfg := config.Config{
		Instance:   config.Instance{ID: "admin-test", Name: "Test", CanonicalURL: "https://marketplace.test", BrowserBase: browserBase},
		Management: config.Management{Mode: "database"},
		Policy:     config.Policy{LicenseAllowlist: []string{"MIT"}, LicenseUndeclared: "reject"},
		Admin: config.Administration{
			Enabled: true, Origin: "https://marketplace.test", AdminGroups: []string{"marketplace-admins"},
			AllowInsecureLocalhost: true,
			Authentication: config.AdminAuthentication{Mode: config.AdminAuthOIDC, OIDC: config.AdminOIDC{
				Issuer: issuer.server.URL, ClientID: "marketplace-admin", SessionSecretEnv: "MARKETPLACE_ADMIN_SESSION_SECRET",
			}},
		},
	}
	if mutate != nil {
		mutate(&cfg.Admin)
	}
	if err := cfg.Admin.Validate(); err != nil {
		t.Fatalf("fixture config invalid: %v", err)
	}
	svc := admin.Service{Metadata: meta, Deployment: cfg.Management}
	if _, err := svc.Adopt(context.Background(), cfg, admin.AdoptionRequest{Actor: store.ManagedActor{Issuer: "setup", Subject: "operator"}, Reason: "Adopt test", RequestID: "adopt", IdempotencyKey: "adopt"}); err != nil {
		t.Fatal(err)
	}
	// Exercise the public listener seam end to end: admin routes are mounted
	// on the same mux as the anonymous public API.
	s := NewServer(cfg, meta, nil)
	return s, s.PublicHandler()
}

func adminRequest(method, target string, cookie string) *http.Request {
	r := httptest.NewRequest(method, target, nil)
	r.RemoteAddr = "192.0.2.10:4567"
	if cookie != "" {
		r.Header.Set("Cookie", cookie)
	}
	return r
}

func startOIDCLogin(t *testing.T, handler http.Handler) (*httptest.ResponseRecorder, adminLoginTransaction) {
	t.Helper()
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, adminRequest(http.MethodGet, "/api/v1/admin/auth/login", ""))
	if w.Code != http.StatusSeeOther {
		t.Fatalf("login: %d %s", w.Code, w.Body.String())
	}
	return w, decodeLoginTransaction(t, cookieValue(t, w, testSecureLoginCookie))
}

func completeOIDCCallback(t *testing.T, handler http.Handler, login *httptest.ResponseRecorder, transaction adminLoginTransaction) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, adminRequest(http.MethodGet, "/api/v1/admin/auth/callback?state="+transaction.State+"&code=c", testSecureLoginCookie+"="+cookieValue(t, login, testSecureLoginCookie)))
	return w
}

func adminErrorCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode admin error: %v: %s", err, w.Body.String())
	}
	return body.Code
}

func cookieValue(t *testing.T, w *httptest.ResponseRecorder, name string) string {
	t.Helper()
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == name {
			return cookie.Value
		}
	}
	t.Fatalf("cookie %s not set; headers %v", name, w.Header())
	return ""
}

func decodeLoginTransaction(t *testing.T, value string) adminLoginTransaction {
	t.Helper()
	var transaction adminLoginTransaction
	decodeAdminCookiePayload(t, value, &transaction)
	return transaction
}

func decodeAdminCookiePayload(t *testing.T, value string, target any) {
	t.Helper()
	body64, _, ok := strings.Cut(value, ".")
	if !ok {
		t.Fatal("admin cookie is not signed")
	}
	payload, err := base64.RawURLEncoding.DecodeString(body64)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(payload, target); err != nil {
		t.Fatal(err)
	}
}

// spec: marketplace-admin-auth/only-matching-groups-are-stored-in-the-session
// spec: marketplace-admin-auth/access-through-admin-users-stores-no-groups
// spec: marketplace-admin-auth/callback-for-a-large-group-list-stays-within-the-proxy-header-budget
// spec: marketplace-admin-auth/identity-with-neither-membership-is-forbidden-after-narrowing
func TestAdminOIDCCallbackAndSession(t *testing.T) {
	issuer := newTestOIDCIssuer(t)
	s, handler := adminOIDCFixture(t, issuer, nil)
	_ = s
	login := func(next string) (*httptest.ResponseRecorder, adminLoginTransaction) {
		target := "/api/v1/admin/auth/login"
		if next != "" {
			target += "?next=" + next
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, adminRequest(http.MethodGet, target, ""))
		if w.Code != 303 {
			t.Fatalf("login: %d %s", w.Code, w.Body.String())
		}
		return w, decodeLoginTransaction(t, cookieValue(t, w, testSecureLoginCookie))
	}
	callback := func(txn adminLoginTransaction, state, code, cookie string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, adminRequest(http.MethodGet, "/api/v1/admin/auth/callback?state="+state+"&code="+code, testSecureLoginCookie+"="+cookie))
		return w
	}
	loginCookieOf := func(w *httptest.ResponseRecorder) string {
		return cookieValue(t, w, testSecureLoginCookie)
	}

	t.Run("group authorized session", func(t *testing.T) {
		w, txn := login("/marketplace/admin/registries/team")
		groups := make([]string, maxAdminGroups)
		for i := range groups {
			groups[i] = fmt.Sprintf("group-%03d", i)
		}
		groups[0] = "marketplace-admins"
		issuer.claims = map[string]any{"nonce": txn.Nonce, "groups": groups, "name": "Operator One"}
		resp := callback(txn, txn.State, "code-1", loginCookieOf(w))
		if resp.Code != 303 || resp.Header().Get("Location") != "/marketplace/admin/registries/team" {
			t.Fatalf("callback: %d %q %s", resp.Code, resp.Header().Get("Location"), resp.Body.String())
		}
		headerBlock, err := httputil.DumpResponse(resp.Result(), false)
		if err != nil {
			t.Fatal(err)
		}
		if len(headerBlock) >= 4096 {
			t.Fatalf("callback response headers = %d bytes, want under 4096", len(headerBlock))
		}
		if !issuer.verifierSeen {
			t.Fatal("token exchange did not present a PKCE verifier")
		}
		if issuer.tokenCalls != 1 || issuer.tokenAuthorization != "" || issuer.tokenClientID != "marketplace-admin" {
			t.Fatalf("public client exchange: calls=%d authorization=%q client_id=%q", issuer.tokenCalls, issuer.tokenAuthorization, issuer.tokenClientID)
		}
		sessionRaw := cookieValue(t, resp, testSecureSessionCookie)
		var payload adminSessionPayload
		decodeAdminCookiePayload(t, sessionRaw, &payload)
		if names := adminGroupNames([]string{"marketplace-admins"}, payload.Membership); len(names) != 1 || names[0] != "marketplace-admins" {
			t.Fatalf("stored groups = %v, want [marketplace-admins]", names)
		}
		for _, cookie := range resp.Result().Cookies() {
			if cookie.Name == testSecureSessionCookie {
				if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" || cookie.Domain != "" {
					t.Fatalf("session cookie attributes: %+v", cookie)
				}
			}
		}
		r := adminRequest(http.MethodGet, "/api/v1/admin/session", testSecureSessionCookie+"="+sessionRaw)
		w = httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("session: %d %s", w.Code, w.Body.String())
		}
		var session struct {
			Actor   store.ManagedActor `json:"actor"`
			Display string             `json:"display"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &session); err != nil {
			t.Fatal(err)
		}
		if session.Actor.Issuer != issuer.server.URL || session.Actor.Subject != "okta-subject-1" || session.Display != "Operator One" {
			t.Fatalf("actor: %+v", session)
		}
	})

	t.Run("duplicate matching groups are stored once", func(t *testing.T) {
		w, txn := login("")
		groups := make([]string, maxAdminGroups)
		for i := range groups {
			groups[i] = "marketplace-admins"
		}
		issuer.claims = map[string]any{"nonce": txn.Nonce, "groups": groups, "name": "Operator One"}
		resp := callback(txn, txn.State, "code-dup", loginCookieOf(w))
		if resp.Code != 303 {
			t.Fatalf("callback: %d %s", resp.Code, resp.Body.String())
		}
		var payload adminSessionPayload
		decodeAdminCookiePayload(t, cookieValue(t, resp, testSecureSessionCookie), &payload)
		if names := adminGroupNames([]string{"marketplace-admins"}, payload.Membership); len(names) != 1 || names[0] != "marketplace-admins" {
			t.Fatalf("stored groups = %v, want [marketplace-admins]", names)
		}
	})

	t.Run("subject authorized via admin_users", func(t *testing.T) {
		issuer2 := newTestOIDCIssuer(t)
		_, handler2 := adminOIDCFixture(t, issuer2, func(a *config.Administration) {
			a.AdminGroups = nil
			a.AdminUsers = []string{"okta-subject-1"}
			a.Authentication.OIDC.Issuer = issuer2.server.URL
		})
		w := httptest.NewRecorder()
		handler2.ServeHTTP(w, adminRequest(http.MethodGet, "/api/v1/admin/auth/login", ""))
		txn := decodeLoginTransaction(t, loginCookieOf(w))
		issuer2.claims = map[string]any{"nonce": txn.Nonce, "groups": []string{"directory-users"}}
		resp := httptest.NewRecorder()
		handler2.ServeHTTP(resp, adminRequest(http.MethodGet, "/api/v1/admin/auth/callback?state="+txn.State+"&code=c", testSecureLoginCookie+"="+loginCookieOf(w)))
		if resp.Code != 303 {
			t.Fatalf("callback: %d %s", resp.Code, resp.Body.String())
		}
		sessionRaw := cookieValue(t, resp, testSecureSessionCookie)
		var payload adminSessionPayload
		decodeAdminCookiePayload(t, sessionRaw, &payload)
		if len(payload.Membership) != 0 {
			t.Fatalf("stored membership = %v, want none for admin_users access", payload.Membership)
		}
		session := httptest.NewRecorder()
		handler2.ServeHTTP(session, adminRequest(http.MethodGet, "/api/v1/admin/session", testSecureSessionCookie+"="+sessionRaw))
		if session.Code != http.StatusOK {
			t.Fatalf("admin_users session: %d %s", session.Code, session.Body.String())
		}
	})

	t.Run("unauthorized identity is forbidden", func(t *testing.T) {
		w, txn := login("")
		issuer.claims = map[string]any{"nonce": txn.Nonce, "groups": []string{"catalog-users"}, "sub": "okta-other"}
		resp := callback(txn, txn.State, "code-2", loginCookieOf(w))
		if resp.Code != 403 {
			t.Fatalf("callback: %d %s", resp.Code, resp.Body.String())
		}
		now := time.Now()
		sessionCookie := sealAdminPayload(t, adminSessionPayload{
			Version: 2, Issuer: issuer.server.URL, Subject: "okta-other", Fingerprint: adminGroupsFingerprint([]string{"marketplace-admins"}),
			IssuedAt: now.Unix(), Expiry: now.Add(time.Hour).Unix(),
		})
		session := httptest.NewRecorder()
		handler.ServeHTTP(session, adminRequest(http.MethodGet, "/api/v1/admin/session", testSecureSessionCookie+"="+sessionCookie))
		if session.Code != http.StatusForbidden || adminErrorCode(t, session) != "forbidden" {
			t.Fatalf("unauthorized session: %d %s", session.Code, session.Body.String())
		}
	})

	t.Run("bad state rejected", func(t *testing.T) {
		w, txn := login("")
		issuer.claims = map[string]any{"nonce": txn.Nonce, "groups": []string{"marketplace-admins"}}
		resp := callback(txn, "wrong-state", "code-3", loginCookieOf(w))
		if resp.Code != 401 {
			t.Fatalf("callback: %d %s", resp.Code, resp.Body.String())
		}
	})

	t.Run("provider error rejected", func(t *testing.T) {
		w, _ := login("")
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, adminRequest(http.MethodGet, "/api/v1/admin/auth/callback?error=access_denied&state=x", testSecureLoginCookie+"="+loginCookieOf(w)))
		if resp.Code != 401 {
			t.Fatalf("callback: %d %s", resp.Code, resp.Body.String())
		}
	})

	t.Run("missing transaction rejected", func(t *testing.T) {
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, adminRequest(http.MethodGet, "/api/v1/admin/auth/callback?state=x&code=y", ""))
		if resp.Code != 401 {
			t.Fatalf("callback: %d", resp.Code)
		}
	})

	t.Run("wrong nonce rejected", func(t *testing.T) {
		w, txn := login("")
		issuer.claims = map[string]any{"nonce": "different", "groups": []string{"marketplace-admins"}}
		resp := callback(txn, txn.State, "code-4", loginCookieOf(w))
		if resp.Code != 401 {
			t.Fatalf("callback: %d %s", resp.Code, resp.Body.String())
		}
	})

	t.Run("tampered session rejected", func(t *testing.T) {
		w, txn := login("")
		issuer.claims = map[string]any{"nonce": txn.Nonce, "groups": []string{"marketplace-admins"}}
		resp := callback(txn, txn.State, "code-5", loginCookieOf(w))
		raw := cookieValue(t, resp, testSecureSessionCookie)
		tampered := raw[:len(raw)-4] + "AAAA"
		r := adminRequest(http.MethodGet, "/api/v1/admin/session", testSecureSessionCookie+"="+tampered)
		w = httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatalf("tampered session: %d", w.Code)
		}
	})

	t.Run("missing session unauthenticated", func(t *testing.T) {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, adminRequest(http.MethodGet, "/api/v1/admin/session", ""))
		var response struct {
			Fields map[string]string `json:"fields"`
		}
		if w.Code != 401 || json.Unmarshal(w.Body.Bytes(), &response) != nil || response.Fields["authentication_mode"] != "oidc" {
			t.Fatalf("missing session: %d %s", w.Code, w.Body.String())
		}
	})

	t.Run("logout is a protected idempotent post", func(t *testing.T) {
		logout := func(mutate func(*http.Request)) *httptest.ResponseRecorder {
			r := adminRequest(http.MethodPost, "/api/v1/admin/auth/logout", "")
			r.Header.Set("Origin", "https://marketplace.test")
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("X-Marketplace-Admin", "1")
			if mutate != nil {
				mutate(r)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			return w
		}
		if w := logout(nil); w.Code != 200 {
			t.Fatalf("logout: %d %s", w.Code, w.Body.String())
		}
		if w := logout(nil); w.Code != 200 {
			t.Fatalf("logout repeat: %d", w.Code)
		}
		if w := logout(func(r *http.Request) { r.Header.Del("X-Marketplace-Admin") }); w.Code != 403 {
			t.Fatalf("logout without header: %d", w.Code)
		}
		if w := logout(func(r *http.Request) { r.Header.Set("Origin", "https://other.test") }); w.Code != 403 {
			t.Fatalf("logout foreign origin: %d", w.Code)
		}
		if w := logout(func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }); w.Code != 415 {
			t.Fatalf("logout non-json: %d", w.Code)
		}
	})

	t.Run("public routes stay anonymous", func(t *testing.T) {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, adminRequest(http.MethodGet, "/api/v1/admin/auth/unknown", ""))
		if w.Code != 401 && w.Code != 404 {
			t.Fatalf("unexpected auth route status: %d", w.Code)
		}
	})

	t.Run("transaction window enforced", func(t *testing.T) {
		now := time.Now().Unix()
		base := adminLoginTransaction{Version: 1, State: adminRandom(), Nonce: adminRandom(), Verifier: adminRandom(), Next: "/marketplace/admin"}
		for _, tc := range []struct {
			name string
			iat  int64
			exp  int64
		}{
			{"expired", now - 1200, now - 600},
			{"future issued-at", now + 60, now + 660},
			{"window beyond ttl", now - 60, now + 3600},
			{"missing issued-at", 0, now + 600},
		} {
			txn := base
			txn.IssuedAt, txn.Expiry = tc.iat, tc.exp
			cookie := sealAdminPayload(t, txn)
			resp := httptest.NewRecorder()
			handler.ServeHTTP(resp, adminRequest(http.MethodGet, "/api/v1/admin/auth/callback?state="+txn.State+"&code=x", testSecureLoginCookie+"="+cookie))
			if resp.Code != 401 {
				t.Fatalf("%s: %d %s", tc.name, resp.Code, resp.Body.String())
			}
		}
	})

	t.Run("tampered transaction rejected", func(t *testing.T) {
		now := time.Now().Unix()
		txn := adminLoginTransaction{Version: 1, State: adminRandom(), Nonce: adminRandom(), Verifier: adminRandom(), Next: "/marketplace/admin", IssuedAt: now, Expiry: now + int64(adminLoginTTL.Seconds())}
		raw := sealAdminPayload(t, txn)
		tampered := raw[:len(raw)-4] + "AAAA"
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, adminRequest(http.MethodGet, "/api/v1/admin/auth/callback?state="+txn.State+"&code=x", testSecureLoginCookie+"="+tampered))
		if resp.Code != 401 {
			t.Fatalf("tampered transaction: %d %s", resp.Code, resp.Body.String())
		}
	})

	t.Run("expired session rejected", func(t *testing.T) {
		now := time.Now().Unix()
		session := sealAdminPayload(t, adminSessionPayload{
			Version: 2, Issuer: issuer.server.URL, Subject: "okta-subject-1", Fingerprint: adminGroupsFingerprint([]string{"marketplace-admins"}),
			Membership: adminGroupMembership([]string{"marketplace-admins"}, []string{"marketplace-admins"}), IssuedAt: now - 7200, Expiry: now - 60,
		})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, adminRequest(http.MethodGet, "/api/v1/admin/session", testSecureSessionCookie+"="+session))
		if w.Code != 401 {
			t.Fatalf("expired session: %d %s", w.Code, w.Body.String())
		}
	})

	t.Run("unknown key id refreshes JWKS", func(t *testing.T) {
		// Prime the verifier's cached key set with the original signing key.
		w, txn := login("")
		issuer.claims = map[string]any{"nonce": txn.Nonce, "groups": []string{"marketplace-admins"}}
		resp := callback(txn, txn.State, "code-prime", loginCookieOf(w))
		if resp.Code != 303 {
			t.Fatalf("priming callback: %d %s", resp.Code, resp.Body.String())
		}
		// Rotating the key leaves the cached JWKS without the new key ID; the
		// verifier must perform its single bounded remote refetch.
		issuer.rotateSigningKey(t)
		w, txn = login("")
		issuer.claims = map[string]any{"nonce": txn.Nonce, "groups": []string{"marketplace-admins"}}
		resp = callback(txn, txn.State, "code-rotated", loginCookieOf(w))
		if resp.Code != 303 {
			t.Fatalf("rotated key callback: %d %s", resp.Code, resp.Body.String())
		}
	})

	t.Run("oidc session authorizes admin mutation", func(t *testing.T) {
		w, txn := login("")
		issuer.claims = map[string]any{"nonce": txn.Nonce, "groups": []string{"marketplace-admins"}}
		resp := callback(txn, txn.State, "code-mutation", loginCookieOf(w))
		if resp.Code != 303 {
			t.Fatalf("callback: %d %s", resp.Code, resp.Body.String())
		}
		session := cookieValue(t, resp, testSecureSessionCookie)
		body := `{"action":"set_policy","license_policy":{"allowlist":["MIT","Apache-2.0"],"undeclared":"reject"},"reason":"OIDC change"}`
		r := adminRequest(http.MethodPost, "/api/v1/admin/changes", testSecureSessionCookie+"="+session)
		r.Header.Set("Origin", "https://marketplace.test")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Marketplace-Admin", "1")
		r.Header.Set("If-Match", `"1"`)
		r.Header.Set("Idempotency-Key", "oidc-change-1")
		r.Body = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)).Body
		w = httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 202 {
			t.Fatalf("apply: %d %s", w.Code, w.Body.String())
		}
		var accepted store.ManagedChange
		if err := json.Unmarshal(w.Body.Bytes(), &accepted); err != nil {
			t.Fatal(err)
		}
		if accepted.Actor.Issuer != issuer.server.URL || accepted.Actor.Subject != "okta-subject-1" {
			t.Fatalf("actor did not flow to change: %+v", accepted.Actor)
		}
		// The audit history records the same immutable issuer and subject.
		w = httptest.NewRecorder()
		handler.ServeHTTP(w, adminRequest(http.MethodGet, "/api/v1/admin/activity", testSecureSessionCookie+"="+session))
		if w.Code != 200 {
			t.Fatalf("activity: %d %s", w.Code, w.Body.String())
		}
		var activity struct {
			Changes []store.ManagedChange `json:"changes"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &activity); err != nil {
			t.Fatal(err)
		}
		if len(activity.Changes) == 0 || activity.Changes[0].Actor.Issuer != issuer.server.URL || activity.Changes[0].Actor.Subject != "okta-subject-1" {
			t.Fatalf("audit actor: %+v", activity.Changes)
		}
	})
}

// spec: marketplace-admin-auth/oversized-session-is-rejected-with-a-size-outcome
func TestAdminOIDCCookieBrowserDeliveryBound(t *testing.T) {
	issuer := newTestOIDCIssuer(t)
	_, handler := adminOIDCFixture(t, issuer, nil)
	login := func(next string) (*httptest.ResponseRecorder, adminLoginTransaction) {
		target := "/api/v1/admin/auth/login"
		if next != "" {
			target += "?next=" + next
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, adminRequest(http.MethodGet, target, ""))
		if w.Code != 303 {
			t.Fatalf("login: %d %s", w.Code, w.Body.String())
		}
		for _, line := range w.Header().Values("Set-Cookie") {
			if len(line) > 4096 {
				t.Fatalf("login Set-Cookie exceeds browser limit: %d bytes", len(line))
			}
		}
		return w, decodeLoginTransaction(t, cookieValue(t, w, testSecureLoginCookie))
	}
	callback := func(txn adminLoginTransaction, cookie string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, adminRequest(http.MethodGet, "/api/v1/admin/auth/callback?state="+txn.State+"&code=c", testSecureLoginCookie+"="+cookie))
		return w
	}
	sessionSet := func(w *httptest.ResponseRecorder) bool {
		for _, cookie := range w.Result().Cookies() {
			if cookie.Name == testSecureSessionCookie && cookie.Value != "" {
				return true
			}
		}
		return false
	}

	t.Run("worst-case login transaction stays browser deliverable", func(t *testing.T) {
		w, txn := login("/marketplace/admin/" + strings.Repeat("a", 1024-len("/marketplace/admin/")))
		issuer.claims = map[string]any{"nonce": txn.Nonce, "groups": []string{"marketplace-admins"}, "name": "Operator One"}
		resp := callback(txn, cookieValue(t, w, testSecureLoginCookie))
		if resp.Code != 303 {
			t.Fatalf("worst-case callback: %d %s", resp.Code, resp.Body.String())
		}
		for _, line := range resp.Header().Values("Set-Cookie") {
			if len(line) > 4096 {
				t.Fatalf("callback Set-Cookie exceeds browser limit: %d bytes", len(line))
			}
		}
		if !sessionSet(resp) {
			t.Fatal("session cookie not set")
		}
	})

	t.Run("membership record too large to seal is rejected without session", func(t *testing.T) {
		largeIssuer := newTestOIDCIssuer(t)
		adminGroups := make([]string, 21000)
		for i := range adminGroups {
			adminGroups[i] = fmt.Sprintf("group-%05d", i)
		}
		_, largeHandler := adminOIDCFixture(t, largeIssuer, func(a *config.Administration) {
			a.AdminGroups = adminGroups
		})
		w, txn := startOIDCLogin(t, largeHandler)
		const subject = "sensitive-subject-value"
		largeIssuer.claims = map[string]any{"nonce": txn.Nonce, "groups": []string{"group-00000"}, "sub": subject}
		capture := &bytes.Buffer{}
		previousLogger := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(capture, nil)))
		t.Cleanup(func() { slog.SetDefault(previousLogger) })
		resp := completeOIDCCallback(t, largeHandler, w, txn)
		if resp.Code != http.StatusUnauthorized {
			t.Fatalf("oversized session: %d %s", resp.Code, resp.Body.String())
		}
		if got := adminErrorCode(t, resp); got != "authentication_rejected" {
			t.Fatalf("oversized session code: %s", resp.Body.String())
		}
		if sessionSet(resp) {
			t.Fatal("oversized identity must not receive a session cookie")
		}
		logs := capture.String()
		if !strings.Contains(logs, "outcome=session_too_large") {
			t.Fatalf("size failure log missing outcome: %s", logs)
		}
		for _, value := range append(adminGroups, subject) {
			if strings.Contains(logs, value) {
				t.Fatalf("size failure log contains identity value %q: %s", value, logs)
			}
		}
	})
}

// spec: marketplace-admin-auth/oversized-or-non-ascii-sign-in-destination-is-rejected
func TestAdminOIDCSignInDestinationBounds(t *testing.T) {
	issuer := newTestOIDCIssuer(t)
	_, handler := adminOIDCFixture(t, issuer, nil)
	for _, tc := range []struct{ name, next string }{
		{"longer than 1024 bytes", "/marketplace/admin/" + strings.Repeat("a", 1024-len("/marketplace/admin/")+1)},
		{"non-ASCII", "/marketplace/admin/é"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, adminRequest(http.MethodGet, "/api/v1/admin/auth/login?next="+url.QueryEscape(tc.next), ""))
			if w.Code != http.StatusBadRequest || adminErrorCode(t, w) != "authentication_request_invalid" {
				t.Fatalf("login: %d %s", w.Code, w.Body.String())
			}
			for _, cookie := range w.Result().Cookies() {
				if cookie.Name == testSecureLoginCookie {
					t.Fatal("rejected login set a transaction cookie")
				}
			}
		})
	}
}

// spec: marketplace-admin-auth/stored-membership-is-rejected-after-admin-groups-changes
func TestAdminOIDCSessionFollowsAdminGroups(t *testing.T) {
	issuer := newTestOIDCIssuer(t)
	_, handler := adminOIDCFixture(t, issuer, nil)
	w, txn := startOIDCLogin(t, handler)
	issuer.claims = map[string]any{"nonce": txn.Nonce, "groups": []string{"marketplace-admins"}}
	resp := completeOIDCCallback(t, handler, w, txn)
	if resp.Code != http.StatusSeeOther {
		t.Fatalf("callback: %d %s", resp.Code, resp.Body.String())
	}
	session := cookieValue(t, resp, testSecureSessionCookie)
	_, changed := adminOIDCFixture(t, issuer, func(a *config.Administration) {
		a.AdminGroups = []string{"marketplace-admins", "platform-admins"}
	})
	for _, tc := range []struct {
		name    string
		handler http.Handler
		code    int
	}{
		{"unchanged admin_groups", handler, http.StatusOK},
		{"changed admin_groups", changed, http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRecorder()
			tc.handler.ServeHTTP(r, adminRequest(http.MethodGet, "/api/v1/admin/session", testSecureSessionCookie+"="+session))
			if r.Code != tc.code {
				t.Fatalf("session: %d %s", r.Code, r.Body.String())
			}
		})
	}
}
