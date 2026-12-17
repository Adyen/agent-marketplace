package targetprofile

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
	"gopkg.in/yaml.v3"
)

const packageSidecarLimit int64 = 1 << 20

var (
	herdrPlaceholderPattern    = regexp.MustCompile(`@@[A-Z][A-Z0-9_]*@@`)
	herdrRelativeHelperPattern = regexp.MustCompile(`["']((?:\.\.?/)[^"' \r\n]+\.(?:py|js))["']`)
	herdrExternalScriptPattern = regexp.MustCompile(`(?:^|[\s"'=:(,])((?:\.\.?/)?(?:scripts|bin)/[^"'\s,}\])]+\.(?:py|sh))`)
)

const (
	packageInvalidCode            = "marketplace.package.invalid"
	packageNameInvalidCode        = "marketplace.package.name-invalid"
	packageSidecarInvalidCode     = "marketplace.package.sidecar-invalid"
	packageAuthorityForbiddenCode = "marketplace.package.authority-forbidden"
	packageLimitsExceededCode     = "marketplace.package.limits-exceeded"
	packageDestinationInvalidCode = "marketplace.package.destination-invalid"
	packagePayloadInvalidCode     = "marketplace.package.payload-invalid"
	packageModeInvalidCode        = "marketplace.package.file-mode-invalid"
	packageClaimMismatchCode      = "marketplace.package.claim-mismatch"
)

// PackageLimits bounds package file counts and bytes read.
type PackageLimits struct {
	FileCount             int
	FileBytes, TotalBytes int64
}

// PackageMetadata contains descriptive package setup metadata.
type PackageMetadata struct {
	Requires    []yaml.Node `yaml:"requires"`
	ManualSetup []string    `yaml:"manual_setup"`
}

// LoadedPackage contains a package verified against an exact profile identity.
type LoadedPackage struct {
	Binding        Binding
	Files          []PackageFile
	DisplayFiles   []string
	Metadata       PackageMetadata
	RegistrationID string
	Profile        Profile
	TargetID       string
	Kind           string
	Name           string
}

type packageSidecar struct {
	TargetID      string               `yaml:"adapter_id"`
	Kind          string               `yaml:"kind"`
	Name          string               `yaml:"name"`
	Files         []packageFileMapping `yaml:"files"`
	Fragments     []ImportFragment     `yaml:"fragments"`
	DisplayFiles  []string             `yaml:"display_files"`
	ContentDigest *string              `yaml:"content_digest"`
	MappingDigest *string              `yaml:"mapping_digest"`
	Metadata      PackageMetadata      `yaml:"metadata"`
	Provenance    map[string]yaml.Node `yaml:"provenance"`
}

type packageFileMapping struct {
	SourcePath      string `yaml:"source_path"`
	DestinationPath string `yaml:"destination_path"`
}

// EncodePackageSidecar emits the curated YAML representation of an imported package.
func EncodePackageSidecar(pkg ImportedPackage) ([]byte, error) {
	if err := validatePackageDisplayFiles(pkg.DisplayFiles); err != nil {
		return nil, err
	}
	metadata := pkg.Metadata
	if metadata.Requires == nil {
		metadata.Requires = []yaml.Node{}
	}
	if metadata.ManualSetup == nil {
		metadata.ManualSetup = []string{}
	}
	sidecar := packageSidecar{
		TargetID: pkg.TargetID, Kind: pkg.Kind, Name: pkg.Name,
		Files:         make([]packageFileMapping, 0, len(pkg.Files)),
		Fragments:     make([]ImportFragment, 0, len(pkg.Files)),
		DisplayFiles:  append([]string{}, pkg.DisplayFiles...),
		ContentDigest: &pkg.Binding.PackageContentDigest,
		MappingDigest: &pkg.Binding.DeliveryMappingDigest,
		Metadata:      metadata,
		Provenance:    map[string]yaml.Node{},
	}
	for _, file := range pkg.Files {
		if file.Aggregate != "" {
			sidecar.Fragments = append(sidecar.Fragments, ImportFragment{
				Aggregate: file.Aggregate, SourcePath: file.SourcePath,
			})
			continue
		}
		sidecar.Files = append(sidecar.Files, packageFileMapping{
			SourcePath: file.SourcePath, DestinationPath: file.DestinationPath,
		})
	}
	raw, err := yaml.Marshal(sidecar)
	if err != nil {
		return nil, fmt.Errorf("%s: encode sidecar: %w", packageSidecarInvalidCode, err)
	}
	if int64(len(raw)) > packageSidecarLimit {
		return nil, fmt.Errorf("%s: encoded sidecar exceeds byte limit", packageLimitsExceededCode)
	}
	if _, err := decodePackageSidecar(raw); err != nil {
		return nil, err
	}
	return raw, nil
}

