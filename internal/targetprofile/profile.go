package targetprofile

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
	"gopkg.in/yaml.v3"
)

// MaxProfileBytes bounds the byte size accepted by Parse.
const MaxProfileBytes = 4 << 20
const profileInvalidCode = "marketplace.profile.invalid"
const profileDigestMismatchCode = "marketplace.profile.digest-mismatch"

// IsCanonicalHostCoreVersion reports whether version is a normalized,
// bounded three-component numeric host version.
func IsCanonicalHostCoreVersion(version string) bool {
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return false
	}
	for _, part := range parts {
		if len(part) == 0 || len(part) > 9 || len(part) > 1 && part[0] == '0' {
			return false
		}
		for _, digit := range part {
			if digit < '0' || digit > '9' {
				return false
			}
		}
	}
	return true
}

type (
	Profile struct {
		APIVersion string               `yaml:"apiVersion" json:"apiVersion"`
		ID         string               `yaml:"id" json:"id"`
		Label      string               `yaml:"label" json:"label"`
		Platforms  []string             `yaml:"platforms" json:"platforms"`
		Roots      Roots                `yaml:"roots" json:"roots"`
		Host       Host                 `yaml:"host" json:"host"`
		Checks     map[string]Check     `yaml:"checks" json:"checks"`
		Aggregates map[string]Aggregate `yaml:"aggregates" json:"aggregates"`
		Kinds      map[string]Kind      `yaml:"kinds" json:"kinds"`
	}
	Roots struct {
		User UserRoot `yaml:"user" json:"user"`
	}
	UserRoot struct {
		Override     string                 `yaml:"override" json:"override"`
		Default      map[string]RootDefault `yaml:"default" json:"default"`
		AllowedBases []string               `yaml:"allowed_bases" json:"allowed_bases"`
	}
	RootDefault struct {
		Base string `yaml:"base" json:"base"`
		Path string `yaml:"path" json:"path"`
	}
	Host struct {
		Executable   string              `yaml:"executable" json:"executable"`
		VersionProbe *VersionProbe       `yaml:"version_probe" json:"version_probe"`
		Verified     []VerifiedRange     `yaml:"verified" json:"verified"`
		Shipped      map[string][]string `yaml:"shipped" json:"shipped"`
	}
	VersionProbe struct {
		Argv    []string `yaml:"argv" json:"argv"`
		Pattern string   `yaml:"pattern" json:"pattern"`
	}
	VerifiedRange struct {
		Range    string `yaml:"range" json:"range"`
		Date     string `yaml:"date" json:"date"`
		Evidence string `yaml:"evidence" json:"evidence"`
	}
	Check struct {
		Scope   string       `yaml:"scope" json:"scope"`
		Argv    []string     `yaml:"argv" json:"argv"`
		Subject CheckSubject `yaml:"subject" json:"subject"`
	}
	CheckSubject struct {
		Under     string `yaml:"under" json:"under"`
		Component string `yaml:"component" json:"component"`
	}
	Kind struct {
		Deliver      string          `yaml:"deliver" json:"deliver"`
		Into         []string        `yaml:"into" json:"into"`
		SupportFiles []string        `yaml:"support_files" json:"support_files"`
		Aggregates   []string        `yaml:"aggregates" json:"aggregates"`
		Verify       string          `yaml:"verify" json:"verify"`
		Identity     *IdentitySource `yaml:"identity,omitempty" json:"identity,omitempty"`
		Register     []string        `yaml:"register,omitempty" json:"register,omitempty"`
		Unregister   []string        `yaml:"unregister,omitempty" json:"unregister,omitempty"`
		Inventory    Inventory       `yaml:"inventory,omitempty" json:"inventory,omitempty"`
		Ingest       []IngestRule    `yaml:"ingest,omitempty" json:"ingest,omitempty"`
	}
	IdentitySource struct {
		File   string `yaml:"file" json:"file"`
		Format string `yaml:"format" json:"format"`
		Field  string `yaml:"field" json:"field"`
	}
	Inventory struct {
		Command []string `yaml:"command" json:"command"`
		Items   string   `yaml:"items" json:"items"`
		ID      string   `yaml:"id" json:"id"`
		Path    string   `yaml:"path" json:"path"`
	}
	Aggregate struct {
		File       string   `yaml:"file" json:"file"`
		Format     string   `yaml:"format" json:"format"`
		Fragment   string   `yaml:"fragment" json:"fragment"`
		Containers []string `yaml:"containers" json:"containers"`
		OnEdit     string   `yaml:"on_edit" json:"on_edit"`
	}
)

var (
	envNamePattern       = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	registerFieldPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)
)

