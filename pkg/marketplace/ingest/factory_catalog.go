package ingest

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	hccartifact "github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/plugindecode"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/analyze"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/artifact"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/config"
)

const factoryCatalogFormat = "factory-marketplace"
const factoryCatalogPath = ".factory-plugin/marketplace.json"
const factoryManifestPath = ".factory-plugin/plugin.json"

type factoryPackage struct {
	catalog.Entry
	source artifact.PluginSource
}

func factoryCatalogEntries(ctx context.Context, rootDir, registryRoot, origin, commit string, markBoundary func(string), warn func(string, string)) (packages []factoryPackage, err error) {
	src, err := fsboundary.OpenSourceFS(rootDir)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, src.Close()) }()
	err = fs.WalkDir(src, ".", func(loc string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules":
				return fs.SkipDir
			}
			return nil
		}
		if loc != factoryCatalogPath && !strings.HasSuffix(loc, "/"+factoryCatalogPath) {
			return nil
		}
		if !d.Type().IsRegular() {
			warn(loc, "catalog manifest must be a regular file")
			return nil
		}
		catalogRel := path.Dir(path.Dir(loc))
		catalogBody, _, err := src.ReadFileWithIdentity(loc, 1<<20)
		if err != nil {
			if errors.Is(err, fsboundary.ErrTooLarge) {
				warn(loc, "catalog manifest exceeds the size limit")
				return nil
			}
			return err
		}
		catalogRoot := path.Join(registryRoot, catalogRel)
		digest := hccartifact.ContentDigest(catalogBody)
		decoded, err := readFactoryCatalog(src, catalogRel)
		if err != nil {
			if authoringPluginError(err) {
				warn(loc, "catalog manifest is invalid")
				return nil
			}
			return err
		}
		for _, candidate := range decoded.Entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			entry, err := factoryCatalogEntry(src, rootDir, catalogRel, candidate, markBoundary)
			if err != nil {
				if authoringPluginError(err) {
					warn(loc, fmt.Sprintf("package %q cannot be published: %s", candidate.Name, pluginDiagnosticCode(err)))
					continue
				}
				return err
			}
			packages = append(packages, factoryPackage{Entry: entry, source: artifact.PluginSource{
				Format: entry.Resource.(*ir.Plugin).Format, Origin: origin, Commit: commit,
				CatalogRoot: catalogRoot, CatalogDigest: digest, EntryDigest: candidate.DefinitionDigest,
				PackagePath: path.Join(catalogRoot, candidate.Source.Path),
			}})
		}
		return nil
	})
	return packages, err
}

func readFactoryCatalog(src *fsboundary.SourceFS, catalogRel string) (decoded *plugindecode.Catalog, err error) {
	catalogFS, err := src.Sub(catalogRel)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, catalogFS.Close()) }()
	root, err := catalogFS.NativeRoot()
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	decoded, _, err = plugindecode.DecodeCatalogRoot(root, factoryCatalogFormat)
	return decoded, err
}

func factoryCatalogEntry(src *fsboundary.SourceFS, rootDir, catalogRel string, entry plugindecode.CatalogEntry, markBoundary func(string)) (result catalog.Entry, err error) {
	rel := path.Join(catalogRel, entry.Source.Path)
	if entry.Source.Kind != "path" || !fs.ValidPath(entry.Source.Path) || !fs.ValidPath(rel) {
		return catalog.Entry{}, invalidPluginEntry(diag.CodePluginCatalogSourceUnsupported)
	}
	root := filepath.Join(rootDir, filepath.FromSlash(rel))
	markBoundary(root)
	if !entry.Installable {
		return catalog.Entry{}, invalidPluginEntry(string(entry.Diagnostic.Code))
	}
	packageFS, err := src.Sub(rel)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fsboundary.ErrUnsafePath) {
			return catalog.Entry{}, invalidPluginEntry(diag.CodePluginPackagePathEscape)
		}
		return catalog.Entry{}, err
	}
	defer func() { err = errors.Join(err, packageFS.Close()) }()
	nativeRoot, err := packageFS.NativeRoot()
	if err != nil {
		return catalog.Entry{}, err
	}
	defer func() { err = errors.Join(err, nativeRoot.Close()) }()
	plugin, _, err := plugindecode.DecodeEntryRoot(nativeRoot, factoryCatalogFormat, entry)
	if err != nil {
		return catalog.Entry{}, err
	}
	if plugin.Name() != entry.Name || plugin.HasDependencies() || len(plugin.Invalid) > 0 {
		return catalog.Entry{}, invalidPluginEntry(diag.CodePluginFormatManifestInvalid)
	}
	if err := packageFS.VerifyRoot(); err != nil {
		return catalog.Entry{}, err
	}
	source := filepath.Join(root, filepath.FromSlash(factoryManifestPath))
	if _, err := packageFS.Stat(factoryManifestPath); errors.Is(err, fs.ErrNotExist) {
		source = filepath.Join(rootDir, filepath.FromSlash(path.Join(catalogRel, factoryCatalogPath)))
	} else if err != nil {
		return catalog.Entry{}, err
	}
	return catalog.Entry{
		Kind: ir.KindPlugin, Name: entry.Name, Resource: plugin, Path: source, PackageRoot: root,
		Plugin: &catalog.PluginEntry{Strict: entry.Strict, Overlay: entry.Overlay},
	}, nil
}

func invalidPluginEntry(code string) error {
	return diag.NewCodedError(code, diag.SourceRef{}, errors.New("invalid Factory catalog entry"))
}

func authoringPluginError(err error) bool {
	var sysErr *os.PathError
	if errors.As(err, &sysErr) {
		return errors.Is(err, fs.ErrNotExist)
	}
	switch pluginDiagnosticCode(err) {
	case diag.CodePluginFormatManifestInvalid, diag.CodePluginFormatVersionUnsupported, diag.CodePluginPackageOversized,
		diag.CodePluginPackageCaseCollision, diag.CodePluginPackagePathEscape, diag.CodePluginPackageSymlinkCycle,
		diag.CodePluginPackageSpecialFile, diag.CodePluginCatalogManifestConflict, diag.CodePluginCatalogSourceUnsupported,
		diag.CodePluginCatalogDuplicateEntry, diag.CodePluginMemberInvalid, diag.CodeJSONDuplicateKey, diag.CodeJSONMalformed:
		return true
	}
	return false
}

func pluginDiagnosticCode(err error) string {
	if coded, ok := diag.AsCodedError(err); ok {
		return coded.Code
	}
	if errors.Is(err, fs.ErrNotExist) {
		return diag.CodePluginFormatManifestInvalid
	}
	return ""
}

func factoryPackageFiles(ctx context.Context, registryDir, packageRoot string, plugin *ir.Plugin, limits config.Limits) (files analyze.FileSet, err error) {
	registry, err := fsboundary.OpenSourceFS(registryDir)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, registry.Close()) }()
	relative, err := filepath.Rel(registryDir, packageRoot)
	if err != nil {
		return nil, err
	}
	src, err := registry.Sub(filepath.ToSlash(relative))
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, src.Close()) }()
	if len(plugin.Files) > limits.FileCount {
		return nil, fmt.Errorf("%w: too many package files", fsboundary.ErrTooLarge)
	}
	files = make(analyze.FileSet, len(plugin.Files))
	remaining := limits.RepositoryBytes
	for _, file := range plugin.Files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		body, _, err := src.ReadFileWithIdentity(file.Path, min(limits.FileBytes, remaining))
		if err != nil {
			return nil, err
		}
		files[file.Path] = body
		remaining -= int64(len(body))
	}
	return files, src.VerifyRoot()
}