type fragmentPayloadError struct {
	source string
	err    error
}

func (e *fragmentPayloadError) Error() string { return e.err.Error() }

func (e *fragmentPayloadError) Unwrap() error { return e.err }

// LoadPackage reads one exact-profile scoped package without writing or executing it.
func LoadPackage(registry *fsboundary.Dir, kind, name string, profileBytes []byte, profileIdentity Identity, limits PackageLimits) (LoadedPackage, error) {
	if registry == nil || limits.FileCount <= 0 || limits.FileBytes <= 0 || limits.TotalBytes <= 0 {
		return LoadedPackage{}, fmt.Errorf("%s: registry and positive limits are required", packageInvalidCode)
	}
	targetID, localKind, scoped := nameutil.SplitPlaceKind(kind)
	if !scoped {
		return LoadedPackage{}, fmt.Errorf("%s: kind must be target-scoped", packageInvalidCode)
	}
	if !nameutil.IsPlacePackageName(name) {
		return LoadedPackage{}, fmt.Errorf("%s: invalid package name", packageNameInvalidCode)
	}
	if targetID != profileIdentity.TargetID {
		return LoadedPackage{}, fmt.Errorf("%s: kind does not match profile identity", packageInvalidCode)
	}
	profile, err := Parse(profileBytes, profileIdentity)
	if err != nil {
		return LoadedPackage{}, err
	}
	if slices.Contains(profile.Host.Shipped[localKind], name) {
		return LoadedPackage{}, fmt.Errorf("marketplace.package.shipped-name: package %q is shipped by target %s", name, targetID)
	}
	pkg, err := registry.OpenPath(path.Join("resources", targetID, localKind, name))
	if err != nil {
		return LoadedPackage{}, fmt.Errorf("%s: open exact package: %w", packageInvalidCode, err)
	}
	defer func() { _ = pkg.Close() }()
	sidecar, err := readPackageSidecar(pkg, limits)
	if err != nil {
		return LoadedPackage{}, err
	}
	return validateLoadedPackage(pkg, sidecar, targetID, kind, name, profileIdentity, profile, limits)
}

// LoadPackageDirectory validates a captured curated package directory against one profile.
func LoadPackageDirectory(pkg *fsboundary.Dir, profileBytes []byte, profileIdentity Identity, limits PackageLimits) (LoadedPackage, error) {
	if pkg == nil || limits.FileCount <= 0 || limits.FileBytes <= 0 || limits.TotalBytes <= 0 {
		return LoadedPackage{}, fmt.Errorf("%s: package directory and positive limits are required", packageInvalidCode)
	}
	profile, err := Parse(profileBytes, profileIdentity)
	if err != nil {
		return LoadedPackage{}, err
	}
	sidecar, err := readPackageSidecar(pkg, limits)
	if err != nil {
		return LoadedPackage{}, err
	}
	targetID, localKind, scoped := nameutil.SplitPlaceKind(sidecar.Kind)
	if !scoped || targetID != profileIdentity.TargetID || sidecar.TargetID != targetID {
		return LoadedPackage{}, fmt.Errorf("%s: sidecar identity does not match profile", packageSidecarInvalidCode)
	}
	if !nameutil.IsPlacePackageName(sidecar.Name) {
		return LoadedPackage{}, fmt.Errorf("%s: invalid package name", packageNameInvalidCode)
	}
	if slices.Contains(profile.Host.Shipped[localKind], sidecar.Name) {
		return LoadedPackage{}, fmt.Errorf("marketplace.package.shipped-name: package %q is shipped by target %s", sidecar.Name, targetID)
	}
	if field, err := validatePackageRequirements(sidecar.Metadata.Requires); err != nil {
		return LoadedPackage{}, fmt.Errorf("%s: invalid %s: %w", packageSidecarInvalidCode, field, err)
	}
	return validateLoadedPackage(pkg, sidecar, targetID, sidecar.Kind, sidecar.Name, profileIdentity, profile, limits)
}

