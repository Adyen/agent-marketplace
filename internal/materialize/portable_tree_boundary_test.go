package materialize

import (
	"bytes"
	"errors"
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"io"
	"os"
	"path/filepath"
	"testing"
)

type portableTreeBarrierWriter struct {
	io.Writer
	barrier func()
	after   []byte
}

func (w *portableTreeBarrierWriter) Write(data []byte) (int, error) {
	if w.after != nil {
		n, err := w.Writer.Write(data)
		if err == nil && n == len(data) && bytes.Equal(data, w.after) {
			w.fire()
		}
		return n, err
	}
	w.fire()
	return w.Writer.Write(data)
}

func (w *portableTreeBarrierWriter) fire() {
	if w.barrier != nil {
		barrier := w.barrier
		w.barrier = nil
		barrier()
	}
}

// spec: materialization/portable-tree-digest-refuses-replaced-directory-authority
func TestPortableTreeDigestRefusesDirectoryReplacement(t *testing.T) {
	parent, outside := t.TempDir(), t.TempDir()
	tree := filepath.Join(parent, "tree")
	if err := os.Mkdir(tree, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, "payload.md"), []byte("original inert body"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := portablePathDigest(tree); err != nil {
		t.Fatalf("valid tree digest control failed: %v", err)
	}
	foreign := filepath.Join(outside, "payload.md")
	if err := os.WriteFile(foreign, []byte("foreign inert body"), 0o640); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(foreign)
	if err != nil {
		t.Fatal(err)
	}
	var hashed bytes.Buffer
	writer := &portableTreeBarrierWriter{Writer: &hashed, barrier: func() {
		if err := os.Rename(tree, filepath.Join(parent, "retained-tree")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, tree); err != nil {
			t.Fatal(err)
		}
	}}
	err = writePortableDigestPath(writer, tree, "", gitPortableModes)
	if !errors.Is(err, fsboundary.ErrGenerationConflict) && !errors.Is(err, fsboundary.ErrUnsafePath) {
		t.Fatalf("replaced directory supplied ownership bytes: %q %v", hashed.Bytes(), err)
	}
	if bytes.Contains(hashed.Bytes(), []byte("foreign inert body")) {
		t.Fatalf("foreign bytes entered ownership hash: %q", hashed.Bytes())
	}
	if data, err := os.ReadFile(foreign); err != nil || string(data) != "foreign inert body" {
		t.Fatalf("tree digest changed foreign bytes: %q %v", data, err)
	}
	if after, err := os.Stat(foreign); err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) {
		t.Fatalf("tree digest changed foreign metadata: %v", err)
	}
}
