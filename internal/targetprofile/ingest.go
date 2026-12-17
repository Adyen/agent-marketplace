package targetprofile

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
	"gopkg.in/yaml.v3"
)

type IngestRule struct {
	Marker       string            `yaml:"marker" json:"marker"`
	Name         string            `yaml:"name" json:"name"`
	Into         string            `yaml:"into" json:"into"`
	Exclude      []string          `yaml:"exclude,omitempty" json:"exclude,omitempty"`
	ExcludeNames []string          `yaml:"exclude_names,omitempty" json:"exclude_names,omitempty"`
	Required     []string          `yaml:"required,omitempty" json:"required,omitempty"`
	Files        []ImportMapping   `yaml:"files,omitempty" json:"files,omitempty"`
	Display      []string          `yaml:"display,omitempty" json:"display,omitempty"`
	Fragment     map[string]string `yaml:"fragments,omitempty" json:"fragments,omitempty"`
	Metadata     string            `yaml:"metadata,omitempty" json:"metadata,omitempty"`
	OwnerUp      int               `yaml:"owner_up,omitempty" json:"owner_up,omitempty"`
}

// Match one basename at a time. The only wildcard is a single leading or trailing star.
func (rule IngestRule) skipsName(name string) bool {
	for _, pattern := range rule.ExcludeNames {
		if matched, _ := path.Match(pattern, name); matched {
			return true
		}
	}
	return false
}

func (rule IngestRule) excludes(file string) bool {
	for component := range strings.SplitSeq(file, "/") {
		if rule.skipsName(component) {
			return true
		}
	}
	return slices.ContainsFunc(rule.Exclude, func(excluded string) bool {
		return file == excluded || strings.HasPrefix(file, excluded+"/")
	})
}

func validateIngestRules(kindName string, kind Kind, aggregates map[string]Aggregate) error {
	seen := make(map[string]bool)
	for i, rule := range kind.Ingest {
		field := func(name string) error {
			return fmt.Errorf("%s: kinds.%s.ingest[%d].%s is invalid or conflicts with another declaration", profileInvalidCode, kindName, i, name)
		}
		parts := strings.Split(rule.Marker, "/")
		if kind.Deliver != "place" || len(parts) > 12 || seen[rule.Marker] {
			return field("marker")
		}
		for j, component := range parts {
			if component == "*" && j < len(parts)-1 {
				continue
			}
			if !literalIngestPath(component) {
				return field("marker")
			}
		}
		seen[rule.Marker] = true
		if rule.Name != "directory" && rule.Name != "manifest" || rule.Name == "directory" && len(parts) == 1 {
			return field("name")
		}
		prefix := strings.TrimSuffix(rule.Into, "/")
		if prefix == rule.Into || strings.Count(prefix, "{name}") != 1 ||
			!slices.Contains(strings.Split(prefix, "/"), "{name}") ||
			!literalIngestPath(strings.Replace(prefix, "{name}", "sample", 1)) {
			return field("into")
		}
		if rule.OwnerUp < 0 || rule.OwnerUp >= len(parts) || rule.OwnerUp > 0 && rule.Metadata == "" {
			return field("owner_up")
		}
		for _, group := range []struct {
			name  string
			paths []string
		}{{"exclude", rule.Exclude}, {"required", rule.Required}, {"display", rule.Display}} {
			used := make(map[string]bool)
			for _, value := range group.paths {
				if !literalIngestPath(value) || used[value] {
					return field(group.name)
				}
				used[value] = true
			}
		}
		names := make(map[string]bool)
		for _, pattern := range rule.ExcludeNames {
			literal := strings.TrimPrefix(pattern, "*")
			if literal == pattern {
				literal = strings.TrimSuffix(pattern, "*")
			}
			if names[pattern] || strings.Contains(pattern, "/") || (pattern != ".*" && !literalIngestPath(literal)) {
				return field("exclude_names")
			}
			names[pattern] = true
		}
		if slices.ContainsFunc(rule.Required, rule.excludes) {
			return field("required")
		}
		if slices.ContainsFunc(rule.Display, rule.excludes) {
			return field("display")
		}
		if rule.Metadata != "" && (!literalIngestPath(rule.Metadata) || strings.Contains(rule.Metadata, "/") || rule.excludes(rule.Metadata)) {
			return field("metadata")
		}
		for _, dir := range parts[:len(parts)-1] {
			if dir != "*" && rule.skipsName(dir) {
				return field("marker")
			}
		}
		if rule.excludes(parts[len(parts)-1]) || slices.Contains(rule.Display, parts[len(parts)-1]) || rule.Metadata == parts[len(parts)-1] {
			return field("marker")
		}
		files := make(map[string]bool)
		for name, value := range rule.Fragment {
			a, ok := aggregates[name]
			if !ok || !slices.Contains(kind.Aggregates, name) || !literalIngestPath(value) ||
				value != a.Fragment || files[value] || value == rule.Metadata ||
				value == parts[len(parts)-1] || slices.Contains(rule.Display, value) || rule.excludes(value) {
				return field("fragments")
			}
			files[value] = true
		}
		destinations := make(map[string]bool)
		for _, mapping := range rule.Files {
			if !literalIngestPath(mapping.SourcePath) || !literalIngestPath(mapping.DestinationPath) ||
				files[mapping.SourcePath] || destinations[mapping.DestinationPath] ||
				mapping.SourcePath == rule.Metadata || slices.Contains(rule.Display, mapping.SourcePath) ||
				rule.excludes(mapping.SourcePath) {
				return field("files")
			}
			files[mapping.SourcePath], destinations[mapping.DestinationPath] = true, true
		}
	}
	return nil
}

