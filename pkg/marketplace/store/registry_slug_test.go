package store_test

import (
	"context"
	"testing"

	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

func TestPutRegistryRefusesSlugHeldByAnotherRegistry(t *testing.T) {
	meta, _ := openStores(t)
	ctx := context.Background()
	if err := meta.PutRegistry(ctx, store.Registry{ID: "a", Slug: "shared", Ref: "main", Acquisition: store.AcquisitionIndexOnly, Listed: true}); err != nil {
		t.Fatal(err)
	}
	if err := meta.PutRegistry(ctx, store.Registry{ID: "b", Slug: "shared", Ref: "main", Acquisition: store.AcquisitionIndexOnly, Listed: true}); err == nil {
		t.Fatal("PutRegistry accepted a slug held by another registry")
	}
	existing, err := meta.GetRegistry(ctx, "a")
	if err != nil {
		t.Fatalf("registry holding the slug was lost: %v", err)
	}
	if existing.Slug != "shared" {
		t.Fatalf("registry slug = %q, want shared", existing.Slug)
	}
	if _, err := meta.GetRegistry(ctx, "b"); err == nil {
		t.Fatal("registry with the colliding slug was stored")
	}
}
