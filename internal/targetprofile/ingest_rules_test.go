package targetprofile

import (
	"strings"
	"testing"
)

// spec: native-adapter-ingestion/invalid-source-declarations-fail-closed
func TestNativeIngestRuleValidation(t *testing.T) {
	const rule = `marker: components/*/entry.txt, name: directory, into: "mods/{name}/"`
	for _, tc := range []struct{ change, field string }{
		{rule, ""},
		{rule + ", unknown: true", "unknown"},
		{rule + ", command: [install.sh]", "command"},
		{strings.Replace(rule, "components/", "/components/", 1), "marker"},
		{strings.Replace(rule, "components/", "../components/", 1), "marker"},
		{strings.Replace(rule, "mods/", "../mods/", 1), "into"},
	} {
		t.Run(tc.change, func(t *testing.T) {
			data := []byte(strings.Replace(validProfileYAML, "verify: initial-load}}", "verify: initial-load, ingest: [{"+tc.change+"}]}}", 1))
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
