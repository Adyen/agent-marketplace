package artifact

import (
	"bytes"
	"context"
	"fmt"

	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/analyze"

	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
)

// BuildResult is the unified output of building a resource or collection artifact.
type BuildResult struct {
	Artifact   hccartifact.CanonicalArtifact
	RawArchive []byte
	// PlaceholderArchive hashes to ArchiveDigest and lets verifiers check the
	// archive without re-encoding it. It is nil for collections.
	PlaceholderArchive []byte
	// ManifestPayload and ManifestDigest are populated for virtual collection
	// builds. The standalone manifest is the collection revision identity; the
	// tar archive remains available for the registry-revision artifact.
	ManifestPayload []byte
	ManifestDigest  string
	ContentDigest   string
	ArchiveDigest   string
	RevisionDigest  string
	Findings        []analyze.Finding
	Capabilities    []string
	Name            string
	Kind            string
	License         string
	// Description is the author-written one-line summary, normalized and
	// bounded by store.BoundDescription. It is populated for rejected results
	// too: a rejected resource stays listed for transparency and still needs a
	// description to be identifiable.
	Description  string
	Rejected     bool
	RejectReason string
}

// BuildResourceArtifact analyzes a resource, extracts capabilities, and produces a
// canonical tar.gz artifact. Analyzer findings and policy decisions are returned
// alongside, but are not embedded in or allowed to suppress the intrinsic archive.
func BuildResourceArtifact(ctx context.Context, r ir.Resource, files analyze.FileSet, archiveSupport map[string]hccartifact.SupportFile, opts analyze.Options) (BuildResult, error) {
	if r == nil {
		return BuildResult{}, fmt.Errorf("nil resource")
	}

	caps := ExtractCapabilities(r)
	description := ExtractDescription(r)

	base, err := hccartifact.FromIR(r)
	if err != nil {
		return BuildResult{}, fmt.Errorf("from IR: %w", err)
	}
	if len(archiveSupport) > 0 {
		base.Support = archiveSupport
	}

	report, err := analyze.NewEngine().Analyze(ctx, r, files, opts)
	if err != nil {
		return BuildResult{}, fmt.Errorf("analyze: %w", err)
	}

	// Only properties derived from the resource belong in the canonical archive.
	// Analyzer output, policy decisions, and registry occurrence metadata are stored
	// separately by Marketplace so re-analysis cannot change resource identity.
	base.Manifest.Capabilities = caps

	return buildArchive(r, base, report, description, opts)
}

func BuildPluginArtifact(ctx context.Context, plugin *ir.Plugin, payload PluginPayload, files analyze.FileSet, opts analyze.Options) (BuildResult, error) {
	base, err := payload.Artifact(files)
	if err != nil {
		return BuildResult{}, err
	}
	report, err := analyze.NewEngine().AnalyzePlugin(ctx, plugin, files, opts)
	if err != nil {
		return BuildResult{}, err
	}
	return buildArchive(plugin, base, report, ExtractDescription(plugin), opts)
}

func buildArchive(r ir.Resource, base hccartifact.CanonicalArtifact, report analyze.Report, description string, opts analyze.Options) (BuildResult, error) {
	raw, placeholder, digest, err := hccartifact.EncodeArchives(base)
	if err != nil {
		return BuildResult{}, fmt.Errorf("encode artifact: %w", err)
	}

	// Decode the raw archive to obtain an artifact whose rawArchive field is
	// populated, so downstream ValidateArchive/VerifyArchiveDigest calls work.
	artifact, _, err := hccartifact.Decode(bytes.NewReader(raw))
	if err != nil {
		return BuildResult{}, fmt.Errorf("decode artifact: %w", err)
	}

	revisionDigest, err := buildRevisionDigest(r, base.Manifest.ContentDigest, digest, opts)
	if err != nil {
		return BuildResult{}, fmt.Errorf("revision digest: %w", err)
	}

	rejectReason := ""
	if report.Rejected {
		rejectReason = "policy rejected one or more findings"
	}
	return BuildResult{
		Artifact:           artifact,
		Name:               artifact.Manifest.Name,
		Kind:               artifact.Manifest.Kind,
		License:            opts.Registry.License,
		Description:        description,
		RawArchive:         raw,
		PlaceholderArchive: placeholder,
		ContentDigest:      base.Manifest.ContentDigest,
		ArchiveDigest:      digest,
		RevisionDigest:     revisionDigest,
		Findings:           report.Findings,
		Capabilities:       base.Manifest.Capabilities,
		Rejected:           report.Rejected,
		RejectReason:       rejectReason,
	}, nil
}

