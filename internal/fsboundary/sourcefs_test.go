package fsboundary

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestSourceFSStatRejectsSizeChangeAfterOpen(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "payload.txt")
	mustWrite(t, path, []byte("a"), 0o600)
	source, err := OpenSourceFS(root)
	mustNoErr(t, "open source", err)
	defer func() { _ = source.Close() }()
	captured, err := source.captureSource("payload.txt")
	mustNoErr(t, "capture source", err)
	defer func() { _ = captured.Close() }()
	info, err := statCapturedSource(captured, nil)
	if err != nil || info.Size() != 1 {
		t.Fatalf("unchanged source: %v, %v", info, err)
	}
	info, err = statCapturedSource(captured, func() {
		mustWrite(t, path, []byte("longer"), 0o600)
	})
	if info != nil || !errors.Is(err, ErrGenerationConflict) {
		t.Fatalf("changed source: got %v, %v; want generation conflict", info, err)
	}
}

func TestSourceFSStatRegularFile(t *testing.T) {
	root := t.TempDir()
	payload := []byte("regular source payload\n")
	if err := os.WriteFile(filepath.Join(root, "payload.txt"), payload, 0o600); err != nil {
		t.Fatal(err)
	}
	source, err := OpenSourceFS(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = source.Close() })
	info, err := fs.Stat(source, "payload.txt")
	if err != nil {
		t.Fatalf("fs.Stat regular file failed: %v", err)
	}
	if !info.Mode().IsRegular() || info.Size() != int64(len(payload)) || info.Name() != "payload.txt" {
		t.Fatalf("unexpected stat info: name=%q mode=%v size=%d", info.Name(), info.Mode(), info.Size())
	}
	if source.Refusal() != nil {
		t.Fatalf("valid stat recorded refusal: %v", source.Refusal())
	}
}

// spec: registry-symlink-containment/source-directory-alias-reads-retain-captured-root-authority
func TestSourceFSSubKeepsCapturedAuthorityAndOwnsItsLifetime(t *testing.T) {
	parent := t.TempDir()
	root, retained := filepath.Join(parent, "root"), filepath.Join(parent, "retained")
	if err := os.MkdirAll(filepath.Join(root, "bundle"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bundle", "payload.txt"), []byte("captured child"), 0o640); err != nil {
		t.Fatal(err)
	}
	source, err := OpenSourceFS(root)
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	t.Cleanup(func() {
		if !closed {
			_ = source.Close()
		}
	})
	if err := os.Rename(root, retained); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "bundle"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bundle", "payload.txt"), []byte("replacement child"), 0o644); err != nil {
		t.Fatal(err)
	}
	child, err := source.Sub("bundle")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Close() })
	closed = true
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := child.ReadFile("payload.txt")
	if err != nil || string(data) != "captured child" || !child.WasRead("payload.txt") {
		t.Fatalf("child reopened named root or borrowed closed parent: %q %v", data, err)
	}
	if child.Refusal() != nil {
		t.Fatalf("valid captured child recorded refusal: %v", child.Refusal())
	}
}

// spec: registry-symlink-containment/source-directory-alias-refusals-retain-payload-shape-checks
func TestSourceFSStatRefusals(t *testing.T) {
	for _, shape := range []string{"escaping", "dangling", "hardlink"} {
		t.Run(shape, func(t *testing.T) {
			if shape != "hardlink" {
				skipWhereLinksAreNotHonored(t)
			}
			root, outside := t.TempDir(), t.TempDir()
			foreign := filepath.Join(outside, "marker.json")
			if err := os.WriteFile(foreign, []byte("foreign metadata control"), 0o640); err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat(foreign)
			if err != nil {
				t.Fatal(err)
			}
			leaf, target, want := filepath.Join(root, "marker.json"), foreign, ErrUnsafePath
			if shape == "dangling" {
				target = "missing.json"
			}
			if shape == "hardlink" {
				want = ErrUnsafeFile
				err = os.Link(foreign, leaf)
			} else {
				err = os.Symlink(target, leaf)
			}
			if err != nil {
				t.Fatal(err)
			}
			source, err := OpenSourceFS(root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = source.Close() })
			if info, err := fs.Stat(source, "marker.json"); info != nil || !errors.Is(err, want) {
				t.Errorf("metadata probe lost refusal identity: %v %v", info, err)
			}
			if !errors.Is(source.Refusal(), want) {
				t.Errorf("metadata probe did not latch refusal: %v", source.Refusal())
			}
			if data, err := os.ReadFile(foreign); err != nil || string(data) != "foreign metadata control" {
				t.Fatalf("metadata probe changed external bytes: %q %v", data, err)
			}
			if after, err := os.Stat(foreign); err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) {
				t.Fatalf("metadata probe changed external metadata: %v", err)
			}
		})
	}
}
