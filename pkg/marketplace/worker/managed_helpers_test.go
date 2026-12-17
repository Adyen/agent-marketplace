package worker

import (
	"context"
	"fmt"
	"os/exec"
	"testing"
	"time"

	"github.com/Adyen/agent-marketplace/pkg/marketplace/acquire"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/admin"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/config"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

func managedFixture(t testing.TB) (Deps, admin.Service) {
	t.Helper()
	return adoptTestRegistry(t, createTestConfig(t, "unused"))
}

func adoptTestRegistry(t testing.TB, cfg config.Config) (Deps, admin.Service) {
	t.Helper()
	meta, blobs := openTestStores(t)
	t.Cleanup(func() { _ = meta.Close() })
	cfg.Management = config.Management{Mode: "database", AllowedOrigins: []string{"https://git.example"}}
	cfg.Policy.LicenseUndeclared = "reject"
	cfg.Registries[0].Origin = "https://git.example/repository"
	svc := admin.Service{Metadata: meta, Deployment: cfg.Management}
	_, err := svc.Adopt(context.Background(), cfg, admin.AdoptionRequest{Actor: store.ManagedActor{Issuer: "test", Subject: "admin"}, Reason: "adopt", RequestID: "request", IdempotencyKey: "adopt"})
	if err != nil {
		t.Fatal(err)
	}
	return Deps{Config: cfg, MetadataStore: meta, BlobStore: blobs}, svc
}

func fakeClone(repo, commit string, err error) managedCloneFunc {
	return func(context.Context, string, string, acquire.Credentials, acquire.Limits, time.Duration, ...string) (*acquire.Result, error) {
		if err != nil {
			return nil, err
		}
		return &acquire.Result{Dir: repo, Commit: commit}, nil
	}
}

func testCommit(repoDir string) (string, error) {
	cmd := exec.Command("git", "rev-parse", "HEAD")
	cmd.Dir = repoDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("rev-parse: %w: %s", err, out)
	}
	return string(out[:40]), nil
}
