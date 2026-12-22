package store

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestValidateInspectionManifestSupportPathsByKind(t *testing.T) {
	primaryByKind := map[string]struct {
		path      string
		mediaType string
		body      []byte
	}{
		"plugin": {path: "PLUGIN.json", mediaType: "application/json", body: []byte(`{"members":[]}`)},
		"skill":  {path: "SKILL.md", mediaType: "text/markdown", body: []byte("# Skill\n")},
	}
	shadowPaths := []string{
		"support/.mcp.json",
		"support/SKILL.md",
		"support/COMMAND.md",
		"support/AGENT.md",
		"support/HOOK.md",
		"support/COLLECTION.json",
	}

	buildManifest := func(t *testing.T, kind, supportPath string) ([]byte, ResourceRevision, map[ArchiveDigest][]byte) {
		t.Helper()
		primary := primaryByKind[kind]
		primaryDigest := contentDigest(primary.body)
		supportBody := []byte(`{"mcpServers":{}}`)
		supportDigest := contentDigest(supportBody)
		supportClass := "text"
		supportMedia := "text/plain"
		if kind == "plugin" {
			supportClass = "metadata"
			supportMedia = "application/octet-stream"
		}
		rev := ResourceRevision{
			Coordinate:    ResourceCoordinate{Marketplace: "adyen", Registry: "awesome-ai", Kind: kind, Name: "fin-ops-oncall"},
			ContentDigest: RevisionDigest("sha256:" + strings.Repeat("a", 64)),
		}
		manifest := inspectionPublicationManifest{
			SchemaVersion:  "v1",
			Coordinate:     rev.Coordinate,
			RevisionDigest: string(rev.ContentDigest),
			PrimaryPath:    primary.path,
			Files: []inspectionPublicationFile{
				{Path: primary.path, ContentDigest: primaryDigest, MediaType: primary.mediaType, Size: int64(len(primary.body)), InspectionClass: "text"},
				{Path: supportPath, ContentDigest: supportDigest, MediaType: supportMedia, Size: int64(len(supportBody)), InspectionClass: supportClass},
			},
		}
		payload, err := json.Marshal(manifest)
		if err != nil {
			t.Fatal(err)
		}
		blobs := map[ArchiveDigest][]byte{
			ArchiveDigest(primaryDigest): primary.body,
			ArchiveDigest(supportDigest): supportBody,
		}
		return payload, rev, blobs
	}

	for _, supportPath := range shadowPaths {
		t.Run("plugin accepts "+supportPath, func(t *testing.T) {
			payload, rev, blobs := buildManifest(t, "plugin", supportPath)
			if err := validateInspectionManifestBytes(payload, rev, blobs); err != nil {
				t.Fatalf("plugin manifest with %q rejected: %v", supportPath, err)
			}
		})
		t.Run("skill rejects "+supportPath, func(t *testing.T) {
			payload, rev, blobs := buildManifest(t, "skill", supportPath)
			if err := validateInspectionManifestBytes(payload, rev, blobs); err == nil {
				t.Fatalf("skill manifest with %q unexpectedly accepted", supportPath)
			}
		})
	}

	for _, badPath := range []string{"support/", "support/../.mcp.json", `support\.mcp.json`, ".mcp.json"} {
		t.Run("plugin rejects "+badPath, func(t *testing.T) {
			payload, rev, blobs := buildManifest(t, "plugin", badPath)
			if err := validateInspectionManifestBytes(payload, rev, blobs); err == nil {
				t.Fatalf("plugin manifest with invalid path %q unexpectedly accepted", badPath)
			}
		})
	}
}
