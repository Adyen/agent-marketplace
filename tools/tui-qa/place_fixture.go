package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"gopkg.in/yaml.v3"
)

type cachedPlaceRevision struct {
	store.AssessedResourceRevision
	IndexedRequires json.RawMessage `json:"requires,omitempty"`
	ManualSetup     []string        `json:"manual_setup,omitempty"`
}

type packageFixture struct {
	kind, name, destination, body string
	setup                         []string
	requires                      []string
	outcome                       string
}

func main() {
	if err := seed(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func seed() error {
	if len(os.Args) != 10 {
		return fmt.Errorf("expected fixture root, home, state root, target root, cache root, and Marketplace identity")
	}
	fixtureRoot, home, stateRoot, targetRoot, cacheRoot := os.Args[1], os.Args[2], os.Args[3], os.Args[4], os.Args[5]
	marketplaceURL, marketplaceID, registryID, registryName := os.Args[6], os.Args[7], os.Args[8], os.Args[9]
	home, err := filepath.EvalSymlinks(home)
	if err != nil {
		return err
	}
	stateRoot, err = filepath.EvalSymlinks(stateRoot)
	if err != nil {
		return err
	}
	xdgConfig, err := filepath.EvalSymlinks(os.Getenv("XDG_CONFIG_HOME"))
	if err != nil {
		return err
	}
	bin := filepath.Join(fixtureRoot, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		return err
	}
	executable := filepath.Join(bin, "herdr-app")
	if err := os.WriteFile(executable, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		return err
	}
	_ = os.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	profileBytes, identity, err := targetprofile.BuiltinProfile("herdr-app")
	if err != nil {
		return err
	}
	profile, err := targetprofile.Parse(profileBytes, identity)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(targetRoot, 0o700); err != nil {
		return err
	}
	targetRoot, err = filepath.EvalSymlinks(targetRoot)
	if err != nil {
		return err
	}
	platform := runtime.GOOS
	if platform == "darwin" {
		platform = "macos"
	}
	environment := targetprofile.ApprovalEnvironment{
		Platform: platform, Home: home, XDGConfig: xdgConfig,
		CanonicalStateRoot: stateRoot, Override: &targetRoot,
	}
	binding, err := targetprofile.ResolveApprovalBinding(profile, identity, environment)
	if err != nil {
		return err
	}
	if err := targetprofile.RecordApproval(binding); err != nil {
		return err
	}
	pendingProfile := []byte(`apiVersion: agent-marketplace.io/adapter/v1
id: pending-app
label: Pending App
platforms: [macos, linux]
roots:
  user:
    default:
      macos: {base: home, path: pending-app}
      linux: {base: home, path: pending-app}
    allowed_bases: [home]
kinds:
  mod: {deliver: place, into: [mods/]}
`)
	pendingIdentity := targetprofile.Identity{
		TargetID: "pending-app",
		SourceID: fmt.Sprintf("marketplace:%s#%s/%s/%s",
			url.QueryEscape(marketplaceURL), url.QueryEscape(marketplaceID),
			url.QueryEscape(registryID), url.QueryEscape("adapters/pending-app.yaml")),
		RevisionDigest: hash(string(pendingProfile)),
	}
	if _, err := targetprofile.Parse(pendingProfile, pendingIdentity); err != nil {
		return err
	}
	pendingRoot := filepath.Join(home, "pending-app")
	if err := os.MkdirAll(pendingRoot, 0o700); err != nil {
		return err
	}
	if err := writeTargetProfileCache(cacheRoot, marketplaceURL, marketplaceID, registryID, pendingIdentity, pendingProfile); err != nil {
		return err
	}

	reviewSource := filepath.Join(fixtureRoot, "review-source")
	if err := os.MkdirAll(filepath.Join(reviewSource, "adapters"), 0o700); err != nil {
		return err
	}
	brokenProfile := []byte(strings.ReplaceAll(
		strings.ReplaceAll(string(pendingProfile), "pending-app", "broken-app"),
		"Pending App", "Broken App",
	))
	reviewSourceRoot, err := filepath.EvalSymlinks(reviewSource)
	if err != nil {
		return err
	}
	brokenSourceID, err := targetprofile.DirectoryProfileSourceID(reviewSourceRoot)
	if err != nil {
		return err
	}
	brokenIdentity := targetprofile.Identity{
		TargetID: "broken-app", SourceID: brokenSourceID,
		RevisionDigest: hash(string(brokenProfile)),
	}
	brokenProfileParsed, err := targetprofile.Parse(brokenProfile, brokenIdentity)
	if err != nil {
		return err
	}
	brokenRoot := filepath.Join(home, "broken-app")
	if err := os.MkdirAll(brokenRoot, 0o700); err != nil {
		return err
	}
	brokenEnvironment := environment
	brokenEnvironment.Override = nil
	brokenBinding, err := targetprofile.ResolveApprovalBinding(brokenProfileParsed, brokenIdentity, brokenEnvironment)
	if err != nil {
		return err
	}
	if err := targetprofile.RecordApproval(brokenBinding); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(reviewSource, "adapters", "broken-app.yaml"), brokenProfile, 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(reviewSource, "adapters", "herdr-app.yaml"), profileBytes, 0o600); err != nil {
		return err
	}
	reviewPackageRoot := filepath.Join(reviewSource, "resources", "herdr-app", "shortcuts", "review-shortcuts")
	if err := os.MkdirAll(filepath.Join(reviewPackageRoot, "payload"), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(reviewPackageRoot, "agent-marketplace.yaml"), []byte(
		`{adapter_id: herdr-app, kind: herdr-app/shortcuts, name: review-shortcuts, fragments: [{aggregate: keys, source_path: keys.json}]}`,
	), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(reviewPackageRoot, "payload", "keys.json"), []byte(
		`{"global":{"review-shortcut":{"key":"alt+s"}}}`,
	), 0o644); err != nil {
		return err
	}
	reviewReloadPackageRoot := filepath.Join(reviewSource, "resources", "herdr-app", "mod", "review-reload")
	if err := os.MkdirAll(filepath.Join(reviewReloadPackageRoot, "payload"), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(reviewReloadPackageRoot, "agent-marketplace.yaml"), []byte(
		`{adapter_id: herdr-app, kind: herdr-app/mod, name: review-reload, files: [{source_path: main.js, destination_path: mods/review-reload/main.js}]}`,
	), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(reviewReloadPackageRoot, "payload", "main.js"), []byte(
		"export const review = true\n",
	), 0o644); err != nil {
		return err
	}
	if err := writePlaceFile(targetRoot, "mods/review-reload/main.js", []byte("unmanaged reload marker\n")); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(targetRoot, "keys.json"), []byte(
		`{"global":{"user":{"key":"alt+u"}}}`,
	), 0o600); err != nil {
		return err
	}

	packages := []packageFixture{
		{"herdr-app/mod", "pane-switcher", "mods/pane-switcher/main.js", "export const pane = true\n", []string{"Enable pane-switcher in Herdr settings."}, nil, "pass"},
		{"herdr-app/layout", "workspace-bundle", "layouts/workspace-bundle/layout.json", "{\"layout\":\"workspace\"}\n", nil, []string{"herdr-app/mod/link-opener"}, ""},
		{"herdr-app/theme", "midnight-theme", "themes/midnight-theme/theme.css", ":root { color-scheme: dark; }\n", nil, nil, ""},
		{"herdr-app/mod", "queue-board", "mods/queue-board/main.js", "export const queue = true\n", nil, nil, ""},
		{"herdr-app/mod", "helper-preview", "mods/helper-preview/main.js", "export const helperPreview = true\n", nil, nil, "fail"},
		{"pending-app/mod", "pending-helper", "mods/pending-helper/main.js", "export const pendingHelper = true\n", nil, nil, ""},
	}
	resources := []lockfile.MarketplaceResourceLock{{
		RegistryName: registryName, RegistryID: registryID, Kind: "adapter", Name: identity.TargetID,
		Revision: identity.RevisionDigest, ContentDigest: lockfile.Digest(identity.RevisionDigest),
		ProfileIdentity: &identity, Acquisition: lockfile.MarketplaceAcquisitionMirror,
	}}
	resources = append(resources, lockfile.MarketplaceResourceLock{
		RegistryName: registryName, RegistryID: registryID, Kind: "adapter", Name: pendingIdentity.TargetID,
		Revision: pendingIdentity.RevisionDigest, ContentDigest: lockfile.Digest(pendingIdentity.RevisionDigest),
		ProfileIdentity: &pendingIdentity, Acquisition: lockfile.MarketplaceAcquisitionMirror,
	})
	var installed []ownership.PlacePackage
	cache := marketplace.NewCache(cacheRoot)
	stubDir := filepath.Join(fixtureRoot, "marketplace-stub-place")
	stubRevisions := map[string]string{}
	stubArchives := map[string]string{}
	for i, pkg := range packages {
		files := []targetprofile.PackageFile{{
			SourcePath: "payload/" + filepath.Base(pkg.destination), DestinationPath: pkg.destination,
			Mode: 0o644, Bytes: []byte(pkg.body),
		}}
		packageIdentity := identity
		if pkg.kind == "pending-app/mod" {
			packageIdentity = pendingIdentity
		}
		artifact, err := hccartifact.NewPlaceArtifactWithMetadata(pkg.kind, pkg.name, packageIdentity, files, pkg.setup)
		if err != nil {
			return err
		}
		_, placeholder, archiveDigest, err := hccartifact.EncodeArchives(artifact)
		if err != nil {
			return err
		}
		coordinate := store.ResourceCoordinate{
			Marketplace: store.MarketplaceID(marketplaceID), Registry: store.RegistryID(registryID),
			Kind: pkg.kind, Name: pkg.name,
		}
		assessment, err := store.FinalizeResourceAssessment(store.ResourceAssessment{
			Coordinate: coordinate, ContentDigest: store.RevisionDigest(artifact.Manifest.ContentDigest),
			AnalyzerVersion: "tui-qa/v1", PolicyDigest: store.PolicyDigest(hash("policy")),
			Decision:                 store.AssessmentDecisionAllow,
			InspectionManifestDigest: store.RevisionDigest(hash("inspection")),
			AssessedAt:               time.Unix(1, 0).UTC(), HostPackageIdentity: artifact.Manifest.HostPackageIdentity,
		})
		if err != nil {
			return err
		}
		revision := store.AssessedResourceRevision{
			ResourceRevision: store.ResourceRevision{
				Coordinate: coordinate, ContentDigest: store.RevisionDigest(artifact.Manifest.ContentDigest),
				ArchiveDigest: store.ArchiveDigest(archiveDigest), Requires: "[]",
			},
			Assessment: assessment,
			Occurrence: store.ResourceOccurrence{
				Coordinate: coordinate, ContentDigest: store.RevisionDigest(artifact.Manifest.ContentDigest),
				Commit: strings.Repeat("e", 40), ManifestDigest: store.RevisionDigest(hash("registry-manifest")),
			},
		}
		lock := lockfile.MarketplaceResourceLock{
			RegistryName: registryName, RegistryID: registryID, Kind: pkg.kind, Name: pkg.name,
			Revision: string(revision.ContentDigest), ContentDigest: lockfile.Digest(revision.ContentDigest),
			ArchiveDigest:       lockfile.Digest(revision.ArchiveDigest),
			AssessmentDigest:    lockfile.Digest(assessment.AssessmentDigest),
			HostPackageIdentity: artifact.Manifest.HostPackageIdentity,
			Acquisition:         lockfile.MarketplaceAcquisitionMirror,
		}
		resources = append(resources, lock)
		encoded, err := json.Marshal(cachedPlaceRevision{
			AssessedResourceRevision: revision, IndexedRequires: json.RawMessage(revision.Requires),
			ManualSetup: pkg.setup,
		})
		if err != nil {
			return err
		}
		key := strings.Join([]string{
			marketplaceURL, marketplaceID, registryID, pkg.kind, pkg.name,
			lock.Revision, string(lock.ArchiveDigest), string(lock.AssessmentDigest),
		}, "\x00")
		metadataDigest := sha256.Sum256([]byte(key))
		metadataPath := filepath.Join(cacheRoot, "place-metadata", hex.EncodeToString(metadataDigest[:])+".json")
		if err := os.MkdirAll(filepath.Dir(metadataPath), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(metadataPath, encoded, 0o600); err != nil {
			return err
		}
		if packageIdentity == pendingIdentity {
			continue
		}
		archivePath := cache.PlaceholderArchivePath(archiveDigest)
		if err := os.MkdirAll(filepath.Dir(archivePath), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(archivePath, placeholder, 0o600); err != nil {
			return err
		}
		// Serve the same verified revision and placeholder archive from the
		// Marketplace stub so refresh-mode place sync reaches the planner
		// without a real Marketplace.
		revisionJSON, err := json.Marshal(revision)
		if err != nil {
			return err
		}
		var revisionDoc map[string]json.RawMessage
		if err := json.Unmarshal(revisionJSON, &revisionDoc); err != nil {
			return err
		}
		revisionDoc["current_availability"] = json.RawMessage(`{"availability":"available"}`)
		revisionDoc["requires"] = json.RawMessage(revision.Requires)
		revisionPayload, err := json.Marshal(revisionDoc)
		if err != nil {
			return err
		}
		revisionFile := fmt.Sprintf("rev-%d.json", i)
		if err := os.MkdirAll(stubDir, 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(stubDir, revisionFile), revisionPayload, 0o600); err != nil {
			return err
		}
		archiveFile := fmt.Sprintf("arch-%d.bin", i)
		if err := os.WriteFile(filepath.Join(stubDir, archiveFile), placeholder, 0o600); err != nil {
			return err
		}
		stubRevisions["/api/v1/resources/"+registryID+"/"+pkg.kind+"/"+pkg.name+"/revisions/"+lock.Revision] = revisionFile
		stubArchives[strings.TrimPrefix(string(archiveDigest), "sha256:")] = archiveFile
		if i == 3 {
			collisionPath := filepath.Join(targetRoot, filepath.FromSlash(pkg.destination))
			if err := os.MkdirAll(filepath.Dir(collisionPath), 0o700); err != nil {
				return err
			}
			if err := os.WriteFile(collisionPath, []byte("unmanaged queue-board file\n"), 0o600); err != nil {
				return err
			}
			continue
		}
		binding := *artifact.Manifest.HostPackageIdentity
		generation := hash("generation/" + pkg.name)
		packageID := hash(strings.Join([]string{
			"agent-marketplace/place-package/v1", marketplaceURL, marketplaceID,
			registryID, pkg.kind, pkg.name,
		}, "\x00"))
		file := ownership.PlaceFile{Path: pkg.destination, Digest: ownership.Digest([]byte(pkg.body)), Mode: 0o644}
		ownerPkg := ownership.PlacePackage{
			ID: strings.TrimPrefix(packageID, "sha256:"), Kind: pkg.kind, Name: pkg.name,
			Binding: binding, GenerationKey: strings.TrimPrefix(generation, "sha256:"),
			Files: []ownership.PlaceFile{file}, DeclaredRequires: pkg.requires, ManualSetup: pkg.setup,
		}
		if pkg.outcome != "" {
			ownerPkg.Verification = &ownership.PlaceVerification{
				Binding: binding, GenerationKey: ownerPkg.GenerationKey, Check: "initial-load",
				Scope: "eager-package-load", HostVersion: "1.2.3", HostVersionStatus: "verified",
				Outcome: pkg.outcome, EvidenceSource: "initial-load",
			}
		}
		installed = append(installed, ownerPkg)
		if err := writePlaceFile(targetRoot, pkg.destination, []byte(pkg.body)); err != nil {
			return err
		}
	}
	stubIndex, err := json.Marshal(map[string]map[string]string{"revisions": stubRevisions, "archives": stubArchives})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stubDir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stubDir, "index.json"), stubIndex, 0o600); err != nil {
		return err
	}
	doc, err := lockfile.Normalize(lockfile.Document{
		APIVersion: lockfile.APIVersionV2, Scope: lockfile.ScopeUser,
		Marketplaces: []lockfile.MarketplaceLock{{
			URL: marketplaceURL, InstanceID: marketplaceID,
			RegistryBindings: []lockfile.MarketplaceRegistryBinding{{Name: registryName, RegistryID: registryID}},
			Resources:        resources,
		}},
	})
	if err != nil {
		return err
	}
	configPath := filepath.Join(home, ".agents", "config.yaml")
	configData := []byte(fmt.Sprintf(`apiVersion: agent-marketplace/v4
targets: [factory, herdr-app, pending-app]
sources:
  m:
    marketplace: %s
resources:
  m:
    include:
      - %s/adapter/herdr-app
      - %s/adapter/pending-app
      - %s/herdr-app.mod/pane-switcher
      - %s/herdr-app.layout/workspace-bundle
      - %s/herdr-app.theme/midnight-theme
      - %s/herdr-app.mod/queue-board
      - %s/herdr-app.mod/helper-preview
      - %s/pending-app.mod/pending-helper
`, marketplaceURL, registryName, registryName, registryName, registryName, registryName, registryName, registryName, registryName))
	if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(configPath, configData, 0o600); err != nil {
		return err
	}
	lockData, err := yaml.Marshal(doc)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(home, ".agents", "lock.yaml"), lockData, 0o600); err != nil {
		return err
	}
	owner, err := ownership.Open(targetRoot, ownership.WithStateRoot(stateRoot))
	if err != nil {
		return err
	}
	snapshot, err := owner.SnapshotState()
	if err != nil {
		return err
	}
	projection := ownership.PlaceProjection{
		Packages: installed,
	}
	desired, err := owner.PreparePlace(snapshot, projection)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(desired.Path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(desired.Path, desired.Bytes, desired.Mode)
}

func writePlaceFile(root, relative string, bytes []byte) error {
	file := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	return os.WriteFile(file, bytes, 0o644)
}

func writeTargetProfileCache(cacheRoot, endpoint, instanceID, registryID string, identity targetprofile.Identity, raw []byte) error {
	key := strings.Join([]string{
		endpoint, instanceID, registryID, identity.TargetID, identity.SourceID, identity.RevisionDigest,
	}, "\x00")
	sum := sha256.Sum256([]byte(key))
	path := filepath.Join(cacheRoot, "target-profiles", hex.EncodeToString(sum[:])+".yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}

func hash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return "sha256:" + hex.EncodeToString(sum[:])
}