func readPackageSidecar(pkg *fsboundary.Dir, limits PackageLimits) (packageSidecar, error) {
	raw, _, err := pkg.ReadFile("agent-marketplace.yaml", min(limits.FileBytes, packageSidecarLimit))
	if err != nil {
		return packageSidecar{}, packageReadError(packageSidecarInvalidCode, err)
	}
	sidecar, err := decodePackageSidecar(raw)
	if err != nil {
		return packageSidecar{}, err
	}
	return sidecar, nil
}

func validateLoadedPackage(
	pkg *fsboundary.Dir,
	sidecar packageSidecar,
	targetID, kind, name string,
	profileIdentity Identity,
	profile Profile,
	limits PackageLimits,
) (LoadedPackage, error) {
	_, localKind, _ := nameutil.SplitPlaceKind(kind)
	if err := ValidateManualSetup(sidecar.Metadata.ManualSetup); err != nil {
		return LoadedPackage{}, fmt.Errorf("%s: invalid metadata.manual_setup: %w", packageSidecarInvalidCode, err)
	}
	if sidecar.TargetID != targetID || sidecar.Kind != kind || sidecar.Name != name {
		return LoadedPackage{}, fmt.Errorf("%s: sidecar identity does not match request", packageSidecarInvalidCode)
	}
	kindProfile := profile.Kinds[localKind]
	if len(sidecar.Files)+len(sidecar.Fragments) == 0 ||
		len(sidecar.Files)+len(sidecar.Fragments)+len(sidecar.DisplayFiles) > limits.FileCount ||
		len(sidecar.Files) == 0 && (len(sidecar.Fragments) == 0 || len(kindProfile.Into) != 0) {
		return LoadedPackage{}, fmt.Errorf("%s: package file count is empty or exceeds limit", packageLimitsExceededCode)
	}
	mapped := make(map[string]PackageFile, len(sidecar.Files)+len(sidecar.Fragments))
	for _, file := range sidecar.Files {
		if !validProfileRelativePath(file.SourcePath) {
			return LoadedPackage{}, fmt.Errorf("%s: invalid mapped path", packageSidecarInvalidCode)
		}
		if _, exists := mapped[file.SourcePath]; exists {
			return LoadedPackage{}, fmt.Errorf("%s: duplicate source mapping", packageSidecarInvalidCode)
		}
		mapped[file.SourcePath] = PackageFile{
			SourcePath: file.SourcePath, DestinationPath: file.DestinationPath,
		}
	}
	for _, fragment := range sidecar.Fragments {
		if !validProfileRelativePath(fragment.SourcePath) {
			return LoadedPackage{}, fmt.Errorf("%s: invalid fragment path", packageSidecarInvalidCode)
		}
		if _, exists := mapped[fragment.SourcePath]; exists {
			return LoadedPackage{}, fmt.Errorf("%s: duplicate package source path", packageSidecarInvalidCode)
		}
		aggregate, exists := profile.Aggregates[fragment.Aggregate]
		if !exists || !slices.Contains(kindProfile.Aggregates, fragment.Aggregate) ||
			fragment.SourcePath != aggregate.Fragment {
			return LoadedPackage{}, fmt.Errorf("%s: invalid aggregate fragment declaration", packageSidecarInvalidCode)
		}
		mapped[fragment.SourcePath] = PackageFile{
			SourcePath: fragment.SourcePath, DestinationPath: aggregate.File, Aggregate: fragment.Aggregate,
		}
	}
	files := make([]PackageFile, 0, len(mapped))
	for _, file := range mapped {
		files = append(files, file)
	}
	if err := ValidatePackageDestinations(profile, kind, files); err != nil {
		return LoadedPackage{}, err
	}
	if err := validatePackageDisplayFiles(sidecar.DisplayFiles); err != nil {
		return LoadedPackage{}, err
	}
	if len(files)+len(sidecar.DisplayFiles) > limits.FileCount {
		return LoadedPackage{}, fmt.Errorf("%s: package and display files exceed count limit", packageLimitsExceededCode)
	}
	remaining := limits.TotalBytes
	for _, display := range sidecar.DisplayFiles {
		if _, _, err := readPackageFile(pkg, display, limits, &remaining); err != nil {
			return LoadedPackage{}, packageReadError(packageSidecarInvalidCode, err)
		}
	}
	payload, err := pkg.OpenPath("payload")
	if err != nil {
		return LoadedPackage{}, fmt.Errorf("%s: open payload tree: %w", packagePayloadInvalidCode, err)
	}
	defer func() { _ = payload.Close() }()
	files, err = readPackagePayload(payload, mapped, limits, &remaining)
	if err != nil {
		return LoadedPackage{}, err
	}
	if err := ValidatePackageDestinations(profile, kind, files); err != nil {
		return LoadedPackage{}, err
	}
	registrationID := ""
	if kindProfile.Deliver == "register" {
		registrationID, err = ParseRegisterIdentity(*kindProfile.Identity, files)
		if err != nil {
			return LoadedPackage{}, err
		}
	}
	if len(mapped) != 0 {
		return LoadedPackage{}, fmt.Errorf("%s: mapped payload file is missing", packagePayloadInvalidCode)
	}
	if err := validateCuratedPayload(kind, name, files); err != nil {
		return LoadedPackage{}, err
	}
	binding, err := BuildBinding(profileIdentity, files)
	if err != nil {
		return LoadedPackage{}, err
	}
	if sidecar.ContentDigest != nil && *sidecar.ContentDigest != binding.PackageContentDigest ||
		sidecar.MappingDigest != nil && *sidecar.MappingDigest != binding.DeliveryMappingDigest {
		return LoadedPackage{}, fmt.Errorf("%s: claimed digest does not match package", packageClaimMismatchCode)
	}
	slices.SortFunc(files, func(a, b PackageFile) int {
		return strings.Compare(a.SourcePath, b.SourcePath)
	})
	return LoadedPackage{
		Binding: binding, Files: files, DisplayFiles: append([]string(nil), sidecar.DisplayFiles...),
		Metadata: sidecar.Metadata, RegistrationID: registrationID,
		Profile: profile, TargetID: targetID, Kind: kind, Name: name,
	}, nil
}