func literalIngestPath(value string) bool {
	if !validImportPath(value) || strings.ContainsAny(value, ":*?[]{}") || strings.TrimSpace(value) != value {
		return false
	}
	for segment := range strings.SplitSeq(value, "/") {
		if strings.EqualFold(segment, ".git") {
			return false
		}
	}
	return true
}

// NativeMatch identifies an authored marker, without admitting its package.
type NativeMatch struct {
	Kind, Name, SourcePath string
	rule                   IngestRule
	profile                Profile
	identity               Identity
	siblings               []string
}

const NativePackageFileLimit = 64

type NativePackage struct {
	Marker string
	LoadedPackage
}

type NativeOwnership map[[4]string]string

func LoadNativePackages(root *fsboundary.Dir, raw []byte, identity Identity, limits PackageLimits) ([]NativePackage, error) {
	return make(NativeOwnership).Load(root, ".", raw, identity, limits)
}

func (ownership NativeOwnership) Load(root *fsboundary.Dir, sourceRoot string, raw []byte, identity Identity, limits PackageLimits) ([]NativePackage, error) {
	matches, err := DiscoverNative(root, raw, identity, limits)
	if err != nil {
		return nil, err
	}
	out := make([]NativePackage, 0, len(matches))
	for _, match := range matches {
		pkg, err := match.Load(root, limits)
		if err != nil {
			return nil, err
		}
		marker := path.Join(sourceRoot, match.SourcePath)
		claim := func(file, container, entry string) error {
			key := [4]string{identity.TargetID, file, container, entry}
			if previous, exists := ownership[key]; exists {
				return nativePathError(marker, fmt.Errorf("conflicting ownership of %s %s %s also claimed at %s", file, container, entry, previous))
			}
			ownership[key] = marker
			return nil
		}
		for _, file := range pkg.Files {
			if file.Aggregate == "" {
				if err := claim(file.DestinationPath, "", ""); err != nil {
					return nil, err
				}
				continue
			}
			entries, err := DecodeAggregateFragment(pkg.Profile, pkg.Kind, file.Aggregate, file.Bytes)
			if err != nil {
				return nil, err
			}
			for _, item := range entries {
				if err := claim(file.DestinationPath, item.Container, item.Key); err != nil {
					return nil, err
				}
			}
		}
		out = append(out, NativePackage{Marker: marker, LoadedPackage: pkg})
	}
	return out, nil
}

