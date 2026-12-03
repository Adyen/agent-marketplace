package config

import (
	"reflect"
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
		method := reflect.ValueOf(cfg).MethodByName("TargetProfileAssessmentsFor")
		if !method.IsValid() {
			t.Fatal("Config.TargetProfileAssessmentsFor is missing")
		}
		if got := method.Call([]reflect.Value{reflect.ValueOf("src-test")})[0].Interface(); !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("registry lookup = %#v, want %#v", got, tc.want)
		}
		if got := method.Call([]reflect.Value{reflect.ValueOf("other-registry")})[0]; !got.IsNil() {
			t.Fatalf("lookup for another registry = %#v, want nil", got.Interface())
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

func targetProfileAssessmentConfig(binding string) []byte {
	raw := validConfigYAML()
	const marker = "    ref: main\n"
	return []byte(strings.Replace(raw, marker,
		marker+"    target_profile_assessments:\n"+binding, 1))
}
