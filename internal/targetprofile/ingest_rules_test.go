package targetprofile

import (
	"strings"
	"testing"
)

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