func DiscoverNative(root *fsboundary.Dir, raw []byte, identity Identity, limits PackageLimits) ([]NativeMatch, error) {
	profile, err := Parse(raw, identity)
	if err != nil {
		return nil, err
	}
	native, err := root.NativeRoot()
	if err != nil {
		return nil, err
	}
	defer func() { _ = native.Close() }()
	var out []NativeMatch
	coordinates := make(map[[2]string]string)
	visits := 100_000
	for _, kind := range slices.Sorted(maps.Keys(profile.Kinds)) {
		for _, rule := range profile.Kinds[kind].Ingest {
			err := rule.matchNativeMarkers(native.FS(), ".", strings.Split(rule.Marker, "/"), &visits, func(marker string) error {
				name := path.Base(path.Dir(marker))
				if rule.Name == "manifest" {
					doc, err := readNativeMetadata(root, marker, limits)
					if err != nil {
						return err
					}
					name = doc.Name
				}
				if !nameutil.IsPlacePackageName(name) {
					return nativePathError(marker, errors.New("invalid or missing resource name"))
				}
				key := [2]string{kind, name}
				if prior, exists := coordinates[key]; exists {
					return nativePathError(marker, fmt.Errorf("duplicate resource %s/%s also declared at %s", kind, name, prior))
				}
				coordinates[key] = marker
				out = append(out, NativeMatch{
					Kind: profile.ID + "/" + kind, Name: name, SourcePath: marker,
					rule: rule, profile: profile, identity: identity,
				})
				return nil
			})
			if err != nil {
				return nil, err
			}
		}
	}
	slices.SortFunc(out, func(a, b NativeMatch) int { return strings.Compare(a.SourcePath, b.SourcePath) })
	// Under one parent, packages share an owner only at the same owner depth.
	type siblingGroup struct {
		kind, parent string
		ownerUp      int
	}
	groupOf := func(m NativeMatch) siblingGroup {
		return siblingGroup{m.Kind, path.Dir(path.Dir(m.SourcePath)), m.rule.OwnerUp}
	}
	groups := make(map[siblingGroup][]string)
	for _, m := range out {
		if m.rule.OwnerUp > 0 {
			key := groupOf(m)
			groups[key] = append(groups[key], m.Name)
		}
	}
	for i, m := range out {
		out[i].siblings = groups[groupOf(m)]
	}
	return out, nil
}

func (rule IngestRule) matchNativeMarkers(fsys fs.FS, parent string, parts []string, visits *int, match func(string) error) error {
	entries, err := fs.ReadDir(fsys, parent)
	if err != nil {
		return nativePathError(parent, err)
	}
	*visits -= len(entries)
	if *visits < 0 {
		return nativePathError(parent, errors.New("marker discovery entry limit exceeded"))
	}
	for _, entry := range entries {
		if strings.EqualFold(entry.Name(), ".git") || parts[0] != "*" && entry.Name() != parts[0] || rule.skipsName(entry.Name()) {
			continue
		}
		file := path.Join(parent, entry.Name())
		if entry.Type()&fs.ModeSymlink != 0 {
			return nativePathError(file, errors.New("symlink is not a native source member"))
		}
		if len(parts) == 1 {
			if !entry.Type().IsRegular() {
				return nativePathError(file, errors.New("native marker is not a regular file"))
			}
			if err := match(file); err != nil {
				return err
			}
		} else if entry.IsDir() {
			if err := rule.matchNativeMarkers(fsys, file, parts[1:], visits, match); err != nil {
				return err
			}
		}
	}
	return nil
}

type nativeMetadata struct {
	Name     string   `json:"name"`
	Requires []string `json:"requires"`
}

func readNativeMetadata(root *fsboundary.Dir, name string, limits PackageLimits) (nativeMetadata, error) {
	raw, _, err := root.ReadFile(name, limits.FileBytes)
	var doc nativeMetadata
	if err == nil {
		err = json.Unmarshal(raw, &doc)
	}
	if err != nil {
		return nativeMetadata{}, nativePathError(name, err)
	}
	return doc, nil
}

func nativePathError(source string, err error) error {
	return fmt.Errorf("marketplace.package.native: %s: %w", source, err)
}