func Parse(data []byte, expected Identity) (Profile, error) {
	if int64(len(data)) > MaxProfileBytes {
		return Profile{}, fmt.Errorf("%s: profile exceeds %d bytes", profileInvalidCode, MaxProfileBytes)
	}
	if err := expected.Validate(); err != nil {
		return Profile{}, err
	}
	digest := sha256.Sum256(data)
	if expected.RevisionDigest != "sha256:"+hex.EncodeToString(digest[:]) {
		return Profile{}, fmt.Errorf("%s: profile bytes do not match the expected revision", profileDigestMismatchCode)
	}
	var document yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&document); err != nil {
		return Profile{}, fmt.Errorf("%s: decode profile: %w", profileInvalidCode, err)
	}
	if len(document.Content) != 1 {
		return Profile{}, fmt.Errorf("%s: profile must contain one mapping document", profileInvalidCode)
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return Profile{}, fmt.Errorf("%s: profile must contain one YAML document", profileInvalidCode)
	}
	root := document.Content[0]
	if root.Kind != yaml.MappingNode {
		return Profile{}, fmt.Errorf("%s: profile must be a mapping", profileInvalidCode)
	}
	if err := inspectProfileYAML(root); err != nil {
		return Profile{}, err
	}
	if err := inspectProfileStringScalars(root); err != nil {
		return Profile{}, err
	}
	strict := yaml.NewDecoder(bytes.NewReader(data))
	strict.KnownFields(true)
	var profile Profile
	if err := strict.Decode(&profile); err != nil {
		return Profile{}, fmt.Errorf("%s: decode profile: %w", profileInvalidCode, err)
	}
	if err := validateProfile(profile, expected.TargetID); err != nil {
		return Profile{}, err
	}
	return profile, nil
}

func inspectProfileStringScalars(root *yaml.Node) error {
	host := mappingValue(root, "host")
	if executable := mappingValue(host, "executable"); executable != nil && !isYAMLStringScalar(executable) {
		return fmt.Errorf("%s: host executable must be a string scalar", profileInvalidCode)
	}
	probe := mappingValue(host, "version_probe")
	if pattern := mappingValue(probe, "pattern"); pattern != nil && !isYAMLStringScalar(pattern) {
		return fmt.Errorf("%s: version probe pattern must be a string scalar", profileInvalidCode)
	}
	if err := validateYAMLStringSequence(mappingValue(probe, "argv")); err != nil {
		return err
	}
	checks := mappingValue(root, "checks")
	if checks != nil && checks.Kind == yaml.MappingNode {
		for index := 1; index < len(checks.Content); index += 2 {
			if err := validateYAMLStringSequence(mappingValue(checks.Content[index], "argv")); err != nil {
				return err
			}
		}
	}
	return nil
}

func mappingValue(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for index := 0; index+1 < len(node.Content); index += 2 {
		if node.Content[index].Value == key {
			return node.Content[index+1]
		}
	}
	return nil
}

func isYAMLStringScalar(node *yaml.Node) bool {
	return node != nil && node.Kind == yaml.ScalarNode && node.Tag == "!!str"
}

func validateYAMLStringSequence(node *yaml.Node) error {
	if node == nil || node.Kind != yaml.SequenceNode {
		return nil
	}
	for _, value := range node.Content {
		if !isYAMLStringScalar(value) {
			return fmt.Errorf("%s: command argv entries must be string scalars", profileInvalidCode)
		}
	}
	return nil
}

