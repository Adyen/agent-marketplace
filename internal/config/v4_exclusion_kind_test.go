package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

func TestV4ExclusionKindNamePreservesPrivateInputs(t *testing.T) {
	for _, tc := range []struct {
		value, kind, name string
	}{
		{"", "", "*"},
		{"*", "*", "*"},
		{"skill", "skill", "*"},
		{"skill/*", "skill", "*"},
		{"skill/item", "skill", "item"},
		{"skill/", "skill", ""},
		{"/", "", ""},
		{"/*", "", "*"},
		{"/item", "", "item"},
		{"//", "", ""},
		{"//item", "", ""},
		{"skill//item", "", ""},
		{"tools/skill/item", "", ""},
		{"tools/skill/*", "tools", "skill"},
		{"tools/skill/item/*", "", ""},
		{"skill/*/*", "skill", "*"},
		{"skill/**", "skill", "**"},
		{"Skill/Item", "Skill", "Item"},
		{" skill / item ", " skill ", " item "},
		{"skill/\x00item", "skill", "\x00item"},
		{"\xff/\xfe", "\xff", "\xfe"},
	} {
		t.Run(fmt.Sprintf("%q", tc.value), func(t *testing.T) {
			kind, name := v4ExclusionKindName(tc.value)
			if kind != tc.kind || name != tc.name {
				t.Fatalf("parse %q = (%q, %q), want (%q, %q)", tc.value, kind, name, tc.kind, tc.name)
			}
		})
	}
}

// Preserve the old split-based behavior even for private, malformed byte
// strings; validation remains the responsibility of the existing callers.
func FuzzV4ExclusionKindNameMatchesSplit(f *testing.F) {
	for _, value := range []string{"", "*", "skill/*", "skill/item", "tools/skill/*", "tools/skill/item", "skill/*/*", "///", "\xff/\x00"} {
		f.Add(value)
	}
	f.Fuzz(func(t *testing.T, value string) {
		kind, name := v4ExclusionKindName(value)
		wantKind, wantName := legacyV4ExclusionKindName(value)
		if kind != wantKind || name != wantName {
			t.Fatalf("parse %q = (%q, %q), want (%q, %q)", value, kind, name, wantKind, wantName)
		}
	})
}

// Freeze the pre-slice algorithm independently of the production parser.
// The exclusion replay oracle also uses this so a parser bug cannot affect
// both production output and its expected result.
func legacyV4ExclusionKindName(value string) (string, string) {
	parts := strings.Split(strings.TrimSuffix(value, "/*"), "/")
	if len(parts) == 1 {
		return parts[0], "*"
	}
	if len(parts) == 2 {
		return parts[0], parts[1]
	}
	return "", ""
}

func TestV4ExclusionKindNameReachesRuntimeSelectors(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind ir.ResourceKind
	}{
		{"skill", ir.KindSkill},
		{"command", ir.KindCommand},
		{"subagent", ir.KindSubagent},
		{"hook", ir.KindHook},
		{"mcp", ir.KindMcpServer},
		{"collection", ir.KindCollection},
	} {
		for _, wildcard := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/wildcard=%t", tc.name, wildcard), func(t *testing.T) {
				other, otherKind := "command", ir.KindCommand
				if tc.kind == ir.KindCommand {
					other, otherKind = "skill", ir.KindSkill
				}
				excluded := "drop"
				if wildcard {
					excluded = "*"
				}
				cfg, err := ParseV4([]byte(fmt.Sprintf(
					"apiVersion: agent-marketplace/v4\nsources: {g: {git: https://example.test/tools.git, ref: main}}\nresources:\n  g:\n    include: [%s/keep, %s/drop, %s/kept]\n    exclude: ['%s/%s']\n",
					tc.name, tc.name, other, tc.name, excluded)))
				if err != nil {
					t.Fatal(err)
				}
				before, err := json.Marshal(cfg)
				if err != nil {
					t.Fatal(err)
				}
				out, err := cfg.ToLegacyConfig(repoLayer)
				if err != nil || out == nil || len(out.Registries) != 1 {
					t.Fatalf("runtime adaptation failed: %v", err)
				}
				entry := out.Registries[0]
				selector := entry.SelectorForKindPtr(tc.kind)
				control := entry.SelectorForKindPtr(otherKind)
				if selector == nil || control == nil || entry.ExcludeAll ||
					!reflect.DeepEqual(control.Include, []string{"kept"}) ||
					len(control.Exclude) != 0 || control.ExcludeAll {
					t.Fatal("kind selection or the unrelated retained control changed")
				}
				var includes, excludes []string
				if !wildcard {
					includes, excludes = []string{"keep"}, []string{"drop"}
				}
				if !reflect.DeepEqual(selector.Include, includes) ||
					!reflect.DeepEqual(selector.Exclude, excludes) || selector.ExcludeAll != wildcard {
					t.Fatalf("selectors = %#v, want includes=%#v excludes=%#v wildcard=%t", selector, includes, excludes, wildcard)
				}
				after, err := json.Marshal(cfg)
				if err != nil || !bytes.Equal(before, after) {
					t.Fatalf("runtime adaptation mutated authored configuration: %v", err)
				}
			})
		}
	}
}

