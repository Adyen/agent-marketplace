package windowstest

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
)

const skillDoc = "---\nname: review\ndescription: Review the diff\nx-agent-marketplace-kind: command\ntriggers:\n  - user\nallowed-tools:\n  - read\n---\nInert command body.\n"
const skillPath = "skills/review/SKILL.md"

func compileFixture(t *testing.T) *hcc.Result {
	t.Helper()
	src := fstest.MapFS{".devin/" + skillPath: {Data: []byte(skillDoc)}}
	result, err := hcc.Convert(src, hcc.HarnessDevin, hcc.TargetDevin)
	if err != nil {
		t.Fatal(err)
	}
	if result.HasErrors() || len(result.Artifacts) != 1 {
		t.Fatalf("conversion did not yield one artifact: %+v", result)
	}
	artifact := result.Artifacts[0]
	if artifact.Path != skillPath || string(artifact.Bytes) != skillDoc {
		t.Fatalf("artifact = %q, %q; want %q, %q", artifact.Path, artifact.Bytes, skillPath, skillDoc)
	}
	return result
}

// spec: harness-compilation/windows-in-memory-conversion-preserves-expected-artifacts
func TestWindowsCompilerRoundTripsConvertedSkill(t *testing.T) {
	compileFixture(t)
}

// spec: harness-compilation/windows-pruning-requests-refuse-before-output-mutation
func TestWindowsCompilerRefusesPruningBeforeWrites(t *testing.T) {
	result := compileFixture(t)
	for _, tc := range []struct {
		name string
		opts []hcc.WriteOption
	}{
		{"explicit prune", []hcc.WriteOption{hcc.WithPruneStale(true)}},
		{"sync mode", []hcc.WriteOption{hcc.WithWriteMode(hcc.WriteModeSync)}},
		{"dry-run prune", []hcc.WriteOption{hcc.WithPruneStale(true), hcc.WithDryRun()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent := t.TempDir()
			output := filepath.Join(parent, "missing")
			refuse := func(path string) {
				t.Helper()
				report, err := hcc.Materialize(result, path, tc.opts...)
				if report != nil || !errors.Is(err, fsboundary.ErrUnsupportedPlatform) {
					t.Fatalf("Materialize = %v, %v; want unsupported platform and no report", report, err)
				}
			}
			refuse(output)
			if _, err := os.Lstat(output); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("refusal created output root: %v", err)
			}
			stale := filepath.Join(parent, "stale.txt")
			if err := os.WriteFile(stale, []byte("keep existing bytes"), 0o600); err != nil {
				t.Fatal(err)
			}
			refuse(parent)
			if got, err := os.ReadFile(stale); err != nil || string(got) != "keep existing bytes" {
				t.Fatalf("existing output changed: %q, %v", got, err)
			}
			entries, err := os.ReadDir(parent)
			if err != nil || len(entries) != 1 || entries[0].Name() != "stale.txt" {
				t.Fatalf("refusal changed the output namespace: %v, %v", entries, err)
			}
		})
	}
}