func ValidateManualSetup(notes []string) error {
	for _, note := range notes {
		if strings.TrimSpace(note) == "" || strings.ContainsFunc(note, func(r rune) bool {
			return r != '\n' && r != '\r' && unicode.IsControl(r)
		}) {
			return fmt.Errorf("setup notes must be non-empty control-free text")
		}
	}
	return nil
}

func validateCuratedPayload(kind, name string, files []PackageFile) error {
	if kind != "herdr-app/mod" && kind != "herdr-app/layout" {
		return nil
	}
	destinations := make(map[string]struct{}, len(files))
	for _, file := range files {
		destinations[file.DestinationPath] = struct{}{}
	}
	packageRoot := "mods/" + name
	for _, file := range files {
		if file.Aggregate != "" {
			continue
		}
		if kind == "herdr-app/layout" && herdrPlaceholderPattern.Match(file.Bytes) {
			return fmt.Errorf("marketplace.package.layout-incomplete: unresolved layout placeholder")
		}
		for _, match := range herdrExternalScriptPattern.FindAllSubmatch(file.Bytes, -1) {
			reference := string(match[1])
			referenced := path.Clean(reference)
			if kind == "herdr-app/mod" && (strings.HasPrefix(reference, "./") || strings.HasPrefix(reference, "../")) {
				referenced = path.Join(path.Dir(file.DestinationPath), reference)
				if !strings.HasPrefix(referenced, packageRoot+"/") {
					return fmt.Errorf("marketplace.package.helper-unbundled: %s: helper reference escapes package payload", file.SourcePath)
				}
			}
			if _, ok := destinations[referenced]; !ok {
				code := "marketplace.package.helper-unbundled"
				if kind == "herdr-app/layout" {
					code = "marketplace.package.layout-incomplete"
				}
				return fmt.Errorf("%s: %s: referenced package script is not bundled", code, file.SourcePath)
			}
		}
		if kind != "herdr-app/mod" {
			continue
		}
		for _, match := range herdrRelativeHelperPattern.FindAllSubmatch(file.Bytes, -1) {
			referenced := path.Clean(path.Join(path.Dir(file.DestinationPath), string(match[1])))
			if !strings.HasPrefix(referenced, packageRoot+"/") {
				return fmt.Errorf("marketplace.package.helper-unbundled: %s: helper reference escapes package payload", file.SourcePath)
			}
			if _, ok := destinations[referenced]; !ok {
				return fmt.Errorf("marketplace.package.helper-unbundled: %s: referenced helper is not bundled", file.SourcePath)
			}
		}
	}
	return nil
}