func TestV4ScopedPlaceExclusionRemainsInDecisionStream(t *testing.T) {
	authored := []byte(`apiVersion: agent-marketplace/v4
sources: {place: {directory: /tmp/direct-place}}
resources:
  place:
    include: [herdr-app.mod/keep]
    exclude: [herdr-app.mod/drop]
`)
	parsed, err := ParseV4Config(authored, "/home/user/.agents/config.yaml", true)
	if err != nil {
		t.Fatalf("parse scoped Place exclusion: %v", err)
	}
	runtime, err := parsed.ToLegacyConfigWithLock(userLayer, nil)
	if err != nil {
		t.Fatalf("adapt scoped Place exclusion: %v", err)
	}
	if len(runtime.Registries) != 1 {
		t.Fatalf("runtime registries = %#v, want one source", runtime.Registries)
	}
	entry := runtime.Registries[0]
	if len(entry.V4PlaceRequests) != 1 || entry.V4PlaceRequests[0].Locator != "herdr-app.mod/keep" {
		t.Fatalf("runtime Place requests = %#v", entry.V4PlaceRequests)
	}
	if len(entry.V4Decisions) != 2 || entry.V4Decisions[1].Action != V4SelectionExclude ||
		entry.V4Decisions[1].Exclusion != "herdr-app.mod/drop" {
		t.Fatalf("runtime decisions = %#v, want the exact scoped exclusion retained", entry.V4Decisions)
	}
	for _, selector := range []KindSelector{entry.Skills, entry.Commands, entry.Subagents, entry.Hooks, entry.MCP, entry.Collections} {
		if len(selector.Include) != 0 || len(selector.Exclude) != 0 || selector.ExcludeAll {
			t.Fatalf("scoped Place exclusion leaked into legacy selector: %#v", selector)
		}
	}
}

func TestV4ExclusionKindNameReachesMarketplace(t *testing.T) {
	for _, count := range []int{1, 64, 1024} {
		t.Run(fmt.Sprintf("exclusions=%d", count), func(t *testing.T) {
			cfg := v4MarketplaceExclusionKindFixture(t, count)
			before, err := json.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			out, err := cfg.ToLegacyConfig(userLayer)
			if err != nil {
				t.Fatal(err)
			}
			checkV4MarketplaceExclusionKindResult(t, out, count)
			after, err := json.Marshal(cfg)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("Marketplace adaptation mutated authored input: %v", err)
			}
		})
	}
}

func v4MarketplaceExclusionKindFixture(tb testing.TB, count int) *V4Config {
	tb.Helper()
	var data strings.Builder
	data.WriteString("apiVersion: agent-marketplace/v4\nsources:\n  g: {git: https://example.test/tools.git, ref: main}\n  m: {marketplace: https://market.example}\nresources:\n  g: {include: [command/kept]}\n  m:\n    exclude:\n")
	for i := range count {
		fmt.Fprintf(&data, "      - tools/skill/item-%04d\n", i)
	}
	if int64(data.Len()) > MaxEffectiveConfigSize {
		tb.Fatal("fixture exceeds the existing file limit")
	}
	cfg, err := ParseV4([]byte(data.String()))
	if err != nil {
		tb.Fatal(err)
	}
	return cfg
}

func checkV4MarketplaceExclusionKindResult(tb testing.TB, out *Config, count int) {
	tb.Helper()
	if out == nil || len(out.MarketplaceExclusions) != count || len(out.Marketplaces) != 0 ||
		len(out.Registries) != 1 || !reflect.DeepEqual(out.Registries[0].Commands.Include, []string{"kept"}) {
		tb.Fatal("exclusions, exclusion-only acquisition, or the healthy Git control changed")
	}
	for i, exclusion := range out.MarketplaceExclusions {
		if exclusion.Locator != fmt.Sprintf("tools/skill/item-%04d", i) || exclusion.URL != "https://market.example" {
			tb.Fatal("Marketplace locator, endpoint, or first-exclusion order changed")
		}
	}
}
