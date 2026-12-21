package marketplace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/artifact"
)

func TestPluginRestagingPreservesOpenPackage(t *testing.T) {
	const manifest = ".factory-plugin/plugin.json"
	body := []byte(`{"name":"example","version":"1.0.0"}`)
	payload := artifact.PluginPayload{
		Name: "example", Strict: true, Source: artifact.PluginSource{Format: "factory-plugin"},
		PluginInventory: artifact.PluginInventory{Version: "1.0.0"},
		Files:           []ir.PluginFile{{Path: manifest, Digest: strings.TrimPrefix(hccartifact.ContentDigest(body), "sha256:")}},
	}
	ca, err := payload.Artifact(map[string][]byte{manifest: body})
	if err != nil {
		t.Fatal(err)
	}
	cache := NewCache(t.TempDir())
	_, dir, err := stageVerifiedPlugin(cache, ca)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := stageVerifiedPlugin(cache, ca); err != nil {
		_ = reader.Close()
		t.Fatal(err)
	}
	got, err := reader.ReadFile(manifest)
	_ = reader.Close()
	if err != nil || string(got) != string(body) {
		t.Fatalf("open package after second sync: %q, %v", got, err)
	}
	path := filepath.Join(dir, manifest)
	if err := os.WriteFile(path, []byte(`{"name":"example","version":"1.0.0","description":"changed"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := stageVerifiedPlugin(cache, ca); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != string(body) {
		t.Fatalf("modified package not restored: %q, %v", got, err)
	}
}