// ValidatePackageDestinations checks scoped package destinations against the profile.
func ValidatePackageDestinations(profile Profile, scopedKind string, files []PackageFile) error {
	targetID, localKind, ok := nameutil.SplitPlaceKind(scopedKind)
	if !ok || profile.ID != targetID {
		return fmt.Errorf("%s: scoped kind does not match profile", packageDestinationInvalidCode)
	}
	kind, ok := profile.Kinds[localKind]
	if !ok {
		return fmt.Errorf("%s: profile kind is not declared", packageDestinationInvalidCode)
	}
	seen := make(map[string]struct{}, len(files))
	for _, file := range files {
		dst := file.DestinationPath
		if !validProfileRelativePath(dst) {
			return fmt.Errorf("%s: invalid destination path", packageDestinationInvalidCode)
		}
		if _, ok := seen[dst]; ok {
			return fmt.Errorf("%s: duplicate destination path", packageDestinationInvalidCode)
		}
		seen[dst] = struct{}{}
		if kind.Deliver == "register" {
			if file.Aggregate != "" {
				return fmt.Errorf("%s: register package cannot declare aggregate files", packageDestinationInvalidCode)
			}
			continue
		}
		if file.Aggregate != "" {
			declaration, exists := profile.Aggregates[file.Aggregate]
			if !exists || !slices.Contains(kind.Aggregates, file.Aggregate) ||
				dst != declaration.File || file.SourcePath != declaration.Fragment {
				return fmt.Errorf("%s: aggregate fragment is not declared for this kind", packageDestinationInvalidCode)
			}
			if file.Bytes != nil {
				if _, err := DecodeAggregateFragment(profile, scopedKind, file.Aggregate, file.Bytes); err != nil {
					return &fragmentPayloadError{
						source: file.SourcePath,
						err:    fmt.Errorf("%s: %w", packagePayloadInvalidCode, err),
					}
				}
			}
			continue
		}
		for _, declaration := range profile.Aggregates {
			if aggregatePathsConflict(dst, declaration.File) {
				return fmt.Errorf("%s: destination overlaps a declared aggregate file", packageDestinationInvalidCode)
			}
		}
		if !slices.Contains(kind.SupportFiles, dst) && !slices.ContainsFunc(kind.Into, func(prefix string) bool {
			return strings.HasPrefix(dst, prefix)
		}) {
			return fmt.Errorf("%s: destination is outside profile allowlist", packageDestinationInvalidCode)
		}
	}
	return nil
}

