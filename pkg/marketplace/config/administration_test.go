package config

import (
	"strings"
	"testing"
	"time"
)

func oidcAdmin() Administration {
	return Administration{Enabled: true, Origin: "https://marketplace.test", AdminGroups: []string{"admins"},
		Authentication: AdminAuthentication{Mode: AdminAuthOIDC, OIDC: AdminOIDC{
			Issuer: "https://issuer.test/oauth2/default", ClientID: "marketplace-admin", SessionSecretEnv: "MARKETPLACE_ADMIN_SESSION_SECRET"}}}
}

// spec: marketplace-admin-auth/issuer-longer-than-512-bytes-is-refused-at-configuration
func TestAdministrationOIDCValidation(t *testing.T) {
	valid := oidcAdmin()
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	atLimit := oidcAdmin()
	atLimit.Authentication.OIDC.Issuer = "https://issuer.test/" + strings.Repeat("a", maxAdminIssuer-len("https://issuer.test/"))
	if err := atLimit.Validate(); err != nil {
		t.Fatalf("512-byte issuer refused: %v", err)
	}
	if valid.AuthMode() != AdminAuthOIDC || valid.SessionLifetime() != 12*time.Hour || valid.ResolvedOIDC().GroupsClaim != "groups" {
		t.Fatalf("resolved OIDC: %+v", valid.ResolvedOIDC())
	}
	for _, tc := range []struct {
		name   string
		change func(*Administration)
	}{
		{"mixed proxy fields", func(a *Administration) { a.SubjectHeader = "X-User" }},
		{"unknown mode", func(a *Administration) { a.Authentication.Mode = "saml" }},
		{"empty mode with oidc fields", func(a *Administration) { a.Authentication.Mode = "" }},
		{"proxy issuer in oidc mode", func(a *Administration) { a.Issuer = "proxy" }},
		{"no issuer", func(a *Administration) { a.Authentication.OIDC.Issuer = "" }},
		{"http issuer", func(a *Administration) { a.Authentication.OIDC.Issuer = "http://issuer.test" }},
		{"issuer trailing slash", func(a *Administration) { a.Authentication.OIDC.Issuer += "/" }},
		{"issuer over 512 bytes", func(a *Administration) {
			a.Authentication.OIDC.Issuer = "https://" + strings.Repeat("a", 500) + ".test"
		}},
		{"issuer query", func(a *Administration) { a.Authentication.OIDC.Issuer = "https://issuer.test?x=1" }},
		{"no client id", func(a *Administration) { a.Authentication.OIDC.ClientID = "" }},
		{"unsafe claim", func(a *Administration) { a.Authentication.OIDC.GroupsClaim = "a b" }},
		{"zero ttl", func(a *Administration) { a.Authentication.OIDC.SessionTTL = Duration(-1) }},
		{"ttl over 24h", func(a *Administration) { a.Authentication.OIDC.SessionTTL = Duration(25 * time.Hour) }},
		{"no secret reference", func(a *Administration) { a.Authentication.OIDC.SessionSecretEnv = "" }},
		{"both secret references", func(a *Administration) { a.Authentication.OIDC.SessionSecretFile = "/tmp/s" }},
		{"unsafe env name", func(a *Administration) { a.Authentication.OIDC.SessionSecretEnv = "1BAD-NAME" }},
		{"no authorization", func(a *Administration) { a.AdminGroups = nil; a.AdminUsers = nil }},
		{"bad admin user", func(a *Administration) { a.AdminUsers = []string{" padded "} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := valid
			tc.change(&a)
			if a.Validate() == nil {
				t.Fatal("unsafe admin config accepted")
			}
		})
	}
}