func (m NativeMatch) Load(root *fsboundary.Dir, limits PackageLimits) (LoadedPackage, error) {
	manifest := importManifest{TargetID: m.identity.TargetID, Kind: m.Kind, Name: m.Name}
	sources := make(map[string]string)
	base := path.Dir(m.SourcePath)
	owner := base
	for range m.rule.OwnerUp {
		owner = path.Dir(owner)
	}
	attached := owner == base
	if m.rule.Metadata != "" {
		metaPath := path.Join(owner, m.rule.Metadata)
		meta, err := readNativeMetadata(root, metaPath, limits)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return LoadedPackage{}, err
		}
		if err == nil && (owner == base || meta.Name == m.Name) {
			attached = true
			for _, name := range meta.Requires {
				manifest.Metadata.Requires = append(manifest.Metadata.Requires, yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: m.Kind + ":" + name})
			}
		}
	}
	include := func(logical, actual string) error {
		if _, exists := sources[logical]; exists {
			return nativePathError(actual, fmt.Errorf("conflicting file ownership for %s", logical))
		}
		sources[logical] = actual
		if len(sources) > limits.FileCount {
			return nativePathError(m.SourcePath, fmt.Errorf("%s: native file count exceeds limit %d", packageLimitsExceededCode, limits.FileCount))
		}
		for aggregate, source := range m.rule.Fragment {
			if logical == source {
				manifest.Fragments = append(manifest.Fragments, ImportFragment{Aggregate: aggregate, SourcePath: source})
				return nil
			}
		}
		if slices.Contains(m.rule.Display, logical) || logical == m.rule.Metadata {
			manifest.DisplayFiles = append(manifest.DisplayFiles, logical)
		} else {
			mapping := ImportMapping{
				SourcePath: logical, DestinationPath: strings.Replace(m.rule.Into, "{name}", m.Name, 1) + logical,
			}
			for _, file := range m.rule.Files {
				if file.SourcePath == logical {
					mapping = file
					break
				}
			}
			manifest.Mappings = append(manifest.Mappings, mapping)
		}
		return nil
	}
	native, err := root.NativeRoot()
	if err != nil {
		return LoadedPackage{}, err
	}
	defer func() { _ = native.Close() }()
	fsys := native.FS()
	entries := 0
	err = fs.WalkDir(fsys, base, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		entries++
		if entries > 100_000 {
			return nativePathError(file, errors.New("package walk entry limit exceeded"))
		}
		if file == base {
			return nil
		}
		logical := strings.TrimPrefix(file, base+"/")
		if base == "." {
			logical = file
		}
		if strings.EqualFold(entry.Name(), ".git") || slices.Contains(m.rule.Exclude, logical) || m.rule.skipsName(entry.Name()) {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return nativePathError(file, errors.New("native package file must be regular (no symlinks)"))
		}
		return include(logical, file)
	})
	if err != nil {
		return LoadedPackage{}, err
	}
	if attached && owner != base {
		if len(m.siblings) > 1 && len(manifest.Metadata.Requires) == 0 {
			companions := slices.DeleteFunc(slices.Clone(m.siblings), func(name string) bool { return name == m.Name })
			manifest.Metadata.ManualSetup = append(manifest.Metadata.ManualSetup,
				"Check the source instructions for separately selectable companions: "+strings.Join(companions, ", ")+".")
		}
		// An owner may ship a separate support directory beside its package tree.
		// Discovery does not authorize copying it to a new destination.
		if support := path.Join(owner, m.Name); support != base {
			if info, err := native.Lstat(support); err == nil && info.IsDir() {
				manifest.Metadata.ManualSetup = append(manifest.Metadata.ManualSetup,
					fmt.Sprintf("The source includes a separate %s/ support directory. Review the owner's setup instructions; this directory is not installed automatically.", m.Name))
			} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return LoadedPackage{}, nativePathError(support, err)
			}
		}
		companions := append(slices.Clone(m.rule.Display), m.rule.Metadata)
		companions = append(companions, slices.Sorted(maps.Values(m.rule.Fragment))...)
		for _, logical := range companions {
			actual := path.Join(owner, logical)
			info, err := native.Lstat(actual)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil || !info.Mode().IsRegular() {
				return LoadedPackage{}, nativePathError(actual, errors.New("native companion must be a regular file"))
			}
			if local, exists := sources[logical]; exists && logical != m.rule.Metadata && slices.Contains(m.rule.Display, logical) {
				// Keep both display files. The local copy's source-relative path
				// distinguishes it without claiming another package mapping.
				manifest.DisplayFiles = append(manifest.DisplayFiles, local)
				sources[logical] = actual
				continue
			}
			if err := include(logical, actual); err != nil {
				return LoadedPackage{}, err
			}
		}
	}
	for _, required := range m.rule.Required {
		if _, ok := sources[required]; !ok {
			return LoadedPackage{}, nativePathError(path.Join(base, required), errors.New("required package file is missing"))
		}
	}
	for _, mapping := range m.rule.Files {
		if _, ok := sources[mapping.SourcePath]; !ok {
			return LoadedPackage{}, nativePathError(path.Join(base, mapping.SourcePath), errors.New("mapped package file is missing"))
		}
	}
	imported, err := importMappedPackage(m.profile, m.identity, manifest, limits, root, "", sources)
	if err != nil {
		return LoadedPackage{}, nativePathError(m.SourcePath, err)
	}
	return LoadedPackage{
		Binding: imported.Binding, Files: imported.Files, DisplayFiles: imported.DisplayFiles,
		Metadata: imported.Metadata, Profile: m.profile, TargetID: m.identity.TargetID, Kind: m.Kind, Name: m.Name,
	}, nil
}
