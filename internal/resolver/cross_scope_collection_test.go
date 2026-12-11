package resolver

import (
	"errors"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"slices"
	"strings"
	"testing"
)

// sharedSource is one registry entry that selects the skill "shared", either
// directly or through a collection defined by the same registry.
type sharedSource struct {
	url        string
	source     config.Source
	required   bool
	collection bool
}

// sharedCollectionName names each registry's collection after its URL so
// collections never collide with one another; only their members do.
func sharedCollectionName(url string) string {
	name := strings.TrimSuffix(strings.TrimPrefix(url, "git@example.com:"), ".git")
	return "bundle-" + name
}

func resolveSharedSources(t *testing.T, sources []sharedSource) ([]ResolvedArtifact, []error) {
	t.Helper()
	cfg := &config.Config{}
	catalogs := make(map[string][]catalog.Entry)
	for _, s := range sources {
		entry := config.RegistryEntry{URL: s.url, Ref: "main", Source: s.source, Required: s.required}
		if s.collection {
			entry.Collections = ks(sharedCollectionName(s.url))
		} else {
			entry.Skills = ks("shared")
		}
		cfg.Registries = append(cfg.Registries, entry)
	}
	setCatalogKeys(cfg)
	for _, entry := range cfg.Registries {
		name := sharedCollectionName(entry.URL)
		collection := ir.NewCollection(name, "", "", []ir.CollectionMember{{Name: "shared", Kind: ir.KindSkill}}, nil, nil, ir.SourceRef{})
		catalogs[entry.CatalogKey] = []catalog.Entry{
			{Kind: ir.KindSkill, Name: "shared", Path: "/cache/" + entry.URL + "/skills/shared"},
			{Kind: ir.KindCollection, Name: name, Resource: collection, Path: "/cache/" + entry.URL + "/collections/" + name},
		}
	}
	return Resolve(cfg, catalogs, nil)
}

// describeShared renders every resolved "shared" artifact as
// "<scope> <registry> <via>" in a stable order.
func describeShared(artifacts []ResolvedArtifact) []string {
	var out []string
	for _, a := range artifacts {
		if a.Kind != ir.KindSkill || a.Name != "shared" {
			continue
		}
		scope := "repo"
		if a.Source.IsMachineScope() {
			scope = "machine"
		}
		via := "direct"
		if a.Via != "" {
			via = a.Via
		}
		out = append(out, scope+" "+a.RegistryURL+" "+via)
	}
	slices.Sort(out)
	return out
}

func machineOnly(described []string) []string {
	var out []string
	for _, d := range described {
		if strings.HasPrefix(d, "machine ") {
			out = append(out, d)
		}
	}
	return out
}

// collisionWarnings renders name-collision warnings as
// "<winner URL> <- <runner-up labels>" and fails on any other resolver error.
func collisionWarnings(t *testing.T, errs []error) []string {
	t.Helper()
	var out []string
	for _, err := range errs {
		var warning *NameCollisionWarning
		if !errors.As(err, &warning) {
			t.Fatalf("unexpected resolver error: %v", err)
		}
		out = append(out, warning.WinnerURL+" <- "+strings.Join(warning.RunnersUp, ","))
	}
	return out
}

// assertMachineOutputIndependentOfRepository proves the property the drift
// depends on: removing every repository-scope entry, as a sync from the
// user's home does, leaves the machine-scope selection unchanged.
func assertMachineOutputIndependentOfRepository(t *testing.T, sources []sharedSource, withRepository []string) {
	t.Helper()
	var machineSources []sharedSource
	for _, s := range sources {
		if s.source.IsMachineScope() {
			machineSources = append(machineSources, s)
		}
	}
	home, errs := resolveSharedSources(t, machineSources)
	collisionWarnings(t, errs)
	if got, want := machineOnly(withRepository), describeShared(home); !slices.Equal(got, want) {
		t.Fatalf("machine output depends on repository configuration:\nrepository sync %q\nhome sync       %q", got, want)
	}
}

// spec: resource-selection/required-suppression-keeps-the-repository-copy-from-the-required-source
func TestResolveRequiredSuppressionIgnoresSourceOrder(t *testing.T) {
	const mandatory = "git@example.com:mmm.git"
	for _, other := range []string{"git@example.com:aaa.git", "git@example.com:zzz.git"} {
		for _, requiredCollection := range []bool{false, true} {
			name := strings.TrimPrefix(other, "git@example.com:") + "/direct"
			via := "direct"
			if requiredCollection {
				name = strings.TrimPrefix(other, "git@example.com:") + "/collection"
				via = "collection:bundle-mmm"
			}
			t.Run(name, func(t *testing.T) {
				sources := []sharedSource{
					{url: mandatory, source: config.Organization, required: true, collection: requiredCollection},
					{url: mandatory, source: config.RepoCommitted},
					{url: other, source: config.RepoCommitted},
				}
				got, errs := resolveSharedSources(t, sources)
				want := []string{"machine " + mandatory + " " + via, "repo " + mandatory + " direct"}
				if described := describeShared(got); !slices.Equal(described, want) {
					t.Fatalf("resolved %q, want %q", described, want)
				}
				wantWarning := []string{mandatory + " <- " + strings.TrimSuffix(other, ".git")}
				if warnings := collisionWarnings(t, errs); !slices.Equal(warnings, wantWarning) {
					t.Fatalf("warnings %q, want %q", warnings, wantWarning)
				}
				assertMachineOutputIndependentOfRepository(t, sources, describeShared(got))
			})
		}
	}
}
