// placefixturegen emits the verified adapter profile, assessed scoped
// revision, and placeholder archive the TUI QA Marketplace stub serves for
// the adapter discovery/toggle journey. Output is a single JSON document.
package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/inspection"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"gopkg.in/yaml.v3"
)

const profileYAML = `apiVersion: agent-marketplace.io/adapter/v1
id: herdr-app
label: Herdr App
platforms: [macos, linux]
roots:
  user:
    default:
      macos: {base: home, path: herdr-app}
      linux: {base: home, path: herdr-app}
    allowed_bases: [home]
kinds:
  mod: {deliver: place, into: [mods/]}
`

var finding = store.Finding{
	Code: "tui-qa.adapter-warning", Severity: "medium", Policy: "warn",
	Message: "Fixture adapter resource runs on load",
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

func main() {
	if len(os.Args) == 3 && os.Args[1] == "--config" {
		data, err := os.ReadFile(os.Args[2])
		if err != nil {
			fail(err)
		}
		var cfg struct {
			Targets   []string `yaml:"targets" json:"targets"`
			Resources map[string]struct {
				Include []any    `yaml:"include" json:"include"`
				Exclude []string `yaml:"exclude" json:"exclude"`
			} `yaml:"resources" json:"resources"`
		}
		if err := yaml.Unmarshal(data, &cfg); err != nil {
			fail(err)
		}
		if err := json.NewEncoder(os.Stdout).Encode(cfg); err != nil {
			fail(err)
		}
		return
	}
	if len(os.Args) != 5 {
		fmt.Fprintln(os.Stderr, "expected marketplace URL, instance ID, registry ID, registry slug")
		os.Exit(1)
	}
	marketplaceURL, instanceID, registryID, registrySlug := os.Args[1], os.Args[2], os.Args[3], os.Args[4]
	escape := url.QueryEscape
	profileBytes := []byte(profileYAML)
	identity := targetprofile.Identity{
		TargetID: "herdr-app",
		SourceID: fmt.Sprintf("marketplace:%s#%s/%s/%s",
			escape(marketplaceURL), escape(instanceID), escape(registryID), escape("adapters/herdr-app.yaml")),
		RevisionDigest: sha(profileYAML),
	}
	if _, err := targetprofile.Parse(profileBytes, identity); err != nil {
		fail(err)
	}
	profileCoordinate := store.ResourceCoordinate{
		Marketplace: store.MarketplaceID(instanceID), Registry: store.RegistryID(registryID),
		Kind: "adapter", Name: "herdr-app",
	}
	profileProjection, err := inspection.BuildTargetProfile(profileCoordinate, identity, profileBytes,
		1, targetprofile.MaxProfileBytes, targetprofile.MaxProfileBytes)
	if err != nil {
		fail(err)
	}
	profileRevision := revisionDoc(profileCoordinate, identity.RevisionDigest, "", string(profileProjection.Payload), "allow", nil, nil)

	files := []targetprofile.PackageFile{{
		SourcePath: "payload/main.js", DestinationPath: "mods/toggle-grid/main.js",
		Mode: 0o644, Bytes: []byte("export const toggleGrid = true\n"),
	}}
	artifact, err := hccartifact.NewPlaceArtifact("herdr-app/mod", "toggle-grid", identity, files)
	if err != nil {
		fail(err)
	}
	_, placeholder, archiveDigest, err := hccartifact.EncodeArchives(artifact)
	if err != nil {
		fail(err)
	}
	packageCoordinate := store.ResourceCoordinate{
		Marketplace: store.MarketplaceID(instanceID), Registry: store.RegistryID(registryID),
		Kind: "herdr-app/mod", Name: "toggle-grid",
	}
	packageProjection, err := inspection.Build(packageCoordinate, string(artifact.Manifest.ContentDigest),
		artifact.Payload, nil, 1, int64(len(artifact.Payload)), int64(len(artifact.Payload)))
	if err != nil {
		fail(err)
	}
	packageRevision := revisionDoc(packageCoordinate, string(artifact.Manifest.ContentDigest), archiveDigest,
		string(packageProjection.Payload), "warn",
		artifact.Manifest.HostPackageIdentity, []store.Finding{finding})

	out := map[string]any{
		"registry_slug":          registrySlug,
		"registry_id":            registryID,
		"adapter_kind":           "herdr-app/mod",
		"adapter_name":           "toggle-grid",
		"profile_name":           "herdr-app",
		"profile_revision":       identity.RevisionDigest,
		"profile_yaml":           profileYAML,
		"profile_manifest":       string(profileProjection.Payload),
		"profile_revision_doc":   profileRevision,
		"package_revision":       string(artifact.Manifest.ContentDigest),
		"package_revision_doc":   packageRevision,
		"package_archive_digest": archiveDigest,
		"package_archive_b64":    base64.StdEncoding.EncodeToString(placeholder),
	}
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		fail(err)
	}
}

func revisionDoc(c store.ResourceCoordinate, contentDigest, archiveDigest, manifestBytes string,
	decision store.AssessmentDecision, binding *targetprofile.Binding, findings []store.Finding) map[string]any {
	manifest := []byte(manifestBytes)
	assessment, err := store.FinalizeResourceAssessment(store.ResourceAssessment{
		Coordinate: c, ContentDigest: store.RevisionDigest(contentDigest),
		AnalyzerVersion: "tui-qa/v1", PolicyDigest: store.PolicyDigest(sha("policy")),
		Decision:                 decision,
		Findings:                 findings,
		InspectionManifestDigest: store.RevisionDigest(shaBytes(manifest)),
		AssessedAt:               time.Unix(1, 0).UTC(), HostPackageIdentity: binding,
	})
	if err != nil {
		fail(err)
	}
	revision := store.AssessedResourceRevision{
		ResourceRevision: store.ResourceRevision{
			Coordinate: c, ContentDigest: store.RevisionDigest(contentDigest),
			ArchiveDigest: store.ArchiveDigest(archiveDigest), Requires: "[]",
		},
		Assessment: assessment,
		Occurrence: store.ResourceOccurrence{
			Coordinate: c, ContentDigest: store.RevisionDigest(contentDigest),
			Commit: strings.Repeat("e", 40), ManifestDigest: store.RevisionDigest(sha("manifest")),
		},
	}
	payload, err := json.Marshal(struct {
		store.AssessedResourceRevision
		CurrentAvailability struct {
			Availability string `json:"availability"`
		} `json:"current_availability"`
		Requires *[]store.ResourceRequirement `json:"requires,omitempty"`
	}{
		AssessedResourceRevision: revision,
		CurrentAvailability: struct {
			Availability string `json:"availability"`
		}{Availability: "available"},
		Requires: &[]store.ResourceRequirement{},
	})
	if err != nil {
		fail(err)
	}
	return map[string]any{"json": string(payload)}
}

func sha(value string) string { return shaBytes([]byte(value)) }

func shaBytes(value []byte) string {
	sum := sha256.Sum256(value)
	return "sha256:" + hex.EncodeToString(sum[:])
}
