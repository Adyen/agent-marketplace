package fsblob_test

import (
	"context"
	"errors"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/fsblob"
	"os"
	"path/filepath"
	"testing"
)

// spec: marketplace-api/blob-addresses-cannot-escape-storage
func TestBlobRejectsUnsafeAddresses(t *testing.T) {
	ctx := context.Background()
	parent := t.TempDir()
	root := filepath.Join(parent, "blobs")
	bs := fsblob.New(root)
	if err := bs.Put(ctx, "sha256:control", []byte("valid blob")); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(parent, "sentinel")
	if err := os.WriteFile(outside, []byte("preserve me"), 0o600); err != nil {
		t.Fatal(err)
	}
	operations := map[string]func(store.ArchiveDigest) error{
		"get":       func(d store.ArchiveDigest) error { _, err := bs.Get(ctx, d); return err },
		"bounded":   func(d store.ArchiveDigest) error { _, err := bs.GetBounded(ctx, d, 1024); return err },
		"put":       func(d store.ArchiveDigest) error { return bs.Put(ctx, d, []byte("overwrite")) },
		"immutable": func(d store.ArchiveDigest) error { return bs.PutImmutable(ctx, d, []byte("overwrite")) },
		"exists":    func(d store.ArchiveDigest) error { _, err := bs.Exists(ctx, d); return err },
		"delete":    func(d store.ArchiveDigest) error { return bs.Delete(ctx, d) },
	}
	for _, digest := range []store.ArchiveDigest{"", ".", "..", "../sentinel", "..sentinel", "aa/../../sentinel", "/sentinel", `aa\sentinel`} {
		for name, operation := range operations {
			t.Run(name+"/"+string(digest), func(t *testing.T) {
				if err := operation(digest); !errors.Is(err, store.ErrTopology) {
					t.Fatalf("unsafe address error = %v, want ErrTopology", err)
				}
				if data, err := os.ReadFile(outside); err != nil || string(data) != "preserve me" {
					t.Fatalf("outside file changed: %q, %v", data, err)
				}
			})
		}
	}
	if data, err := bs.Get(ctx, "sha256:control"); err != nil || string(data) != "valid blob" {
		t.Fatalf("valid blob changed: %q, %v", data, err)
	}
}
