package config

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

// spec: marketplace-runtime-configuration/registry-level-binding-assesses-all-matching-target-packages-with-exact-digests
// spec: marketplace-runtime-configuration/invalid-or-missing-registry-level-profile-binding-fails-closed
func TestTargetProfileAssessmentBindings(t *testing.T) {
	for _, tc := range []struct {
		binding string
		want    map[string]string
	}{
		{"      herdr-app: builtin:herdr-app\n", map[string]string{"herdr-app": "builtin:herdr-app"}},
		{"      invented-app: profiles/invented-app.yaml\n", map[string]string{"invented-app": "profiles/invented-app.yaml"}},
	} {
		cfg, err := ParseConfig(targetProfileAssessmentConfig(tc.binding))
		if err != nil {
			t.Fatalf("ParseConfig() error = %v", err)
		}
		if got := cfg.TargetProfileAssessmentsFor("src-test"); !maps.Equal(got, tc.want) {
			t.Fatalf("registry lookup = %#v, want %#v", got, tc.want)
		}
		if got := cfg.TargetProfileAssessmentsFor("other-registry"); got != nil {
			t.Fatalf("lookup for another registry = %#v, want nil", got)
		}
	}

	for _, tc := range []struct {
		binding, target string
	}{
		{"      invented-app: \"\"\n", "invented-app"},
		{"      \"Invalid/ID\": profiles/profile.yaml\n", "Invalid/ID"},
		{"      invented-app: builtin:invented-app\n", "invented-app"},
	} {
		_, err := ParseConfig(targetProfileAssessmentConfig(tc.binding))
		if err == nil || !strings.Contains(err.Error(), `registry "src-test"`) ||
			!strings.Contains(err.Error(), `target "`+tc.target+`"`) {
			t.Fatalf("ParseConfig() error = %v, want registry and target diagnostic", err)
		}
	}
}

// spec: marketplace-runtime-configuration/a-same-commit-indexing-change-refreshes-once
func TestTargetProfileAssessmentBindingsRefreshClassification(t *testing.T) {
	absent, err := ParseConfig([]byte(validConfigYAML()))
	if err != nil {
		t.Fatalf("ParseConfig() without bindings: %v", err)
	}
	bound, err := ParseConfig(targetProfileAssessmentConfig("      herdr-app: builtin:herdr-app\n"))
	if err != nil {
		t.Fatalf("ParseConfig() with binding: %v", err)
	}
	empty, err := ParseConfig(targetProfileAssessmentConfig(""))
	if err != nil {
		t.Fatalf("ParseConfig() with empty bindings: %v", err)
	}

	for _, tc := range []struct {
		name      string
		running   Config
		candidate Config
		want      []string
	}{
		{name: "binding added", running: absent, candidate: bound, want: []string{"src-test"}},
		{name: "binding removed", running: bound, candidate: absent, want: []string{"src-test"}},
		{name: "empty equals absent", running: absent, candidate: empty},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Classify(tc.running, tc.running, tc.candidate)
			if err != nil {
				t.Fatalf("Classify() error = %v", err)
			}
			if !slices.Equal(got.IndexingChanged, tc.want) {
				t.Fatalf("IndexingChanged = %v, want %v", got.IndexingChanged, tc.want)
			}
		})
	}
}

func targetProfileAssessmentConfig(binding string) []byte {
	raw := validConfigYAML()
	const marker = "    ref: main\n"
	return []byte(strings.Replace(raw, marker,
		marker+"    target_profile_assessments:\n"+binding, 1))
}
