package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// spec: config-layering/duplicate-and-reserved-marketplace-aliases-are-rejected
func TestValidateMarketplaceEntriesRejectsDuplicateAndReservedAliases(t *testing.T) {
	for _, tc := range []struct{ body, code string }{
		{"sources:\n  shared: {marketplace: https://one.example}\n  shared: {marketplace: https://two.example}\n", "v4.duplicate-key"},
		{"sources:\n  all: {marketplace: https://three.example}\n", "v4.source-name"},
	} {
		_, err := ParseV4([]byte("apiVersion: agent-marketplace/v4\n" + tc.body))
		requireMarketplaceV4Code(t, err, tc.code)
	}
	entries := []MarketplaceEntry{
		{URL: "https://one.example", InstanceID: "one", Alias: "shared"},
		{URL: "https://two.example", InstanceID: "two", Alias: "shared"},
		{URL: "https://three.example", InstanceID: "three", Alias: "all"},
	}
	errs := ValidateMarketplaceEntries(entries)
	if len(errs) < 2 {
		t.Fatalf("expected duplicate and reserved alias errors, got %v", errs)
	}
	joined := errors.Join(errs...)
	if !strings.Contains(joined.Error(), "duplicates") {
		t.Fatalf("duplicate alias error missing: %v", joined)
	}
	if !strings.Contains(joined.Error(), "reserved") {
		t.Fatalf("reserved alias error missing: %v", joined)
	}
}

// spec: configuration-intent/same-endpoint-alias-with-different-instance-ids
func TestValidateMarketplaceEntriesRejectsAliasWithDifferentInstanceIDs(t *testing.T) {
	organization := MarketplaceEntry{URL: "https://market.example", InstanceID: "bootstrap", Alias: "org", Source: Organization}
	for _, tc := range []struct {
		name  string
		layer MarketplaceEntry
		unset bool
	}{
		{"same URL with a verified instance", MarketplaceEntry{URL: "https://market.example/", InstanceID: "behavior-marketplace", Alias: "org", Source: UserPersonal}, false},
		{"another URL", MarketplaceEntry{URL: "https://other.example", InstanceID: "behavior-marketplace", Alias: "org", Source: UserPersonal}, false},
		{"same file", MarketplaceEntry{URL: "https://market.example", InstanceID: "behavior-marketplace", Alias: "org"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entries := []MarketplaceEntry{organization, tc.layer}
			if tc.unset {
				entries[0].Source = SourceUnset
			}
			errs := ValidateMarketplaceEntries(entries)
			if len(errs) == 0 || !strings.Contains(errors.Join(errs...).Error(), "duplicates") {
				t.Fatalf("ValidateMarketplaceEntries(%q) = %v, want duplicate alias", tc.name, errs)
			}
		})
	}
	verified := []MarketplaceEntry{
		{URL: "https://market.example", InstanceID: "behavior-marketplace", Alias: "org", Source: Organization},
		{URL: "https://market.example", InstanceID: "other-instance", Alias: "org", Source: UserPersonal},
	}
	if errs := ValidateMarketplaceEntries(verified); len(errs) == 0 {
		t.Fatal("two verified instances for one alias were accepted")
	}
}

// spec: config-layering/marketplace-url-allowlist
func TestValidateMarketplaceURLs(t *testing.T) {
	entries := []MarketplaceEntry{
		{URL: "https://market.example.com/skills"},
		{URL: "https://evil.example.com/skills"},
	}

	if err := ValidateMarketplaceURLs([]MarketplaceEntry{{URL: "HTTPS://MARKET.example.com/"}}, []string{`^https://market\.example\.com$`}); err != nil {
		t.Fatalf("canonical URL should match allowlist: %v", err)
	}

	err := ValidateMarketplaceURLs(entries, []string{`market\.example\.com`})
	if err == nil {
		t.Fatalf("expected blocked URL error, got nil")
	}
	var blocked *MarketplaceURLBlockedError
	if !errors.As(err, &blocked) || len(blocked.BlockedURLs) != 1 || !strings.Contains(blocked.BlockedURLs[0], "evil.example.com") {
		t.Fatalf("error = %#v, want *MarketplaceURLBlockedError listing only evil.example.com", err)
	}

	if err := ValidateMarketplaceURLs(entries, nil); err != nil {
		t.Fatalf("nil allowlist should permit all URLs: %v", err)
	}

	if err := ValidateMarketplaceURLs(entries, []string{}); err == nil {
		t.Fatalf("empty allowlist should deny all URLs")
	}
}

// spec: config-layering/v4-root-rejects-legacy-installation-keys
func TestMarketplaceV4RootRefusesLegacyInstallationKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".agents", "config.yaml")
	writeMarketplaceV4(t, path, "sources:\n  public: {marketplace: https://market.example}\nresources:\n  public: [source-slug/skill/review]\nmarketplaces: []\n")
	before := marketplaceState(t, path)
	_, err := LoadV4ConfigFromPath(path)
	requireMarketplaceV4Code(t, err, "v4.legacy-key")
	_, _, err = commitMarketplaceEdit(path, RepoCommitted, marketplaceIncludeEdit("https://market.example", testMarketplacePin()))
	requireMarketplaceV4Code(t, err, "v4.legacy-key")
	requireMarketplaceUnchanged(t, path, before)
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "lock.yaml")); !os.IsNotExist(err) {
		t.Fatalf("refusal created lock: %v", err)
	}
}

// spec: config-layering/personal-local-duplicate-aliases-are-rejected-at-load
func TestLocalMarketplaceValidationCoversAllEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.local.yaml")
	writeMarketplaceV4(t, path, "sources:\n  shared: {marketplace: https://one.example}\n  shared: {marketplace: https://two.example}\n")
	before := marketplaceState(t, path)
	_, err := LoadLocalConfigFromPath(path)
	requireMarketplaceV4Code(t, err, "v4.duplicate-key")
	requireMarketplaceUnchanged(t, path, before)
}
