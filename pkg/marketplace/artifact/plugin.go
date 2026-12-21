package artifact

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/jsonc"
)

type PluginMember struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type PluginInventory struct {
	Version string         `json:"version,omitempty"`
	Members []PluginMember `json:"members"`
}

type PluginPayload struct {
	Name string `json:"name"`
	PluginInventory
	Strict  bool            `json:"strict"`
	Overlay map[string]any  `json:"overlay,omitempty"`
	Files   []ir.PluginFile `json:"files"`
	Source  PluginSource    `json:"source"`
}

type PluginSource struct {
	Format        string `json:"format"`
	Origin        string `json:"origin"`
	Commit        string `json:"commit"`
	CatalogRoot   string `json:"catalog_root"`
	CatalogDigest string `json:"catalog_digest"`
	EntryDigest   string `json:"entry_digest"`
	PackagePath   string `json:"package_path"`
}

func NewPluginPayload(p *ir.Plugin, strict bool, overlay map[string]any) PluginPayload {
	members := make([]PluginMember, 0, len(p.Members))
	for _, member := range p.Members {
		if member.Resource != nil {
			members = append(members, PluginMember{Kind: member.Resource.Kind().String(), Name: member.Resource.Name()})
		}
	}
	slices.SortFunc(members, func(a, b PluginMember) int {
		if order := strings.Compare(a.Kind, b.Kind); order != 0 {
			return order
		}
		return strings.Compare(a.Name, b.Name)
	})
	return PluginPayload{
		Name: p.Name(), PluginInventory: PluginInventory{Version: p.Manifest.Version, Members: members},
		Strict: strict, Overlay: overlay, Files: p.Files,
	}
}

func (p PluginPayload) Artifact(files map[string][]byte) (hccartifact.CanonicalArtifact, error) {
	payload, err := json.Marshal(p)
	if err != nil {
		return hccartifact.CanonicalArtifact{}, err
	}
	assets := make(map[string][]byte, len(files))
	for path, body := range files {
		assets[pluginAssetKey(path)] = body
	}
	artifact := hccartifact.CanonicalArtifact{
		Manifest: hccartifact.CanonicalManifest{
			SchemaVersion: hccartifact.CanonicalArtifactSchemaV1, ArtifactVersion: hccartifact.CanonicalArtifactSchemaV1,
			Kind: "plugin", Name: p.Name, ContentDigest: hccartifact.ContentDigest(payload),
			Provenance:       hccartifact.CanonicalProvenance{Generator: "agent-marketplace canonical artifact v1"},
			SupportedSchemas: []string{hccartifact.CanonicalArtifactSchemaV1},
		},
		Payload: payload, Assets: assets,
	}
	return artifact, p.verifyFiles(artifact)
}

func VerifiedPluginPayload(artifact hccartifact.CanonicalArtifact) (PluginPayload, error) {
	var payload PluginPayload
	if err := jsonc.Unmarshal("plugin.json", artifact.Payload, &payload); err != nil {
		return payload, err
	}
	if artifact.Manifest.Kind != "plugin" || payload.Name != artifact.Manifest.Name {
		return payload, fmt.Errorf("plugin payload identity does not match archive manifest")
	}
	if payload.Source.Format != "factory-plugin" {
		return payload, fmt.Errorf("unsupported hosted plugin package format")
	}
	return payload, payload.verifyFiles(artifact)
}

func (p PluginPayload) verifyFiles(artifact hccartifact.CanonicalArtifact) error {
	if len(p.Files) != len(artifact.Assets) || len(artifact.Support) != 0 || len(artifact.Licenses) != 0 {
		return fmt.Errorf("plugin archive inventory does not match its assets")
	}
	seen := make(map[string]bool, len(p.Files))
	for _, file := range p.Files {
		body, present := artifact.Assets[pluginAssetKey(file.Path)]
		// Plugin assets have hashed keys, so a root SKILL.md cannot collide with a skill payload.
		if (file.Path != "SKILL.md" && hccartifact.ValidateSupportPath(file.Path) != nil) || seen[file.Path] || !present ||
			hccartifact.ContentDigest(body) != "sha256:"+file.Digest {
			return fmt.Errorf("plugin archive asset does not match its inventory")
		}
		seen[file.Path] = true
	}
	return nil
}

func PluginAsset(artifact hccartifact.CanonicalArtifact, path string) []byte {
	return artifact.Assets[pluginAssetKey(path)]
}

func pluginAssetKey(path string) string {
	return strings.TrimPrefix(hccartifact.ContentDigest([]byte(path)), "sha256:")
}
