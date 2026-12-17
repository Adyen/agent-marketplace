package pipeline

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/cache"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	serverconfig "github.com/Adyen/agent-marketplace/pkg/marketplace/config"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/ingest"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

func writeNativeFixture(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, raw := range files {
		dst := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func nativeSelection(t *testing.T, source, name string) *config.Config {
	t.Helper()
	raw := fmt.Sprintf("apiVersion: agent-marketplace/v4\nsources: {n: {%s, source_adapter: herdr-app}}\nresources: {n: {include: [herdr-app.mod/%s]}}\n", source, name)
	doc, err := config.ParseV4([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := doc.ToLegacyConfig(0)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// spec: native-adapter-ingestion/plugin-collection-contains-multiple-mods
// spec: native-adapter-ingestion/identical-source-through-three-channels
// spec: consumer-config-format/explicit-selection-from-a-direct-source
// spec: native-adapter-ingestion/herdr-excludes-development-files-before-package-validation
// spec: native-adapter-ingestion/owner-support-directories-remain-manual
func TestNativePlaceAcrossSources(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := newPlaceGitRepo(t)
	const mainPath = "plugins/acme/suite/mods/suite"
	writeNativeFixture(t, repo, map[string]string{
		mainPath + "/mod.json":                        `{"title":"Main"}`,
		mainPath + "/entry.js":                        `import "./helper.js";`,
		mainPath + "/helper.js":                       "export {};\n",
		mainPath + "/RECIPE.md":                       "# Mod recipe",
		mainPath + "/preview.png":                     "mod preview",
		mainPath + "/logic/test_definition.mjs":       `import "./absent.js";`,
		mainPath + "/test_copy.mjs":                   `import "../worker/worker.js";`,
		mainPath + "/logic/editor.d.ts":               "editor only",
		mainPath + "/logic/node_modules/a/main.js":    "not bundled",
		mainPath + "/logic/testable.js":               "export {};\n",
		"mods/test_fixture/mod.json":                  `{}`,
		"plugins/acme/test_suite/mods/suite/mod.json": `{}`,
		"plugins/acme/suite/RECIPE.md":                "# Setup",
		"plugins/acme/suite/preview.png":              "preview",
		"plugins/acme/suite/suite/generate.py":        "external support file",
		"plugins/acme/suite/mods/worker/mod.json":     `{}`,
		"plugins/acme/suite/mods/worker/worker.js":    "export {};\n",
		"plugins/acme/suite/plugin.json":              `{"name":"suite","requires":["worker"]}`,
		"plugins/acme/suite/keys.json":                `{"global":{"demo":{"command":"suite"}}}`,
		"plugins/acme/suite/README.md":                "# Display, not payload\n",
		"plugins/acme/suite/skills/hidden/SKILL.md":   "---\nname: hidden\ndescription: Embedded\n---\n",
	})
	placeFixtureGit(t, repo, "add", ".")
	placeFixtureGit(t, repo, "commit", "-m", "native collection")
	commit := gitCommitForTest(t, repo)
	oid, err := lockfile.ParseGitOID("sha1:" + commit)
	if err != nil {
		t.Fatal(err)
	}
	origin := mustCanonicalGitURL(t, repo)
	if _, err := cache.AcquireExactGit(origin, origin, oid); err != nil {
		t.Fatal(err)
	}
	profile, identity, err := targetprofile.BuiltinProfile("herdr-app")
	if err != nil {
		t.Fatal(err)
	}
	approved := map[targetprofile.Identity][]byte{identity: profile}
	var bindings []targetprofile.Binding
	var origins []string
	for _, src := range []string{fmt.Sprintf("directory: %q", repo), fmt.Sprintf("git: %q, ref: main", origin)} {
		cfg := nativeSelection(t, src, "suite")
		evidence := config.Evidence{}
		evidence.Locks[config.Organization] = &lockfile.Document{
			APIVersion: lockfile.APIVersionV2, Scope: lockfile.ScopeOrganization,
			Registries: []lockfile.GitRegistry{lockfile.NewGitRegistry(origin, "main", oid)},
		}
		got, err := resolveDirectPlacePackages(t.Context(), cfg, evidence, approved)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].Direct.Name != "suite" ||
			got[0].Direct.SourcePath != mainPath+"/mod.json" ||
			len(got[0].Direct.Requirements) != 1 || got[0].Direct.Requirements[0].Name != "worker" {
			t.Fatalf("explicit selection or helper dependency lost: %#v", got)
		}
		if !strings.Contains(strings.Join(got[0].ManualSetup, " "), "suite/") {
			t.Fatalf("missing setup guidance for companion directory: %v", got[0].ManualSetup)
		}
		var shortcut, helper, runtime bool
		for _, f := range got[0].Files {
			switch f.DestinationPath {
			case "keys.json":
				shortcut = f.Aggregate == "keys" && string(f.Bytes) == `{"global":{"demo":{"command":"suite"}}}`
			case "mods/suite/helper.js":
				helper = string(f.Bytes) == "export {};\n"
			case "mods/suite/logic/testable.js":
				runtime = true
			case "mods/suite/mod.json", "mods/suite/entry.js":
				continue
			default:
				t.Fatalf("unexpected file entered delivery: %s", f.DestinationPath)
			}
		}
		if !shortcut || !helper || !runtime {
			t.Fatal("shortcut or helper bytes lost")
		}
		bindings = append(bindings, got[0].Direct.Binding)
		origins = append(origins, got[0].Direct.SourceID)
	}
	cfg, err := serverconfig.ParseConfig([]byte(`apiVersion: agent-marketplace.io/marketplace/v1
instance: {id: native-test, name: Native Test, canonical_url: https://marketplace.test}
storage: {metadata: {driver: sqlite, dsn: /tmp/native-test.db}, blobs: {driver: filesystem, path: /tmp/native-test-blobs}}
registries: [{id: native, slug: native, origin: https://git.example.com/tools.git, ref: main, acquisition: mirror, license: MIT, roots: [{path: ., source_adapter: herdr-app}], adapter_assessments: {herdr-app: "builtin:herdr-app"}}]
`))
	if err != nil {
		t.Fatal(err)
	}
	registry := store.Registry{ID: "native", Slug: "native", Ref: "main", License: "MIT", Acquisition: store.AcquisitionMirror, Origins: []string{"https://git.example.com/tools.git"}}
	for _, root := range cfg.Registries[0].Roots {
		registry.Roots = append(registry.Roots, store.RegistryRoot(root))
	}
	rev, err := ingest.BuildRegistryRevision(t.Context(), cfg, "native-test", registry, repo, commit)
	if err != nil {
		t.Fatal(err)
	}
	var coordinates []string
	for _, item := range rev.Resources {
		coordinates = append(coordinates, item.Coordinate.Kind+"/"+item.Coordinate.Name)
		if item.Coordinate.Name == "suite" && item.Requires != `[{"kind":"herdr-app/mod","name":"worker"}]` {
			t.Fatalf("hosted dependency = %s", item.Requires)
		}
	}
	slices.Sort(coordinates)
	if !slices.Equal(coordinates, []string{"adapter/herdr-app", "herdr-app/mod/suite", "herdr-app/mod/worker"}) ||
		origins[0] == origins[1] || !strings.HasPrefix(origins[1], "git:") {
		t.Fatalf("resources or origins: %#v, %#v", coordinates, origins)
	}
	for _, item := range rev.Assessments {
		if item.Coordinate.Name == "suite" && (item.HostPackageIdentity == nil || *item.HostPackageIdentity != bindings[0] || bindings[1] != bindings[0]) {
			t.Fatalf("different three-channel package bindings: %#v %#v", item.HostPackageIdentity, bindings)
		}
	}
	for _, item := range rev.ResourceOccurrences {
		if item.Coordinate.Name == "suite" {
			if item.Commit != commit || item.SourcePath != mainPath+"/mod.json" {
				t.Fatalf("incorrect hosted source evidence: %#v", item)
			}
			return
		}
	}
	t.Fatal("main mod is missing from occurrence")
}

func expectUnchangedNativeTrees(t *testing.T, roots ...string) {
	t.Helper()
	for _, root := range roots {
		before := snapshotPlaceCheckTree(t, root)
		t.Cleanup(func() {
			if !reflect.DeepEqual(before, snapshotPlaceCheckTree(t, root)) {
				t.Errorf("refusal changed the tree under %s", root)
			}
		})
	}
}

// spec: native-adapter-ingestion/new-adapter-revision-needs-fresh-approval
func TestNativeRuleRevisionDoesNotReuseApproval(t *testing.T) {
	const rule = `into: [mods/], ingest: [{marker: components/*/entry.txt, name: directory, into: "mods/{name}/"}]`
	raw := strings.Replace(placeAdmissionProfileYAML, "into: [mods/]", rule, 1)
	fixture := newPlaceAdmissionFixtureWithProfile(t, []byte(raw))
	if err := targetprofile.RecordApproval(fixture.binding); err != nil {
		t.Fatal(err)
	}
	writeNativeFixture(t, fixture.root, map[string]string{"mods/kept/entry.txt": "existing content"})
	expectUnchangedNativeTrees(t, fixture.state, fixture.root)
	next := []byte(strings.Replace(raw, "components/*/", "updated/*/", 1))
	identity, err := targetprofile.IdentityForProfile(next)
	if err != nil {
		t.Fatal(err)
	}
	identity.SourceID = fixture.identity.SourceID
	selector := func(context.Context, string, resolver.MarketplaceResolveMode) (targetprofile.Identity, []byte, error) {
		return identity, next, nil
	}
	plan, err := preparePlaceAdmission(t.Context(), fixture.config, []string{identity.TargetID}, fixture.env, nil,
		fixture.resolver, resolver.MarketplaceResolveModeCachedNoFetch, true, nil, selector, config.Evidence{})
	if err != nil || len(plan.Pending) != 1 || plan.Pending[0] != identity || len(plan.Packages) != 0 {
		t.Fatalf("approval plan = %#v, %v", plan, err)
	}
	if got := fixture.requests.requests.Load(); got != 0 {
		t.Fatalf("pending approval made %d HTTP requests", got)
	}
}

// spec: native-adapter-ingestion/undeclared-companions-remain-optional
func TestNativeUndeclaredCompanion(t *testing.T) {
	root := t.TempDir()
	writeNativeFixture(t, root, map[string]string{
		"plugins/team/demo/plugin.json":               `{"name":"demo"}`,
		"plugins/team/demo/mods/demo/mod.json":        `{}`,
		"plugins/team/demo/mods/demo-notify/mod.json": `{}`,
		"plugins/team/other/mods/other/mod.json":      `{}`,
	})
	raw, identity, err := targetprofile.BuiltinProfile("herdr-app")
	if err != nil {
		t.Fatal(err)
	}
	cfg := nativeSelection(t, fmt.Sprintf("directory: %q", root), "demo")
	got, err := resolveDirectPlacePackages(t.Context(), cfg, config.Evidence{}, map[targetprofile.Identity][]byte{identity: raw})
	if err != nil || len(got) != 1 || len(got[0].Direct.Requirements) != 0 {
		t.Fatalf("unexpected implicit dependency or refusal: %v, %v", got, err)
	}
	if notes := strings.Join(got[0].ManualSetup, " "); !strings.Contains(notes, "demo-notify") || strings.Contains(notes, "other") {
		t.Fatalf("expected only the sibling as a setup hint, got %q", notes)
	}
}

// spec: native-adapter-ingestion/standalone-and-native-directory-sources-agree
// spec: native-adapter-ingestion/unsafe-or-incomplete-package-is-refused
// spec: native-adapter-ingestion/competing-matches-are-ambiguous
func TestNativePlaceBoundaries(t *testing.T) {
	profile, identity, err := targetprofile.BuiltinProfile("herdr-app")
	if err != nil {
		t.Fatal(err)
	}
	approved := map[targetprofile.Identity][]byte{identity: profile}
	var baseline targetprofile.Binding
	for _, prefix := range []string{"", "mods/demo/"} {
		root := t.TempDir()
		writeNativeFixture(t, root, map[string]string{
			prefix + "mod.json": `{"name":"demo"}`, prefix + "main.js": "export {};\n",
			prefix + "logic/test_copy.mjs": `import "../../other/helper.js";`,
			prefix + "RECIPE.md":           "# Display", prefix + "preview.png": "preview",
		})
		if prefix != "" {
			if err := os.Symlink(t.TempDir(), filepath.Join(root, "mods", "test_link")); err != nil {
				t.Fatal(err)
			}
		}
		got, err := resolveDirectPlacePackages(t.Context(), nativeSelection(t, fmt.Sprintf("directory: %q", root), "demo"), config.Evidence{}, approved)
		if err != nil || len(got) != 1 {
			t.Fatalf("resolve %q: %d packages, %v", prefix, len(got), err)
		}
		if len(got[0].Files) != 2 {
			t.Fatalf("unexpected payload for %q: %v", prefix, got[0].Files)
		}
		if prefix == "" {
			baseline = got[0].Direct.Binding
		} else if got[0].Direct.Binding != baseline {
			t.Fatalf("standalone and directory bindings differ: %#v and %#v", baseline, got[0].Direct.Binding)
		}
	}
	for _, test := range []struct{ name, want string }{
		{"collision", "mods/demo"}, {"missing helper", "main.js"}, {"symlink", "escape.js"},
		{"marker symlink", "mods/link"},
		{"bad aggregate", "keys.json"}, {"shipped", "built-in-manager"}, {"limit", "limit"},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			name := "demo"
			if test.name == "shipped" {
				name = "built-in-manager"
			}
			prefix := "mods/" + name + "/"
			files := map[string]string{prefix + "mod.json": `{}`}
			switch test.name {
			case "collision":
				files["plugins/acme/demo/mods/demo/mod.json"] = "{}"
			case "missing helper":
				files[prefix+"main.js"] = `import "./absent.js";`
			case "bad aggregate":
				files[prefix+"keys.json"] = `{"disallowed":{}}`
			case "limit":
				for i := range 64 {
					files[fmt.Sprintf("%shelper%d.js", prefix, i)] = "export {};\n"
				}
			}
			writeNativeFixture(t, root, files)
			if test.name == "marker symlink" {
				if err := os.Symlink(t.TempDir(), filepath.Join(root, "mods", "link")); err != nil {
					t.Fatal(err)
				}
			}
			if test.name == "symlink" {
				external := t.TempDir()
				writeNativeFixture(t, external, map[string]string{"outside.js": "export {};\n"})
				if err := os.Symlink(filepath.Join(external, "outside.js"), filepath.Join(root, prefix, "escape.js")); err != nil {
					t.Fatal(err)
				}
			}
			got, err := resolveDirectPlacePackages(t.Context(), nativeSelection(t, fmt.Sprintf("directory: %q", root), name), config.Evidence{}, approved)
			if err == nil || len(got) != 0 || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("want atomic refusal mentioning %q; got %d packages, %v", test.want, len(got), err)
			}
		})
	}
}

// spec: native-adapter-ingestion/unsafe-or-incomplete-package-is-refused
func TestNativeSyncRefusalPreservesInstallation(t *testing.T) {
	for _, failure := range []string{"helper-unbundled", "limits-exceeded"} {
		t.Run(failure, func(t *testing.T) {
			dir := t.TempDir()
			home, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			dest := filepath.Join(home, ".config", "herdr-app")
			state := filepath.Join(home, "state", "agent-marketplace")
			for _, name := range []string{dest, state} {
				if err := os.MkdirAll(name, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("HOME", home)
			t.Setenv("HERDR_APP_HOME", dest)
			t.Setenv("XDG_STATE_HOME", filepath.Dir(state))
			env := targetprofile.ApprovalEnvironment{Home: home, Platform: "linux", CanonicalStateRoot: state, Override: &dest}
			const profilePath = "adapters/herdr-app.yaml"
			profileText := strings.ReplaceAll(placeAdmissionProfileYAML, "invented-app", "herdr-app")
			profileText = strings.Replace(profileText, "INVENTED_APP_HOME", "HERDR_APP_HOME", 1)
			profileText = strings.Replace(profileText, "into: [mods/]", `into: [mods/], ingest: [{marker: mods/*/mod.json, name: directory, into: "mods/{name}/"}]`, 1)
			writeNativeFixture(t, dir, map[string]string{
				profilePath: profileText, "mods/live/mod.json": `{}`, "mods/live/main.js": "export const original = true;\n",
			})
			cfg := nativeSelection(t, fmt.Sprintf("directory: %q", dir), "live")
			entry := cfg.Registries[0]
			identity, raw, err := readDirectPlaceProfile(t.Context(), entry, config.Evidence{}, "herdr-app")
			if err != nil {
				t.Fatal(err)
			}
			profile, err := targetprofile.Parse(raw, identity)
			if err != nil {
				t.Fatal(err)
			}
			binding, err := targetprofile.ResolveApprovalBinding(profile, identity, env)
			if err != nil {
				t.Fatal(err)
			}
			if err := targetprofile.RecordApproval(binding); err != nil {
				t.Fatal(err)
			}
			selector := func(ctx context.Context, id string, _ resolver.MarketplaceResolveMode) (targetprofile.Identity, []byte, error) {
				return readDirectPlaceProfile(ctx, entry, config.Evidence{}, id)
			}
			sync := func() (PlaceSyncResult, error) {
				return syncPlaceUpserts(t.Context(), cfg, []string{"herdr-app"}, env, nil, &marketplace.Resolver{},
					resolver.MarketplaceResolveModeCachedNoFetch, "", nil, nil, nil, selector, config.Evidence{})
			}
			installed, err := sync()
			if err != nil || len(installed.Committed) != 1 {
				t.Fatalf("initial installation = %#v, %v", installed, err)
			}
			assertPlacePublishFile(t, filepath.Join(dest, "mods/live/main.js"), []byte("export const original = true;\n"), 0o644)
			_, ownership := openPlacePublishOwnership(t, placeAdmissionFixture{binding: binding})
			if !ownership.HasRecord() {
				t.Fatal("initial installation did not record ownership")
			}
			expectUnchangedNativeTrees(t, state, dest)
			files := map[string]string{
				"mods/live/main.js": "export const changed = true;\n", "mods/unsafe/mod.json": `{}`,
			}
			if failure == "helper-unbundled" {
				files["mods/unsafe/main.js"] = `import "./missing.js";`
			} else {
				for i := range 64 {
					files[fmt.Sprintf("mods/unsafe/f%d.js", i)] = "export {};\n"
				}
			}
			writeNativeFixture(t, dir, files)
			result, err := sync()
			if err == nil || !strings.Contains(err.Error(), failure) || len(result.Committed) != 0 {
				t.Fatalf("expected %s without committing: %#v, %v", failure, result, err)
			}
		})
	}
}
