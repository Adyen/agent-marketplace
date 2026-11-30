//go:build unix

package ownership

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
)

// spec: backup-recovery/interrupted-aggregate-publication-recovers-cleanly-without-read-only-replay
// spec: resource-removal/package-removal-prunes-unchanged-entries-and-clears-ceded-tombstones
func TestAggregateOwnershipRecoveryAndSelectiveRetirement(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, stateRoot := filepath.Join(base, "target"), filepath.Join(base, "state")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stateRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(root, "mcp.json")
	record := &fixture{t: t, targetRoot: root, stateRoot: stateRoot, rel: "mcp.json", absFile: filePath}
	store := record.store()
	mustApply(t, store, Mutation{
		Rel: "mcp.json", AbsFile: filePath, NextBytes: []byte(`{"mcpServers":{"original":{}}}` + "\n"),
		Entries: []Entry{mcpEntry("original", "fixture", `{"command":"original"}`)}, Reason: ReasonSync,
	})

	rootDir, err := fsboundary.OpenDir(root)
	if err != nil {
		t.Fatal(err)
	}
	rootIdentity := rootDir.Identity()
	if err := rootDir.Close(); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(stateRoot, "dependencies")
	command := exec.Command(os.Args[0], "-test.run=^TestAggregateOwnershipRecoveryChild$")
	command.Env = append(os.Environ(),
		"AGGREGATE_OWNERSHIP_RECOVERY_CHILD=1",
		"AGGREGATE_OWNERSHIP_RECOVERY_ROOT="+root,
		"AGGREGATE_OWNERSHIP_RECOVERY_STATE="+stateRoot,
	)
	output, childErr := command.CombinedOutput()
	var exitErr *exec.ExitError
	if !errors.As(childErr, &exitErr) || exitErr.ExitCode() != 86 {
		t.Fatalf("aggregate transaction child = %v, want interruption exit 86:\n%s", childErr, output)
	}
	if err := dependencytxn.CheckPending(stateDir); err == nil || !strings.Contains(err.Error(), "dependency.recovery-required") {
		t.Fatalf("CheckPending error = %v, want recovery-required", err)
	}
	if err := dependencytxn.Recover(context.Background(), stateDir); err != nil {
		t.Fatalf("Recover aggregate ownership transaction: %v", err)
	}
	snapshot, err := store.SnapshotState()
	if err != nil {
		t.Fatal(err)
	}
	recovered, err := store.PlaceFromSnapshot(snapshot)
	if err != nil || len(recovered.Packages) != 1 || len(recovered.ProfileEntries) != 1 ||
		len(recovered.CededProfileEntries) != 1 {
		t.Fatalf("recovered aggregate ownership = %#v, %v", recovered, err)
	}

	retired := PlaceProjection{
		Packages: []PlacePackage{}, ProfileEntries: []ProfileEntry{},
		CededProfileEntries: []CededProfileEntry{},
	}
	ownershipFile, err := store.PreparePlace(snapshot, retired)
	if err != nil {
		t.Fatal(err)
	}
	_, err = dependencytxn.CommitPlace(context.Background(), stateDir, dependencytxn.PlacePlan{
		Root: root, RootIdentity: rootIdentity, Ownership: ownershipFile,
	})
	if err != nil {
		t.Fatalf("commit selective aggregate retirement: %v", err)
	}
	snapshot, err = store.SnapshotState()
	if err != nil {
		t.Fatal(err)
	}
	got, err := store.PlaceFromSnapshot(snapshot)
	if err != nil || len(got.Packages) != 0 || len(got.ProfileEntries) != 0 || len(got.CededProfileEntries) != 0 {
		t.Fatalf("retired aggregate projection = %#v, %v", got, err)
	}
	if entries := snapshot.record.Files["mcp.json"].Entries; len(entries) != 1 ||
		!reflect.DeepEqual(entries[0], mcpEntry("original", "fixture", `{"command":"original"}`)) {
		t.Fatalf("selective retirement changed unrelated ownership entries: %#v", entries)
	}
}

func TestAggregateOwnershipRecoveryChild(t *testing.T) {
	if os.Getenv("AGGREGATE_OWNERSHIP_RECOVERY_CHILD") != "1" {
		return
	}
	root := os.Getenv("AGGREGATE_OWNERSHIP_RECOVERY_ROOT")
	stateRoot := os.Getenv("AGGREGATE_OWNERSHIP_RECOVERY_STATE")
	store := (&fixture{t: t, targetRoot: root, stateRoot: stateRoot}).store()
	snapshot, err := store.SnapshotState()
	if err != nil {
		t.Fatal(err)
	}
	ownershipFile, err := store.PreparePlace(snapshot, aggregateRecoveryPlaceProjection())
	if err != nil {
		t.Fatal(err)
	}
	rootDir, err := fsboundary.OpenDir(root)
	if err != nil {
		t.Fatal(err)
	}
	rootIdentity := rootDir.Identity()
	if err := rootDir.Close(); err != nil {
		t.Fatal(err)
	}
	_, err = dependencytxn.CommitPlace(context.Background(), filepath.Join(stateRoot, "dependencies"),
		dependencytxn.PlacePlan{Root: root, RootIdentity: rootIdentity, Ownership: ownershipFile},
		dependencytxn.WithFaultHook(func(point dependencytxn.FaultPoint) error {
			if point.Stage == dependencytxn.FaultPlaceAfterOwnership {
				os.Exit(86)
			}
			return nil
		}))
	if err != nil {
		t.Fatal(err)
	}
	t.Fatal("child transaction returned without reaching the crash boundary")
}

func aggregateRecoveryPlaceProjection() PlaceProjection {
	profile := targetprofile.Identity{
		TargetID: "herdr-app", SourceID: "builtin:agent-marketplace",
		RevisionDigest: "sha256:" + strings.Repeat("a", 64),
	}
	packageID := strings.Repeat("b", 64)
	return PlaceProjection{
		Packages: []PlacePackage{{
			ID: packageID, Kind: "herdr-app/shortcuts", Name: "quick",
			Binding: targetprofile.Binding{
				PackageContentDigest:  "sha256:" + strings.Repeat("c", 64),
				DeliveryMappingDigest: "sha256:" + strings.Repeat("d", 64),
				ProfileDigest:         profile.RevisionDigest, ProfileIdentity: profile,
			},
			GenerationKey: strings.Repeat("e", 64),
		}},
		ProfileEntries: []ProfileEntry{{
			File: "keys.json", ContentDigest: Digest([]byte(`{"global":{"shortcut":{"key":"alt+s"}}}`)),
			Entry: Entry{
				Kind: KindProfileEntry, Container: "global", Key: "shortcut",
				IdentityDigest: Digest([]byte("profile-entry/v1\x00global\x00shortcut")),
				ValueDigest:    Digest([]byte(`{"key":"alt+s"}`)), Resource: packageID,
				ProfileDigest: profile.RevisionDigest,
			},
		}},
		CededProfileEntries: []CededProfileEntry{{
			PackageID: packageID, File: "keys.json", Container: "global", Key: "ceded",
		}},
	}
}
