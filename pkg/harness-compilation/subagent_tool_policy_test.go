package harnesscompile

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/bundle"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/compile"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/internal/yamlfm"
)

// spec: plugin-packages/unknown-factory-plugin-tool-remains-blocked
func TestLookupRejectsUnknownFactoryPluginTool(t *testing.T) {
	src := fstest.MapFS{"reader.md": {Data: []byte("---\ndescription: Reader\ntools: [Read, UnknownTool]\n---\nRead files.\n")}}
	droid, err := bundle.LoadFactoryPluginDroid(src, "reader.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []compile.Target{compile.TargetFactory, compile.TargetDevin} {
		t.Run(string(target), func(t *testing.T) {
			c, ok := compile.Lookup(target)
			if !ok {
				t.Fatal("compiler not registered")
			}
			check := func(arts []artifact.Artifact, ds []diag.Diagnostic, err error) {
				t.Helper()
				if err != nil || len(arts) != 0 || len(ds) != 1 || ds[0].Code != diag.CodeSubagentFactoryToolUnknown || ds[0].Severity != diag.SeverityError {
					t.Errorf("got %d artifacts, diagnostics %+v, error %v", len(arts), ds, err)
				}
			}
			check(c.Translate(droid))
			check(c.(compile.OptionAwareCompiler).TranslateWithOptions(droid, compile.Options{}))
		})
	}
}

func requireNativeSubagentTools(t *testing.T, result *Result, key string, want []string) {
	t.Helper()
	if result.HasErrors() {
		t.Fatalf("native policy rejected: %+v", result.Diagnostics)
	}
	var data []byte
	for _, output := range result.Artifacts {
		if strings.HasSuffix(output.Path, "/reader.md") {
			if data != nil {
				t.Fatal("multiple reader artifacts")
			}
			data = output.Bytes
		}
	}
	if data == nil {
		t.Fatalf("no reader artifact: %+v", result.Artifacts)
	}
	fields, _, err := yamlfm.ParseYAMLFrontmatter(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	value, present := fields[key]
	if want == nil {
		if present {
			t.Fatalf("absent policy gained %s: %#v", key, value)
		}
		return
	}
	expected := make([]any, len(want))
	for i, tool := range want {
		expected[i] = tool
	}
	if !present || !reflect.DeepEqual(value, expected) {
		t.Fatalf("%s = %#v, want exactly %#v", key, value, expected)
	}
}
