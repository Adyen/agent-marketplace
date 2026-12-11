package store_test

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/postgres"
	"os"
	"testing"
	"time"
)

func managedStore(t *testing.T) (store.MetadataStore, store.ManagedConfigurationStore) {
	t.Helper()
	var meta store.MetadataStore
	if dsn := os.Getenv("POSTGRES_DSN"); dsn != "" {
		pg := postgres.NewWithSchema(dsn, fmt.Sprintf("managed_%d", time.Now().UnixNano()))
		if err := pg.Open(context.Background()); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = pg.Close() })
		meta = pg
	} else {
		meta, _ = openStores(t)
	}
	if err := meta.PutMarketplace(context.Background(), store.Marketplace{ID: "managed-test", Name: "Managed", CanonicalURL: "https://marketplace.test"}); err != nil {
		t.Fatal(err)
	}
	managed, ok := meta.(store.ManagedConfigurationStore)
	if !ok {
		t.Fatal("metadata adapter does not implement transactional managed configuration")
	}
	return meta, managed
}

func managedRequest(parent int64, key string) store.ManagedChangeRequest {
	return store.ManagedChangeRequest{Change: store.ManagedChange{
		Marketplace: "managed-test", ParentRevision: parent,
		Actor:     store.ManagedActor{Issuer: "test-proxy", Subject: "operator"},
		Operation: "configuration.apply", Reason: "Update approved catalog settings",
		RequestID: "request-" + key, IdempotencyKey: key, RequestDigest: "digest-" + key,
		Snapshot: json.RawMessage(`{"version":1,"policy_revision":1,"registries":[],"license_policy":{"allowlist":["MIT"],"undeclared":"reject"}}`),
	}, Jobs: []store.Job{{ID: store.JobID("job-" + key), Kind: "managed-reconcile", Payload: []byte(`{}`), IdempotencyKey: "work-" + key}}}
}
