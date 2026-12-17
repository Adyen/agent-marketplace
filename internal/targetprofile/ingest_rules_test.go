package targetprofile

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/fsboundary"
)

// spec: native-adapter-ingestion/owner-support-directories-remain-manual
// spec: native-adapter-ingestion/undeclared-companions-remain-optional
// spec: native-adapter-ingestion/plugin-collection-contains-multiple-mods
func TestNativeOwnerBesidePackage(t *testing.T) {
	data := replaceProfileText(t, "verify: initial-load}}", `verify: initial-load, ingest: [
		{marker: components/*/entry.txt, name: directory, into: "mods/{name}/", owner_up: 1, metadata: plugin.json, display: [preview.png]},
		{marker: components/*/other.txt, name: directory, into: "mods/{name}/", owner_up: 2, metadata: plugin.json}]}}`)
	dir := t.TempDir()
	for name, content := range map[string]string{
		"plugin.json":                 `{"name":"other"}`,
		"components/other/other.txt":  "other payload",
		"components/plugin.json":      `{"name":"demo"}`,
		"components/demo/entry.txt":   "payload",
		"components/preview.png":      "owner preview",
		"components/demo/preview.png": "local preview",
	} {
		writePackageFixtureFile(t, filepath.Join(dir, name), []byte(content), 0o644)
	}
	root, err := fsboundary.OpenDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	pkgs, err := LoadNativePackages(root, data, profileIdentity(data, "invented-app"), PackageLimits{FileCount: 4, FileBytes: 1024, TotalBytes: 4096})
	if err != nil || len(pkgs) != 2 {
		t.Fatalf("load native package: %d packages, %v", len(pkgs), err)
	}
	for _, pkg := range pkgs {
		if len(pkg.Metadata.ManualSetup) != 0 {
			t.Fatalf("%s has no separate support or same-owner siblings, got %v", pkg.Name, pkg.Metadata.ManualSetup)
		}
	}
	pkg := pkgs[0]
	if len(pkg.Files) != 1 || pkg.Files[0].DestinationPath != "mods/demo/entry.txt" {
		t.Fatalf("unexpected package payload: %v", pkg.Files)
	}
	if !slices.Contains(pkg.DisplayFiles, "preview.png") || !slices.Contains(pkg.DisplayFiles, "components/demo/preview.png") {
		t.Fatalf("missing owner or local preview: %v", pkg.DisplayFiles)
	}
}

// spec: native-adapter-ingestion/invalid-source-declarations-fail-closed
// spec: native-adapter-ingestion/name-filters-cannot-hide-required-files
func TestNativeIngestRuleValidation(t *testing.T) {
	const rule = `marker: components/*/entry.txt, name: directory, into: "mods/{name}/"`
	for _, tc := range []struct{ change, field string }{
		{"{" + rule + "}", ""},
		{"{" + rule + ", unknown: true}", "unknown"},
		{"{" + rule + ", command: [install.sh]}", "command"},
		{"{" + strings.Replace(rule, "components/", "/components/", 1) + "}", "marker"},
		{"{" + strings.Replace(rule, "components/", "../components/", 1) + "}", "marker"},
		{"{" + strings.Replace(rule, "mods/", "../mods/", 1) + "}", "into"},
		{"{" + rule + "}, {" + rule + "}", "ingest[1].marker"},
		{"{" + rule + `, files: [{source_path: a, destination_path: output}, {source_path: b, destination_path: output}]}`, "ingest[0].files"},
		{"{" + rule + ", required: [helper.txt], exclude: [helper.txt]}", "ingest[0].required"},
		{"{" + rule + ", required: [extras/helper.txt], exclude: [extras]}", "ingest[0].required"},
		{"{" + rule + `, exclude_names: ["test_*", "*.d.ts"]}`, ""},
		{"{" + rule + `, exclude_names: [".*"]}`, ""},
		{"{" + rule + `, exclude_names: ["."]}`, "ingest[0].exclude_names"},
		{"{" + rule + `, required: [logic/.private/helper.js], exclude_names: [".*"]}`, "ingest[0].required"},
		{"{" + rule + `, exclude_names: ["comp*"]}`, "ingest[0].marker"},
		{"{" + rule + `, exclude_names: ["foo/*"]}`, "ingest[0].exclude_names"},
		{"{" + rule + `, exclude_names: ["**"]}`, "ingest[0].exclude_names"},
		{"{" + rule + `, exclude_names: ["*.txt"]}`, "ingest[0].marker"},
		{"{" + rule + `, metadata: plugin.json, exclude_names: ["*.json"]}`, "ingest[0].metadata"},
		{"{" + rule + `, display: [notes/README.md], exclude_names: ["*.md"]}`, "ingest[0].display"},
		{"{" + rule + `, required: [logic/test_data/helper.js], exclude_names: ["test_*"]}`, "ingest[0].required"},
		{"{" + rule + `, files: [{source_path: logic/types.d.ts, destination_path: out}], exclude_names: ["*.d.ts"]}`, "ingest[0].files"},
	} {
		t.Run(tc.change, func(t *testing.T) {
			data := []byte(strings.Replace(validProfileYAML, "verify: initial-load}}", "verify: initial-load, ingest: ["+tc.change+"]}}", 1))
			_, err := Parse(data, profileIdentity(data, "invented-app"))
			if tc.field == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.field) || strings.Contains(err.Error(), "field ingest not found") {
				t.Fatalf("want diagnostic for %s, got %v", tc.field, err)
			}
		})
	}
}