func decodePackageSidecar(data []byte) (packageSidecar, error) {
	var document yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&document); err != nil {
		return packageSidecar{}, fmt.Errorf("%s: decode sidecar: %w", packageSidecarInvalidCode, err)
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return packageSidecar{}, fmt.Errorf("%s: sidecar must contain one YAML document", packageSidecarInvalidCode)
	}
	if len(document.Content) != 1 || document.Content[0].Kind != yaml.MappingNode {
		return packageSidecar{}, fmt.Errorf("%s: sidecar must be one mapping document", packageSidecarInvalidCode)
	}
	root := document.Content[0]
	if err := rejectPackageAuthorityKeys(root); err != nil {
		return packageSidecar{}, err
	}
	if err := inspectProfileYAML(root); err != nil {
		return packageSidecar{}, fmt.Errorf("%s: %w", packageSidecarInvalidCode, err)
	}
	if err := validatePackageSidecarScalars(root); err != nil {
		return packageSidecar{}, err
	}
	strict := yaml.NewDecoder(bytes.NewReader(data))
	strict.KnownFields(true)
	var sidecar packageSidecar
	if err := strict.Decode(&sidecar); err != nil {
		return packageSidecar{}, fmt.Errorf("%s: decode strict sidecar: %w", packageSidecarInvalidCode, err)
	}
	return sidecar, nil
}

func validatePackageSidecarScalars(root *yaml.Node) error {
	for _, field := range []string{"adapter_id", "kind", "name"} {
		if !isYAMLStringScalar(mappingValue(root, field)) {
			return fmt.Errorf("%s: %s must be a string scalar", packageSidecarInvalidCode, field)
		}
	}
	files := mappingValue(root, "files")
	fragments := mappingValue(root, "fragments")
	if files != nil && files.Kind != yaml.SequenceNode {
		return fmt.Errorf("%s: files must be a sequence", packageSidecarInvalidCode)
	}
	if fragments != nil && fragments.Kind != yaml.SequenceNode {
		return fmt.Errorf("%s: fragments must be a sequence", packageSidecarInvalidCode)
	}
	if (files == nil || len(files.Content) == 0) &&
		(fragments == nil || len(fragments.Content) == 0) {
		return fmt.Errorf("%s: files or fragments must be non-empty", packageSidecarInvalidCode)
	}
	if files != nil {
		for _, file := range files.Content {
			if file.Kind != yaml.MappingNode || !isYAMLStringScalar(mappingValue(file, "source_path")) ||
				!isYAMLStringScalar(mappingValue(file, "destination_path")) {
				return fmt.Errorf("%s: file paths must be string scalars", packageSidecarInvalidCode)
			}
		}
	}
	if fragments != nil {
		for _, fragment := range fragments.Content {
			if fragment.Kind != yaml.MappingNode ||
				!isYAMLStringScalar(mappingValue(fragment, "aggregate")) ||
				!isYAMLStringScalar(mappingValue(fragment, "source_path")) {
				return fmt.Errorf("%s: fragment fields must be strings", packageSidecarInvalidCode)
			}
		}
	}
	for _, field := range []string{"content_digest", "mapping_digest"} {
		if value := mappingValue(root, field); value != nil && !isYAMLStringScalar(value) {
			return fmt.Errorf("%s: %s must be a string scalar", packageSidecarInvalidCode, field)
		}
	}
	for _, field := range []struct {
		name string
		node *yaml.Node
	}{
		{"display_files", mappingValue(root, "display_files")},
		{"manual_setup", mappingValue(mappingValue(root, "metadata"), "manual_setup")},
	} {
		if field.node == nil {
			continue
		}
		if field.node.Kind != yaml.SequenceNode {
			return fmt.Errorf("%s: %s must be a sequence", packageSidecarInvalidCode, field.name)
		}
		if err := validateYAMLStringSequence(field.node); err != nil {
			return fmt.Errorf("%s: %w", packageSidecarInvalidCode, err)
		}
	}
	if node := mappingValue(root, "metadata"); node != nil && node.Kind != yaml.MappingNode {
		return fmt.Errorf("%s: metadata must be a mapping", packageSidecarInvalidCode)
	}
	if node := mappingValue(root, "provenance"); node != nil && node.Kind != yaml.MappingNode {
		return fmt.Errorf("%s: provenance must be a mapping", packageSidecarInvalidCode)
	}
	return nil
}

