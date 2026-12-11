package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// spec: configuration-settings/expansion-setting-follows-layered-and-include-precedence
func TestV4RequiresExpandInheritedFromInclude(t *testing.T) {
	dir := t.TempDir()
	fragment := `requires: {expand: true}
`
	if err := os.WriteFile(filepath.Join(dir, "fragment.yaml"), []byte(fragment), 0o644); err != nil {
		t.Fatal(err)
	}
	root := `apiVersion: agent-marketplace/v4
include: fragment.yaml
`
	rootPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(rootPath, []byte(root), 0o644); err != nil {
		t.Fatal(err)
	}
	v4, err := LoadV4ConfigFromPath(rootPath)
	if err != nil {
		t.Fatal(err)
	}
	if v4.Requires == nil || v4.Requires.Expand == nil || !*v4.Requires.Expand {
		t.Fatalf("include value must be retained when the containing file is silent: Requires = %#v", v4.Requires)
		return
	}
}

// spec: configuration-settings/invalid-expansion-values-are-rejected
func TestV4RequiresExpandRejectsInvalidValues(t *testing.T) {
	cases := map[string]struct {
		body string
		code string
	}{
		"non-mapping": {"requires: yes\n", "v4.type"},
		"non-boolean": {"requires: {expand: yes please}\n", "v4.type"},
		"unknown key": {"requires: {unknown: true}\n", "v4.unknown-field"},
	}
	for name, tc := range cases {
		_, err := ParseV4Config([]byte("apiVersion: agent-marketplace/v4\n"+tc.body), "config.yaml", true)
		var v4Err *V4ValidationError
		if err == nil || !errors.As(err, &v4Err) {
			t.Fatalf("%s: expected a V4ValidationError, got %v", name, err)
		}
		if v4Err.Code != tc.code {
			t.Fatalf("%s: stable validation code = %q, want %q (err %v)", name, v4Err.Code, tc.code, err)
		}
	}
}