// BuildCollectionManifest builds a standalone collection manifest and keeps an
// in-memory canonical envelope for metadata consumers. It never produces a tar
// archive. If memberResults is provided, a registry revision manifest is also
// produced and its digest is returned in BuildResult.RevisionDigest.
func BuildCollectionManifest(ctx context.Context, c *ir.Collection, memberResults []BuildResult, opts analyze.Options) (BuildResult, error) {
	if c == nil {
		return BuildResult{}, fmt.Errorf("nil collection")
	}

	engine := analyze.NewEngine()
	report, err := engine.Analyze(ctx, c, nil, opts)
	if err != nil {
		return BuildResult{}, fmt.Errorf("analyze collection: %w", err)
	}

	caps := ExtractCapabilities(c)
	description := ExtractDescription(c)

	manifest, err := hccartifact.CollectionFromIR(c)
	if err != nil {
		return BuildResult{}, fmt.Errorf("collection from IR: %w", err)
	}
	if manifest.SupportedSchemas == nil {
		manifest.SupportedSchemas = []string{hccartifact.CollectionSchemaV1}
	}
	seenMemberRevisions := make(map[string]string, len(memberResults))
	findings := append([]analyze.Finding(nil), report.Findings...)
	rejected := report.Rejected
	for _, member := range memberResults {
		if member.Rejected {
			rejected = true
			findings = append(findings, member.Findings...)
		}
		kind := member.Kind
		if kind == "" {
			kind = memberKind(member)
		}
		key := kind + "/" + member.Name
		if previous, exists := seenMemberRevisions[key]; exists && previous != member.ContentDigest {
			return BuildResult{}, fmt.Errorf("collection contains conflicting revisions of %s/%q", kind, member.Name)
		}
		seenMemberRevisions[key] = member.ContentDigest
	}
	if len(memberResults) > 0 {
		manifest = resolveCollectionManifestMembers(manifest, memberResults, opts)
	}
	if err := hccartifact.ValidateCollectionManifest(manifest); err != nil {
		return BuildResult{}, fmt.Errorf("validate collection manifest: %w", err)
	}

	payload, manifestDigest, err := hccartifact.EncodeCollectionManifest(manifest)
	if err != nil {
		return BuildResult{}, fmt.Errorf("encode collection manifest: %w", err)
	}

	// Keep an in-memory canonical envelope for callers that need collection
	// metadata, but deliberately do not encode it as a tar archive. A collection
	// resource revision is identified by the standalone manifest digest, not by
	// an archive digest.
	artifact := hccartifact.CanonicalArtifact{
		Manifest: hccartifact.CanonicalManifest{
			SchemaVersion:    hccartifact.CanonicalArtifactSchemaV1,
			ArtifactVersion:  hccartifact.CanonicalArtifactSchemaV1,
			Kind:             "collection",
			Name:             c.Name(),
			ContentDigest:    manifestDigest,
			Capabilities:     caps,
			SupportedSchemas: []string{hccartifact.CanonicalArtifactSchemaV1},
		},
		Payload: payload,
	}

	revisionDigest := ""
	if len(memberResults) > 0 {
		revManifest := RegistryRevisionManifest{
			SchemaVersion: RegistryRevisionSchemaV1,
			Generator:     RegistryRevisionGeneratorV1,
		}
		for _, mr := range memberResults {
			kind := mr.Kind
			if kind == "" {
				kind = memberKind(mr)
			}
			name := mr.Name
			if name == "" && mr.Artifact.Manifest.Name != "" {
				name = mr.Artifact.Manifest.Name
			}
			revManifest.Resources = append(revManifest.Resources, RevisionResource{
				Kind:          kind,
				Name:          name,
				ContentDigest: mr.ContentDigest,
				ArchiveDigest: mr.ArchiveDigest,
			})
		}
		_, digest, err := EncodeRegistryRevisionManifest(revManifest)
		if err != nil {
			return BuildResult{}, fmt.Errorf("encode revision manifest: %w", err)
		}
		revisionDigest = digest
	}

	rejectReason := ""
	if rejected {
		rejectReason = "policy rejected the collection or one of its members"
	}
	return BuildResult{
		Artifact:        artifact,
		Name:            c.Name(),
		Kind:            "collection",
		License:         opts.Registry.License,
		Description:     description,
		ManifestPayload: payload,
		ManifestDigest:  manifestDigest,
		ContentDigest:   manifestDigest,
		RevisionDigest:  revisionDigest,
		Findings:        findings,
		Capabilities:    caps,
		Rejected:        rejected,
		RejectReason:    rejectReason,
	}, nil
}