func rejectPackageAuthorityKeys(node *yaml.Node) error {
	if node.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(node.Content); i += 2 {
			switch node.Content[i].Value {
			case "host_package_identity", "assessment", "assessment_digest", "profile_identity", "profile_digest", "adapter_identity", "adapter_digest":
				return fmt.Errorf("%s: sidecar contains reserved authority key", packageAuthorityForbiddenCode)
			}
			if err := rejectPackageAuthorityKeys(node.Content[i+1]); err != nil {
				return err
			}
		}
		return nil
	}
	for _, child := range node.Content {
		if err := rejectPackageAuthorityKeys(child); err != nil {
			return err
		}
	}
	return nil
}

func validatePackageDisplayFiles(files []string) error {
	seen := make(map[string]struct{}, len(files))
	for _, file := range files {
		if !validProfileRelativePath(file) || file == "agent-marketplace.yaml" || file == "payload" || strings.HasPrefix(file, "payload/") {
			return fmt.Errorf("%s: invalid display path", packageSidecarInvalidCode)
		}
		if _, ok := seen[file]; ok {
			return fmt.Errorf("%s: duplicate display path", packageSidecarInvalidCode)
		}
		seen[file] = struct{}{}
	}
	return nil
}

func readPackagePayload(payload *fsboundary.Dir, mapped map[string]PackageFile, limits PackageLimits, remaining *int64) ([]PackageFile, error) {
	native, err := payload.NativeRoot()
	if err != nil {
		return nil, fmt.Errorf("%s: capture payload tree: %w", packagePayloadInvalidCode, err)
	}
	defer func() { _ = native.Close() }()
	var files []PackageFile
	err = fs.WalkDir(native.FS(), ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("%s: walk payload tree: %w", packagePayloadInvalidCode, walkErr)
		}
		if name == "." {
			return nil
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s: symlink in payload tree", packagePayloadInvalidCode)
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("%s: non-regular payload leaf", packagePayloadInvalidCode)
		}
		file, ok := mapped[name]
		if !ok {
			return fmt.Errorf("%s: unmapped payload file %q", packagePayloadInvalidCode, name)
		}
		data, identity, err := readPackageFile(payload, name, limits, remaining)
		if err != nil {
			return packageReadError(packagePayloadInvalidCode, err)
		}
		mode := identity.Mode & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)
		if mode != 0o644 && mode != 0o755 {
			return fmt.Errorf("%s: unsupported payload file mode", packageModeInvalidCode)
		}
		file.Mode = mode
		file.Bytes = data
		files = append(files, file)
		delete(mapped, name)
		return nil
	})
	return files, err
}

func readPackageFile(dir *fsboundary.Dir, name string, limits PackageLimits, remaining *int64) ([]byte, fsboundary.Identity, error) {
	data, identity, err := dir.ReadFile(name, min(limits.FileBytes, *remaining))
	if err == nil {
		*remaining -= int64(len(data))
	}
	return data, identity, err
}

func packageReadError(code string, err error) error {
	if errors.Is(err, fsboundary.ErrTooLarge) {
		return fmt.Errorf("%s: %w", packageLimitsExceededCode, err)
	}
	return fmt.Errorf("%s: %w", code, err)
}
