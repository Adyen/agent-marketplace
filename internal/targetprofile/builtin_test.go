package targetprofile

import "testing"

func TestBuiltinHerdrAppProfile(t *testing.T) {
	raw, identity, err := BuiltinProfile("herdr-app")
	if err != nil {
		t.Fatalf("BuiltinProfile() error = %v", err)
	}
	profile, err := Parse(raw, identity)
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if identity.TargetID != "herdr-app" || identity.SourceID != "builtin:agent-marketplace" ||
		profile.ID != "herdr-app" || len(profile.Platforms) != 2 ||
		profile.Kinds["mod"].Verify != "initial-load" ||
		profile.Kinds["layout"].Verify != "" ||
		profile.Kinds["theme"].Verify != "" ||
		len(profile.Host.Shipped["mod"]) == 0 || len(profile.Host.Shipped["layout"]) == 0 {
		t.Fatalf("built-in profile identity or kinds = %#v, %#v", identity, profile)
	}
}
