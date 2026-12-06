package harnesscompile

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// mergeArtifact builds the one merge artifact these tests materialize.
func mergeArtifact(path, desired string) *Result {
	return &Result{
		Artifacts: []Artifact{{
			Path:              path,
			Bytes:             []byte(desired),
			MergeWithExisting: true,
			ManagedByField:    "_managed_by",
			ManagedByValue:    "agent-marketplace",
		}},
	}
}

// spec: materialization/sdk-merge-comparison-retains-original-state-and-absence
func TestMaterializeMarkerMergeDesiredUsesCapturedInputAndAbsence(t *testing.T) {
	for _, present := range []bool{true, false} {
		t.Run(map[bool]string{true: "existing", false: "absent"}[present], func(t *testing.T) {
			outDir := t.TempDir()
			const existing = `{"mcpServers":{"manual":{"command":"manual"}}}`
			if present {
				if err := os.WriteFile(filepath.Join(outDir, "mcp.json"), []byte(existing), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			desired := []byte(`{"mcpServers":{"selected":{"command":"selected"}}}`)
			result := mergeArtifact("mcp.json", string(desired))
			result.Artifacts = append(result.Artifacts, Artifact{Path: "ordinary.txt", Bytes: []byte("ordinary")})
			called := false
			report, err := Materialize(result, outDir, WithWriteMode(WriteModeOverwrite), WithMarkerMergeDesired(func(path string, observed, wanted []byte) ([]byte, error) {
				called = true
				if path != "mcp.json" || !bytes.Equal(wanted, desired) {
					t.Fatalf("callback inputs path=%q desired=%q", path, wanted)
				}
				if present && string(observed) != existing || !present && len(observed) != 0 {
					t.Fatalf("callback observed = %q, present=%v", observed, present)
				}
				return []byte(`{"mcpServers":{"selected":{"command":"selected"},"preview":{"command":"preview"}}}`), nil
			}))
			if err != nil || !called {
				t.Fatalf("Materialize callback called=%v report=%+v err=%v", called, report, err)
			}
			if !strings.Contains(string(mustReadFile(t, filepath.Join(outDir, "mcp.json"))), `"preview"`) {
				t.Fatal("transformed marker member was not merged")
			}
			if present && !strings.Contains(string(mustReadFile(t, filepath.Join(outDir, "mcp.json"))), `"manual"`) {
				t.Fatal("existing handwritten member was not preserved")
			}
			if string(mustReadFile(t, filepath.Join(outDir, "ordinary.txt"))) != "ordinary" {
				t.Fatal("marker callback changed an ordinary artifact")
			}
		})
	}
}

func mustReadFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
