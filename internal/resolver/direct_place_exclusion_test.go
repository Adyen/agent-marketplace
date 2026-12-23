package resolver

import (
	"testing"

	"github.com/Adyen/agent-marketplace/internal/config"
)

// spec: target-profile-place/user-exclusions-suppress-optional-matching-direct-packages
func TestDirectPlaceRequestExcludedRespectsSourceAndPrecedence(t *testing.T) {
	request := config.V4ResourceRequest{
		Kind: "herdr-app/mod", Name: "optional-addon", Locator: "herdr-app.mod/optional-addon",
	}
	directoryOwner := config.RegistryEntry{
		Source: config.Organization, V4Kind: config.V4SourceDirectory, URL: "/machine/place",
	}
	gitOwner := config.RegistryEntry{
		Source: config.Organization, V4Kind: config.V4SourceGit, URL: "https://example.test/place.git",
		Ref: "main", Path: "nested/place",
	}
	excluded := func(locator string) config.V4SelectionDecision {
		return config.V4SelectionDecision{Action: config.V4SelectionExclude, Exclusion: locator}
	}
	included := config.V4SelectionDecision{
		Action: config.V4SelectionExplicit, Locator: request.Locator,
	}
	entry := func(source config.Source, kind config.V4SourceKind, url, ref, path string, decisions ...config.V4SelectionDecision) config.RegistryEntry {
		return config.RegistryEntry{
			Source: source, V4Kind: kind, URL: url, Ref: ref, Path: path, V4Decisions: decisions,
		}
	}
	tests := []struct {
		name    string
		owner   config.RegistryEntry
		request config.V4ResourceRequest
		entry   config.RegistryEntry
		want    bool
	}{
		{
			name:  "exact user directory exclusion",
			owner: directoryOwner, request: request,
			entry: entry(config.UserPersonal, config.V4SourceDirectory, directoryOwner.URL, "", "", excluded(request.Locator)),
			want:  true,
		},
		{
			name:  "source-wide user directory exclusion",
			owner: directoryOwner, request: request,
			entry: entry(config.UserPersonal, config.V4SourceDirectory, directoryOwner.URL, "", "", excluded("*")),
			want:  true,
		},
		{
			name:  "later include restores the request",
			owner: directoryOwner, request: request,
			entry: entry(config.UserPersonal, config.V4SourceDirectory, directoryOwner.URL, "", "",
				excluded(request.Locator), included),
		},
		{
			name:  "different directory source",
			owner: directoryOwner, request: request,
			entry: entry(config.UserPersonal, config.V4SourceDirectory, "/other/place", "", "", excluded("*")),
		},
		{
			name:  "repository source cannot exclude machine selection",
			owner: directoryOwner, request: request,
			entry: entry(config.RepoCommitted, config.V4SourceDirectory, directoryOwner.URL, "", "", excluded("*")),
		},
		{
			name:  "personal-local source cannot exclude machine selection",
			owner: directoryOwner, request: request,
			entry: entry(config.RepoPersonal, config.V4SourceDirectory, directoryOwner.URL, "", "", excluded("*")),
		},
		{
			name:    "required owner is not excluded",
			owner:   func() config.RegistryEntry { owner := directoryOwner; owner.Required = true; return owner }(),
			request: request,
			entry:   entry(config.UserPersonal, config.V4SourceDirectory, directoryOwner.URL, "", "", excluded("*")),
		},
		{
			name:    "required request is not excluded",
			owner:   directoryOwner,
			request: func() config.V4ResourceRequest { selected := request; selected.Required = true; return selected }(),
			entry:   entry(config.UserPersonal, config.V4SourceDirectory, directoryOwner.URL, "", "", excluded("*")),
		},
		{
			name:  "matching Git source ref and root",
			owner: gitOwner, request: request,
			entry: entry(config.UserPersonal, config.V4SourceGit, gitOwner.URL, gitOwner.Ref, gitOwner.Path, excluded("*")),
			want:  true,
		},
		{
			name:  "Git parent root covers the selected path",
			owner: gitOwner, request: request,
			entry: entry(config.UserPersonal, config.V4SourceGit, gitOwner.URL, gitOwner.Ref, "nested", excluded("*")),
			want:  true,
		},
		{
			name:  "different Git source",
			owner: gitOwner, request: request,
			entry: entry(config.UserPersonal, config.V4SourceGit, "https://example.test/other.git", gitOwner.Ref, gitOwner.Path, excluded("*")),
		},
		{
			name:  "different Git ref",
			owner: gitOwner, request: request,
			entry: entry(config.UserPersonal, config.V4SourceGit, gitOwner.URL, "release", gitOwner.Path, excluded("*")),
		},
		{
			name:  "sibling Git root",
			owner: gitOwner, request: request,
			entry: entry(config.UserPersonal, config.V4SourceGit, gitOwner.URL, gitOwner.Ref, "nested/other", excluded("*")),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := DirectPlaceRequestExcluded(test.owner, test.request, []config.RegistryEntry{test.entry}); got != test.want {
				t.Fatalf("DirectPlaceRequestExcluded() = %v, want %v", got, test.want)
			}
		})
	}
}
