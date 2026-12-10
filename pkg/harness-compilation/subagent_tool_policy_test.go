package harnesscompile

import (
	"bytes"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/internal/yamlfm"
	"reflect"
	"strings"
	"testing"
)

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
