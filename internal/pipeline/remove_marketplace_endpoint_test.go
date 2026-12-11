package pipeline

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type marketplaceEndpointFixture struct {
	repo, source, home, path, lockPath string
	fake                               *layerMarketplaceServer
	digest                             string
}

func newMarketplaceEndpointFixture(t *testing.T, localHealthy bool) marketplaceEndpointFixture {
	t.Helper()
	f := marketplaceEndpointFixture{home: isolateConsumerPipeline(t), repo: t.TempDir(), source: t.TempDir()}
	t.Chdir(f.repo)
	writeSkill(t, f.source, "keep", "Keep selected", nil)
	if localHealthy {
		writeSkill(t, f.source, "team", "Local team", nil)
	}
	f.fake = newLayerMarketplaceServer(t)
	registry := f.fake.addRegistry(t, "source")
	f.fake.addSkill(t, registry, "team")
	f.path = config.ProjectConfigPath(f.repo)
	f.lockPath = filepath.Join(f.repo, ".agents", "lock.yaml")
	writeFile(t, f.path, fmt.Sprintf("apiVersion: agent-marketplace/v4\nharnesses: [factory]\nsources:\n  local: {directory: %q, source_harness: factory}\nresources:\n  local: [skill/team, skill/keep]\n", f.source))
	f.digest = f.includeMarketplacePin(t, f.path, config.RepoCommitted)
	return f
}

func (f marketplaceEndpointFixture) includeMarketplacePin(t *testing.T, path string, source config.Source) string {
	t.Helper()
	pins := layerPreparePins(t, f.fake, "skill", "team")
	if _, err := MutateMarketplaceLayer(context.Background(), f.repo, f.repo, path, source, func(m *MarketplaceLayerMutation) error {
		return m.IncludePins(config.MarketplaceEntry{URL: f.fake.URL, InstanceID: f.fake.instanceID}, pins)
	}, nil); err != nil {
		t.Fatal(err)
	}
	return pins[0].Digest
}

func (f marketplaceEndpointFixture) read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func marketplaceTeamPinned(t *testing.T, path string) bool {
	t.Helper()
	cfg, err := config.LoadRootConfigFromPath(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range cfg.Marketplaces {
		if slices.ContainsFunc(entry.Resources, func(pin config.MarketplaceResourcePin) bool { return pin.Kind == "skill" && pin.Name == "team" }) {
			return true
		}
	}
	return false
}

// spec: resource-removal/refuse-ambiguous-or-unsupported-marketplace-endpoint-removal
func TestRemoveMarketplaceEndpointRefusals(t *testing.T) {
	for _, tc := range []struct {
		name, resource, ref, path string
		kind, alias               bool
		code                      error
	}{
		{name: "path", resource: "team", path: "source-id", code: ErrMarketplaceRemoveUnsupportedQualifier},
		{name: "ref", resource: "team", ref: "main", code: ErrMarketplaceRemoveUnsupportedQualifier},
		{name: "missing", resource: "absent", code: ErrMarketplaceRemoveNotSelected},
		{name: "kind", resource: "team", kind: true, code: ErrMarketplaceRemoveNotSelected},
		{name: "registry-alias", resource: "team", alias: true, code: ErrMarketplaceRemoveAmbiguousSource},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newMarketplaceEndpointFixture(t, false)
			if tc.alias {
				body := strings.Replace(string(f.read(t, f.path)), "sources:\n", fmt.Sprintf("sources:\n  alias: {git: %q, ref: main}\n", f.fake.URL), 1)
				writeFile(t, f.path, body)
			}
			configBefore, lockBefore := f.read(t, f.path), f.read(t, f.lockPath)
			opts := RemoveOptions{RepoRoot: f.repo, ResourceName: tc.resource, Scope: ScopeRepo, FromURL: f.fake.URL, FromRef: tc.ref, FromPath: tc.path}
			if tc.kind {
				opts.Kind, opts.HasKind = ir.KindCommand, true
			}
			_, err := Remove(context.Background(), opts)
			if !errors.Is(err, tc.code) || !strings.HasPrefix(err.Error(), tc.code.Error()+": ") {
				t.Fatalf("expected %v refusal, got %v", tc.code, err)
			}
			if !bytes.Equal(f.read(t, f.path), configBefore) || !bytes.Equal(f.read(t, f.lockPath), lockBefore) {
				t.Fatal("refusal changed configuration or acquisition lock")
			}
			if !marketplaceTeamPinned(t, f.path) {
				t.Fatal("non-vacuity: fixture lost its Marketplace pin")
			}
		})
	}
}