func buildRevisionDigest(r ir.Resource, contentDigest, archiveDigest string, _ analyze.Options) (string, error) {
	if r == nil {
		return "", nil
	}
	rev := RegistryRevisionManifest{
		SchemaVersion: RegistryRevisionSchemaV1,
		Generator:     RegistryRevisionGeneratorV1,
		Resources: []RevisionResource{{
			Kind:          r.Kind().String(),
			Name:          r.Name(),
			ContentDigest: contentDigest,
			ArchiveDigest: archiveDigest,
		}},
	}
	_, digest, err := EncodeRegistryRevisionManifest(rev)
	if err != nil {
		return "", err
	}
	return digest, nil
}

func resolveCollectionManifestMembers(manifest hccartifact.CollectionManifest, memberResults []BuildResult, opts analyze.Options) hccartifact.CollectionManifest {
	if len(memberResults) == 0 {
		return manifest
	}
	byKey := make(map[string]BuildResult, len(memberResults))
	for _, mr := range memberResults {
		kind := mr.Kind
		if kind == "" {
			kind = memberKind(mr)
		}
		key := kind + "/" + mr.Name
		if previous, ok := byKey[key]; ok && previous.ContentDigest != mr.ContentDigest {
			continue
		}
		byKey[key] = mr
	}

	resolved := make([]hccartifact.CollectionMemberEntry, 0, len(manifest.Members))
	for i := range manifest.Members {
		m := manifest.Members[i]
		key := m.Kind + "/" + m.Name
		if mr, ok := byKey[key]; ok {
			m.RegistryID = opts.Registry.ID
			m.Revision = mr.ContentDigest
		}
		resolved = append(resolved, m)
	}
	for _, mr := range memberResults {
		kind := mr.Kind
		if kind == "" {
			kind = memberKind(mr)
		}
		if kind != "collection" {
			continue
		}
		key := kind + "/" + mr.Name
		found := false
		for _, member := range resolved {
			if member.Kind+"/"+member.Name == key {
				found = true
				break
			}
		}
		if !found {
			resolved = append(resolved, hccartifact.CollectionMemberEntry{Kind: kind, Name: mr.Name, RegistryID: opts.Registry.ID, Revision: mr.ContentDigest})
		}
	}
	manifest.Members = resolved

	leaves := make([]hccartifact.CollectionMemberEntry, 0, len(memberResults))
	seen := make(map[string]int)
	for _, mr := range memberResults {
		kind := mr.Kind
		if kind == "" {
			kind = memberKind(mr)
		}
		if kind == "collection" {
			continue
		}
		key := kind + "/" + mr.Name + "/" + opts.Registry.ID
		leaf := hccartifact.CollectionMemberEntry{Kind: kind, Name: mr.Name, RegistryID: opts.Registry.ID, Revision: mr.ContentDigest, InclusionPaths: [][]string{{manifest.Name}}}
		if index, ok := seen[key]; ok {
			if leaves[index].Revision == leaf.Revision {
				leaves[index].InclusionPaths = append(leaves[index].InclusionPaths, leaf.InclusionPaths...)
			}
			continue
		}
		seen[key] = len(leaves)
		leaves = append(leaves, leaf)
	}
	manifest.Leaves = leaves
	return manifest
}

func memberKind(mr BuildResult) string {
	if mr.Artifact.Manifest.Kind != "" {
		return mr.Artifact.Manifest.Kind
	}
	for _, c := range mr.Capabilities {
		if c == "skill" || c == "command" || c == "subagent" || c == "hook" || c == "mcp" || c == "collection" {
			return c
		}
	}
	return "resource"
}
