package materialize

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/config"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

type checkoutModesFixture struct {
	state         *portableState
	outDir, cache string
	output        string
}

func (f checkoutModesFixture) sync(t *testing.T, body string, mode fs.FileMode) (*hcc.WriteReport, int) {
	t.Helper()
	file := artifact.Artifact{Path: "run.sh", Bytes: []byte(body), Mode: mode}
	cached := filepath.Join(f.cache, file.Path)
	if err := os.WriteFile(cached, file.Bytes, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(cached, mode); err != nil {
		t.Fatal(err)
	}
	meta := map[string]skillLink{file.Path: {resourceName: "run", kind: ir.KindCommand}}
	report, diags, err := syncPortableArtifactFiles(f.outDir, []artifact.Artifact{file}, f.cache, false, false, meta, f.state, hcc.TargetClaude, "commands", map[string]bool{})
	if err != nil {
		t.Fatal(err)
	}
	return report, len(diags)
}

func newCheckoutModesFixture(t *testing.T, mode fs.FileMode) checkoutModesFixture {
	t.Helper()
	fixture := checkoutModesFixture{
		state:  &portableState{entries: make(map[string]portableManifestEntry)},
		outDir: t.TempDir(), cache: t.TempDir(),
	}
	fixture.output = filepath.Join(fixture.outDir, "run.sh")
	if report, _ := fixture.sync(t, "v1", mode); len(report.Written) != 1 {
		t.Fatalf("fixture was not installed: %+v", report)
	}
	return fixture
}

// spec: materialization/executable-permission-change-remains-a-local-edit
func TestPortableOwnershipTracksOnlyExecutablePermission(t *testing.T) {
	for _, tc := range []struct {
		installed, current fs.FileMode
		owned              bool
	}{
		{0o644, 0o664, true},
		{0o644, 0o600, true},
		{0o755, 0o775, true},
		{0o755, 0o700, true},
		{0o644, 0o755, false},
		{0o755, 0o644, false},
	} {
		t.Run(fmt.Sprintf("%04o to %04o", tc.installed, tc.current), func(t *testing.T) {
			fixture := newCheckoutModesFixture(t, tc.installed)
			if err := os.Chmod(fixture.output, tc.current); err != nil {
				t.Fatal(err)
			}
			report, collisions := fixture.sync(t, "v2", tc.installed)
			if updated := len(report.Written) == 1; updated != tc.owned || (collisions == 0) != tc.owned {
				t.Fatalf("updated=%v collisions=%d, want owned=%v", updated, collisions, tc.owned)
			}
			want := "v1"
			if tc.owned {
				want = "v2"
			}
			assertCleanupBytes(t, fixture.output, want)
		})
	}
}

// spec: materialization/digests-from-earlier-releases-keep-proving-ownership
func TestPortableOwnershipAcceptsExactDigestsFromEarlierReleases(t *testing.T) {
	fixture := newCheckoutModesFixture(t, 0o664)
	const path = "commands/run.sh"
	recorded := portableBytesDigestWith([]byte("v1"), 0o664, exactPortableModes)
	fixture.state.add(hcc.TargetClaude, path, recorded)

	if report, collisions := fixture.sync(t, "v1", 0o664); len(report.Written) != 0 || collisions != 0 {
		t.Fatalf("unchanged sync wrote %v with %d collisions", report.Written, collisions)
	}
	if entry, _ := fixture.state.entry(hcc.TargetClaude, path); entry.Digest != recorded {
		t.Fatalf("unchanged sync replaced digest %s with %s, which earlier releases cannot match", recorded, entry.Digest)
	}

	report, collisions := fixture.sync(t, "v2", 0o664)
	if len(report.Written) != 1 || collisions != 0 {
		t.Fatalf("an unchanged output recorded by an earlier release was not updated: %+v, %d collisions", report, collisions)
	}
	assertCleanupBytes(t, fixture.output, "v2")

	entry, _ := fixture.state.entry(hcc.TargetClaude, path)
	if want := portableBytesDigestWith([]byte("v2"), 0o644, exactPortableModes); entry.Digest != want {
		t.Fatalf("recorded digest %s depends on the umask, want %s", entry.Digest, want)
	}
}

// spec: materialization/teammates-with-different-umasks-share-one-manifest
func TestHookSupportVerificationKeepsExactCachePermissions(t *testing.T) {
	for _, tc := range []struct {
		mode    config.MaterializationMode
		current fs.FileMode
		valid   bool
	}{
		{config.MaterializationModeFile, 0o755, true},
		{config.MaterializationModeFile, 0o775, true},
		{config.MaterializationModeFile, 0o644, false},
		{config.MaterializationModeSymlink, 0o755, true},
		{config.MaterializationModeSymlink, 0o775, false},
	} {
		t.Run(fmt.Sprintf("%s/%04o", tc.mode, tc.current), func(t *testing.T) {
			outputs, cache := t.TempDir(), t.TempDir()
			support := nativeHookInstalledSupport{
				outputRoot: outputs, relativePath: "guard.sh", outputPath: filepath.Join(outputs, "guard.sh"),
				mode: tc.mode, capturedBytes: []byte("guard"), capturedMode: 0o755,
			}
			file := support.outputPath
			if tc.mode == config.MaterializationModeSymlink {
				file = filepath.Join(cache, "guard.sh")
				support.cacheRoot, support.expectedSymlinkTarget = cache, file
				if err := os.Symlink(file, support.outputPath); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(file, support.capturedBytes, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(file, tc.current); err != nil {
				t.Fatal(err)
			}
			if err := verifyNativeHookSupportOutput(support); (err == nil) != tc.valid {
				t.Fatalf("verification = %v, want valid=%v", err, tc.valid)
			}
		})
	}
}