func inspectProfileYAML(node *yaml.Node) error {
	if node.Alias != nil || node.Tag == "!!null" {
		return fmt.Errorf("%s: YAML aliases and nulls are forbidden", profileInvalidCode)
	}
	switch node.Kind {
	case yaml.MappingNode:
		seen := make(map[string]struct{}, len(node.Content)/2)
		for index := 0; index < len(node.Content); index += 2 {
			key := node.Content[index]
			if key.Value == "<<" || key.Tag == "!!merge" {
				return fmt.Errorf("%s: YAML merges are forbidden", profileInvalidCode)
			}
			if key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
				return fmt.Errorf("%s: mapping keys must be strings", profileInvalidCode)
			}
			if _, ok := seen[key.Value]; ok {
				return fmt.Errorf("%s: duplicate YAML key %q", profileInvalidCode, key.Value)
			}
			seen[key.Value] = struct{}{}
			if err := inspectProfileYAML(node.Content[index+1]); err != nil {
				return err
			}
		}
	case yaml.SequenceNode:
		for _, child := range node.Content {
			if err := inspectProfileYAML(child); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateProfile(profile Profile, expectedTargetID string) error {
	if profile.ID != expectedTargetID {
		return fmt.Errorf("%s: profile target ID does not match its identity", profileInvalidCode)
	}
	if profile.APIVersion != "agent-marketplace.io/adapter/v1" {
		return fmt.Errorf("%s: unsupported apiVersion", profileInvalidCode)
	}
	if strings.TrimSpace(profile.Label) == "" || hasControl(profile.Label) {
		return fmt.Errorf("%s: label must be non-empty text", profileInvalidCode)
	}
	if err := validatePlatforms(profile.Platforms); err != nil {
		return err
	}
	if err := validateUserRoot(profile.Roots.User); err != nil {
		return err
	}
	if err := validateHost(profile.Host, len(profile.Checks) != 0 || hasRegisterKinds(profile.Kinds)); err != nil {
		return err
	}
	if err := validateChecks(profile.Checks); err != nil {
		return err
	}
	if err := validateAggregates(profile.Aggregates); err != nil {
		return err
	}
	return validateKinds(profile.Kinds, profile.Checks, profile.Aggregates, profile.Host.Executable)
}

func hasRegisterKinds(kinds map[string]Kind) bool {
	for _, kind := range kinds {
		if kind.Deliver == "register" {
			return true
		}
	}
	return false
}

func validatePlatforms(platforms []string) error {
	if len(platforms) == 0 {
		return fmt.Errorf("%s: at least one platform must be declared", profileInvalidCode)
	}
	seen := make(map[string]bool, len(platforms))
	for _, platform := range platforms {
		if platform != "macos" && platform != "linux" || seen[platform] {
			return fmt.Errorf("%s: unsupported or duplicate platform", profileInvalidCode)
		}
		seen[platform] = true
	}
	return nil
}

func validateUserRoot(root UserRoot) error {
	if root.Override != "" && !envNamePattern.MatchString(root.Override) {
		return fmt.Errorf("%s: invalid root override variable", profileInvalidCode)
	}
	if len(root.Default) != 2 || len(root.AllowedBases) == 0 {
		return fmt.Errorf("%s: user root requires macos and linux defaults and allowed bases", profileInvalidCode)
	}
	allowed := make(map[string]bool, len(root.AllowedBases))
	for _, base := range root.AllowedBases {
		if base != "home" && base != "xdg-config" || allowed[base] {
			return fmt.Errorf("%s: unsupported or duplicate allowed base", profileInvalidCode)
		}
		allowed[base] = true
	}
	for _, platform := range []string{"macos", "linux"} {
		defaultRoot, ok := root.Default[platform]
		if !ok || !allowed[defaultRoot.Base] || !validProfileRelativePath(defaultRoot.Path) {
			return fmt.Errorf("%s: invalid or unadmitted %s root default", profileInvalidCode, platform)
		}
	}
	return nil
}

func validateHost(host Host, hasChecks bool) error {
	if host.Executable != "" || host.VersionProbe != nil || hasChecks {
		if strings.TrimSpace(host.Executable) == "" || hasControl(host.Executable) || strings.Contains(host.Executable, "{subject}") {
			return fmt.Errorf("%s: host executable must be a literal command", profileInvalidCode)
		}
	}
	if probe := host.VersionProbe; probe != nil {
		if err := validateLiteralArgv(probe.Argv, false); err != nil || strings.TrimSpace(probe.Pattern) == "" {
			return fmt.Errorf("%s: invalid version probe", profileInvalidCode)
		}
		if _, err := regexp.Compile(probe.Pattern); err != nil {
			return fmt.Errorf("%s: invalid version probe pattern", profileInvalidCode)
		}
	}
	for _, verified := range host.Verified {
		date, err := time.Parse("2006-01-02", verified.Date)
		if strings.TrimSpace(verified.Range) == "" || err != nil || date.Format("2006-01-02") != verified.Date ||
			strings.TrimSpace(verified.Evidence) == "" || hasControl(verified.Evidence) {
			return fmt.Errorf("%s: invalid verified range", profileInvalidCode)
		}
	}
	for _, kind := range slices.Sorted(maps.Keys(host.Shipped)) {
		if !nameutil.IsTargetIdentifier(kind) {
			return fmt.Errorf("%s: invalid shipped kind", profileInvalidCode)
		}
		seen := map[string]bool{}
		for _, name := range host.Shipped[kind] {
			if !nameutil.IsPlacePackageName(name) || seen[name] {
				return fmt.Errorf("%s: invalid or duplicate shipped package name", profileInvalidCode)
			}
			seen[name] = true
		}
	}
	return nil
}

func validateChecks(checks map[string]Check) error {
	for _, name := range slices.Sorted(maps.Keys(checks)) {
		check := checks[name]
		if !nameutil.IsTargetIdentifier(name) || check.Scope != "eager-package-load" ||
			!validProfileRelativePath(check.Subject.Under) || check.Subject.Component != "package-name" {
			return fmt.Errorf("%s: invalid package check", profileInvalidCode)
		}
		if err := validateLiteralArgv(check.Argv, true); err != nil {
			return err
		}
	}
	return nil
}

func validateKinds(kinds map[string]Kind, checks map[string]Check, aggregates map[string]Aggregate, executable string) error {
	if len(kinds) == 0 {
		return fmt.Errorf("%s: at least one delivery kind is required", profileInvalidCode)
	}
	for _, name := range slices.Sorted(maps.Keys(kinds)) {
		kind := kinds[name]
		if !nameutil.IsTargetIdentifier(name) {
			return fmt.Errorf("%s: invalid local kind", profileInvalidCode)
		}
		if err := validateIngestRules(name, kind, aggregates); err != nil {
			return err
		}
		switch kind.Deliver {
		case "place":
			if err := validatePlaceKind(kind, checks, aggregates); err != nil {
				return err
			}
		case "register":
			if err := ValidateRegisterKind(executable, kind); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s: unsupported delivery kind", profileInvalidCode)
		}
	}
	return nil
}

func validatePlaceKind(kind Kind, checks map[string]Check, aggregates map[string]Aggregate) error {
	if len(kind.Into) == 0 && len(kind.Aggregates) == 0 {
		return fmt.Errorf("%s: place kind requires destinations or aggregates", profileInvalidCode)
	}
	seen := map[string]bool{}
	for _, prefix := range kind.Into {
		if !strings.HasSuffix(prefix, "/") || !validProfileRelativePath(strings.TrimSuffix(prefix, "/")) || seen[prefix] {
			return fmt.Errorf("%s: invalid or duplicate destination prefix", profileInvalidCode)
		}
		seen[prefix] = true
	}
	seen = map[string]bool{}
	for _, file := range kind.SupportFiles {
		if !validProfileRelativePath(file) || seen[file] {
			return fmt.Errorf("%s: invalid or duplicate support file", profileInvalidCode)
		}
		seen[file] = true
	}
	seen = map[string]bool{}
	for _, aggregate := range kind.Aggregates {
		if _, ok := aggregates[aggregate]; !ok {
			return fmt.Errorf("%s: kind references an undefined aggregate", profileInvalidCode)
		}
		if seen[aggregate] {
			return fmt.Errorf("%s: kind references a duplicate aggregate", profileInvalidCode)
		}
		seen[aggregate] = true
	}
	if kind.Verify != "" {
		if _, ok := checks[kind.Verify]; !ok {
			return fmt.Errorf("%s: kind references an undefined check", profileInvalidCode)
		}
	}
	if kind.Identity != nil || len(kind.Register) != 0 || len(kind.Unregister) != 0 ||
		len(kind.Inventory.Command) != 0 || kind.Inventory.Items != "" || kind.Inventory.ID != "" || kind.Inventory.Path != "" {
		return fmt.Errorf("%s: place kind contains register declarations", profileInvalidCode)
	}
	return nil
}

func ValidateRegisterKind(executable string, kind Kind) error {
	if kind.Identity == nil || !validProfileRelativePath(kind.Identity.File) ||
		(kind.Identity.Format != "json" && kind.Identity.Format != "yaml" && kind.Identity.Format != "toml") ||
		!validRegisterFieldPath(kind.Identity.Field) || len(kind.Into) != 0 ||
		len(kind.SupportFiles) != 0 || len(kind.Aggregates) != 0 || kind.Verify != "" {
		return fmt.Errorf("%s: invalid register identity mapping", profileInvalidCode)
	}
	if err := validateRegisterArgv(executable, kind.Register, true, false); err != nil {
		return err
	}
	if err := validateRegisterArgv(executable, kind.Unregister, false, true); err != nil {
		return err
	}
	if err := validateRegisterArgv(executable, kind.Inventory.Command, false, false); err != nil {
		return err
	}
	if !validRegisterFieldPath(kind.Inventory.Items) || !validRegisterFieldPath(kind.Inventory.ID) ||
		!validRegisterFieldPath(kind.Inventory.Path) {
		return fmt.Errorf("%s: invalid register inventory field mapping", profileInvalidCode)
	}
	return nil
}

func validateRegisterArgv(executable string, argv []string, requirePath, requireID bool) error {
	if len(argv) == 0 || executable == "" || argv[0] != executable {
		return fmt.Errorf("%s: command argv requires a literal command role", profileInvalidCode)
	}
	paths, ids := 0, 0
	for index, arg := range argv {
		if strings.TrimSpace(arg) == "" || hasControl(arg) ||
			strings.Contains(arg, "$(") || strings.Contains(arg, "${") || strings.ContainsRune(arg, '`') {
			return fmt.Errorf("target.register.argv-invalid: command argv must contain literal arguments")
		}
		if strings.Contains(arg, "{path}") {
			if arg != "{path}" || index == 0 {
				return fmt.Errorf("target.register.argv-placeholder: {path} must be a standalone non-command argument")
			}
			paths++
		}
		if strings.Contains(arg, "{id}") {
			if arg != "{id}" || index == 0 {
				return fmt.Errorf("target.register.argv-placeholder: {id} must be a standalone non-command argument")
			}
			ids++
		}
	}
	if paths > 1 || ids > 1 || requirePath && paths != 1 || !requirePath && paths != 0 ||
		requireID && ids != 1 || !requireID && ids > 1 {
		return fmt.Errorf("target.register.argv-placeholder: command argv has invalid placeholder count")
	}
	return nil
}

func validRegisterFieldPath(value string) bool {
	if value == "" || strings.TrimSpace(value) != value {
		return false
	}
	for _, part := range strings.Split(value, ".") {
		if !registerFieldPattern.MatchString(part) {
			return false
		}
	}
	return true
}

func validateAggregates(aggregates map[string]Aggregate) error {
	paths := make([]string, 0, len(aggregates))
	for _, name := range slices.Sorted(maps.Keys(aggregates)) {
		aggregate := aggregates[name]
		if !nameutil.IsTargetIdentifier(name) || !validProfileRelativePath(aggregate.File) ||
			!validProfileRelativePath(aggregate.Fragment) || aggregate.Format != "json" ||
			(aggregate.OnEdit != "cede" && aggregate.OnEdit != "restore") || len(aggregate.Containers) == 0 {
			return fmt.Errorf("%s: invalid aggregate declaration", profileInvalidCode)
		}
		seen := make(map[string]bool, len(aggregate.Containers))
		for _, container := range aggregate.Containers {
			if !validAggregateContainerPattern(container) || seen[container] {
				return fmt.Errorf("%s: invalid or duplicate aggregate container", profileInvalidCode)
			}
			seen[container] = true
		}
		for _, prior := range paths {
			if aggregatePathsConflict(prior, aggregate.File) {
				return fmt.Errorf("%s: aggregate files overlap", profileInvalidCode)
			}
		}
		paths = append(paths, aggregate.File)
	}
	return nil
}

func validAggregateContainerPattern(value string) bool {
	if strings.HasSuffix(value, ":*") {
		return nameutil.IsTargetIdentifier(strings.TrimSuffix(value, ":*"))
	}
	return nameutil.IsOwnershipToken(value)
}

func aggregatePathsConflict(left, right string) bool {
	leftParts, rightParts := strings.Split(left, "/"), strings.Split(right, "/")
	limit := min(len(leftParts), len(rightParts))
	for index := range limit {
		leftPart := norm.NFC.String(cases.Fold().String(norm.NFD.String(leftParts[index])))
		rightPart := norm.NFC.String(cases.Fold().String(norm.NFD.String(rightParts[index])))
		if leftPart != rightPart {
			return false
		}
	}
	return true
}

func validateLiteralArgv(argv []string, requireSubject bool) error {
	if len(argv) == 0 {
		return fmt.Errorf("%s: command argv requires a literal command role", profileInvalidCode)
	}
	subjects := 0
	for index, arg := range argv {
		if strings.TrimSpace(arg) == "" || hasControl(arg) {
			return fmt.Errorf("%s: command argv contains an invalid argument", profileInvalidCode)
		}
		if strings.Contains(arg, "{subject}") {
			if arg != "{subject}" || index == 0 {
				return fmt.Errorf("%s: subject must be one standalone non-command argument", profileInvalidCode)
			}
			subjects++
		}
	}
	if requireSubject && subjects != 1 || !requireSubject && subjects != 0 {
		return fmt.Errorf("%s: command argv has an invalid subject argument count", profileInvalidCode)
	}
	return nil
}

func validProfileRelativePath(value string) bool {
	if value == "" || !utf8.ValidString(value) || strings.HasPrefix(value, "/") || strings.Contains(value, "\\") || hasControl(value) {
		return false
	}
	for _, component := range strings.Split(value, "/") {
		if component == "" || component == "." || component == ".." {
			return false
		}
	}
	return true
}
