package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testMarketplaceDigest = "sha256:0000000000000000000000000000000000000000000000000000000000000000"

const testMarketplaceRevision = "sha256:1111111111111111111111111111111111111111111111111111111111111111"

func testMarketplacePin() MarketplaceResourcePin {
	return MarketplaceResourcePin{
		RegistryID: "source-one", RegistrySlug: "source-slug", Kind: "skill", Name: "review",
		Revision: testMarketplaceRevision, Digest: testMarketplaceDigest, Acquisition: MarketplaceAcquisitionMirror,
	}
}

// These fixtures are authored v4 documents, not converted runtime pins.
func writeMarketplaceV4(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("apiVersion: agent-marketplace/v4\n"+body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Exercise the supported candidate API and existing publication/snapshot
// primitives. No exact installation evidence is written into consumer roots.
func commitMarketplaceEdit(path string, source Source, edit func(*LayerEditor) error) (*FileSnapshot, ConfigFileCommit, error) {
	var snapshot *FileSnapshot
	var commit ConfigFileCommit
	err := withConfigPathLock(path, func() error {
		var err error
		snapshot, err = SnapshotConfigFile(path)
		if err != nil {
			return err
		}
		editor, err := OpenLayerEditor(LayerTarget{Source: source, StagedPath: path, DeclaringPath: path})
		if err != nil {
			return err
		}
		if err := edit(editor); err != nil {
			return err
		}
		candidate, err := editor.Render()
		if err != nil {
			return err
		}
		commit = NewConfigFileCommit(candidate.Bytes)
		if !candidate.Changed {
			return nil
		}
		return writeConfigDocumentData(path, candidate.Mode, candidate.Bytes)
	})
	return snapshot, commit, err
}

func marketplaceIncludeEdit(endpoint string, pins ...MarketplaceResourcePin) func(*LayerEditor) error {
	return func(editor *LayerEditor) error {
		binding, err := editor.EnsureMarketplaceSource(endpoint)
		if err != nil {
			return err
		}
		return editor.IncludeMarketplacePins(binding, pins)
	}
}

func requireMarketplaceV4Code(t *testing.T, err error, code string) {
	t.Helper()
	var validation *V4ValidationError
	if !errors.As(err, &validation) || validation.Code != code {
		t.Fatalf("error = %v, want V4ValidationError code %q", err, code)
	}
}

type marketplaceFileState struct {
	data []byte
	info os.FileInfo
}

func marketplaceState(t *testing.T, path string) marketplaceFileState {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return marketplaceFileState{data: data, info: info}
}

func requireMarketplaceUnchanged(t *testing.T, path string, before marketplaceFileState) {
	t.Helper()
	after := marketplaceState(t, path)
	if !bytes.Equal(before.data, after.data) || !os.SameFile(before.info, after.info) || before.info.Mode() != after.info.Mode() || !before.info.ModTime().Equal(after.info.ModTime()) {
		t.Fatalf("refused/no-op edit changed bytes or metadata of %s", path)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp-") || strings.HasPrefix(entry.Name(), ".config-rollback-") {
			t.Fatalf("staging residue remains: %s", entry.Name())
		}
	}
}
