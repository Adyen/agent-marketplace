package dependencytxn

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"github.com/Adyen/agent-marketplace/internal/rootkey"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
)

const maxRegisterInventoryBytes = 2 << 20

type RegisterIntent struct {
	TargetRoot            string                        `json:"target_root"`
	InstallationID        string                        `json:"installation_id"`
	RegistrationID        string                        `json:"registration_id"`
	Transition            string                        `json:"transition"`
	Approval              targetprofile.ApprovalBinding `json:"approval"`
	PreviousPath          string                        `json:"previous_path,omitempty"`
	DesiredPath           string                        `json:"desired_path,omitempty"`
	PreviousGenerationKey string                        `json:"previous_generation_key,omitempty"`
	DesiredGenerationKey  string                        `json:"desired_generation_key,omitempty"`
	ProfileBytes          []byte                        `json:"profile_bytes"`
	KindName              string                        `json:"kind_name"`
	WorkingDirectory      string                        `json:"working_directory"`
	PackageMarketplaceID  string                        `json:"package_marketplace_id"`
	PackageRegistryID     string                        `json:"package_registry_id"`
	PackageKind           string                        `json:"package_kind"`
	PackageName           string                        `json:"package_name"`
	PackageBinding        targetprofile.Binding         `json:"package_binding"`
	Ownership             DesiredFile                   `json:"ownership"`
	ReadAssertions        []ReadAssertion               `json:"read_assertions,omitempty"`
}

type registerBuffer struct {
	bytes.Buffer
	limit int
}

func (buffer *registerBuffer) Write(data []byte) (int, error) {
	if buffer.Len()+len(data) > buffer.limit {
		return 0, fmt.Errorf("target.register.inventory-too-large: inventory output exceeds %d bytes", buffer.limit)
	}
	return buffer.Buffer.Write(data)
}

func CommitRegister(ctx context.Context, stateDir string, intent RegisterIntent, opts ...Option) error {
	cfg := applyOptions(opts)
	prepared, err := prepareStateDir(stateDir)
	if err != nil {
		return err
	}
	if err := validateRegisterIntent(&intent, filepath.Dir(prepared)); err != nil {
		return err
	}
	if err := CheckPending(prepared); err != nil {
		return err
	}
	return withRegisterLocks(ctx, intent, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := CheckPending(prepared); err != nil {
			return err
		}
		if err := ValidateReadAssertions(intent.ReadAssertions); err != nil {
			return err
		}
		state, err := inspectRegisterOwnership(intent)
		if err != nil {
			return err
		}
		ownershipState, err := classifyRegisterOwnership(intent, state)
		if err != nil {
			return err
		}
		current, err := registerInventoryPath(ctx, intent)
		if err != nil {
			return err
		}
		if ownershipState == "desired" && current == intent.DesiredPath {
			return nil
		}
		if intent.Transition == "verify" {
			if current != intent.PreviousPath {
				return fmt.Errorf("target.register.inventory-mismatch: live registration does not match recorded ownership")
			}
			return nil
		}
		if current != intent.PreviousPath {
			if intent.PreviousPath == "" && current != "" {
				return fmt.Errorf("target.register.unowned-collision: registration ID is already present")
			}
			return fmt.Errorf("target.register.inventory-mismatch: live registration does not match recorded ownership")
		}
		if ownershipState != "previous" {
			return fmt.Errorf("target.register.ownership-mismatch: durable ownership does not authorize this transition")
		}
		id, err := randomID()
		if err != nil {
			return err
		}
		j := journal{Version: journalVersion, ID: id, Register: &intent}
		path, err := persistJournal(prepared, &j, cfg.syncDir)
		if err != nil {
			return err
		}
		if err := inject(cfg, FaultPoint{Stage: FaultRegisterBeforeCommand, Index: 0}); err != nil {
			return err
		}
		if err := ValidateReadAssertions(intent.ReadAssertions); err != nil {
			return err
		}
		state, err = inspectRegisterOwnership(intent)
		if err != nil {
			return err
		}
		if _, err := classifyRegisterOwnership(intent, state); err != nil || state.generation != intent.Ownership.Expected ||
			state.mode != intent.Ownership.ExpectedMode {
			if err != nil {
				return err
			}
			return fmt.Errorf("target.register.ownership-mismatch: durable ownership changed before host mutation")
		}
		commandErr := runRegisterTransition(ctx, intent)
		if err := inject(cfg, FaultPoint{Stage: FaultRegisterAfterCommand, Index: 0}); err != nil {
			return err
		}
		return finishRegisterTransition(ctx, path, prepared, j, cfg, commandErr)
	})
}

func ReadPendingRegisterGenerationKeys(stateDir string) ([]string, error) {
	stateDir, err := normalizeDestinationPath(stateDir)
	if err != nil {
		return nil, err
	}
	if err := validateDestinationAncestors(stateDir); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(stateDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	keys := make(map[string]struct{})
	for _, entry := range entries {
		if !isJournalEntry(entry) {
			continue
		}
		j, err := readJournal(filepath.Join(stateDir, entry.Name()))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if j.Register == nil {
			continue
		}
		if j.Register.PreviousGenerationKey != "" {
			keys[j.Register.PreviousGenerationKey] = struct{}{}
		}
		if j.Register.DesiredGenerationKey != "" {
			keys[j.Register.DesiredGenerationKey] = struct{}{}
		}
	}
	out := make([]string, 0, len(keys))
	for key := range keys {
		out = append(out, key)
	}
	sort.Strings(out)
	return out, nil
}

func validateRegisterIntent(intent *RegisterIntent, stateRoot string) error {
	invalid := func(reason string) error {
		return fmt.Errorf("%w: invalid register journal: %s", ErrRecoveryBlocked, reason)
	}
	if intent == nil || !filepath.IsAbs(intent.TargetRoot) || filepath.Clean(intent.TargetRoot) != intent.TargetRoot ||
		intent.TargetRoot != intent.Approval.CanonicalRoot || intent.Approval.CanonicalStateRoot != stateRoot ||
		intent.InstallationID != targetprofile.InstallationID(intent.Approval.Profile.TargetID, intent.TargetRoot, stateRoot) ||
		intent.Approval.StateRootKey != rootkey.ForCanonicalRoot(stateRoot) ||
		targetprofile.ValidateRegistrationID(intent.RegistrationID) != nil {
		return invalid("identity or approved root")
	}
	root, err := fsboundary.OpenCanonicalDir(intent.TargetRoot)
	if err != nil {
		return invalid("target root is not canonical")
	}
	_ = root.Close()
	state, err := fsboundary.OpenCanonicalDir(stateRoot)
	if err != nil {
		return invalid("state root is not canonical")
	}
	_ = state.Close()
	if intent.Approval.Profile.TargetID == "" || len(intent.Approval.CommandRoles) == 0 ||
		!filepath.IsAbs(intent.WorkingDirectory) || filepath.Clean(intent.WorkingDirectory) != intent.WorkingDirectory {
		return invalid("approval binding")
	}
	cwd, err := fsboundary.OpenCanonicalDir(intent.WorkingDirectory)
	if err != nil {
		return invalid("execution directory")
	}
	_ = cwd.Close()
	for _, role := range []string{"inventory", "register", "unregister"} {
		if !slices.Contains(intent.Approval.CommandRoles, role) {
			return invalid("approval roles")
		}
	}
	profile, err := targetprofile.Parse(intent.ProfileBytes, intent.Approval.Profile)
	if err != nil {
		return invalid("profile revision")
	}
	kind, ok := profile.Kinds[intent.KindName]
	if !ok || kind.Deliver != "register" {
		return invalid("profile kind")
	}
	if err := targetprofile.ValidateRegisterKind(profile.Host.Executable, kind); err != nil {
		return invalid("profile commands")
	}
	if intent.PackageKind != intent.Approval.Profile.TargetID+"/"+intent.KindName ||
		intent.PackageBinding.ProfileIdentity != intent.Approval.Profile ||
		intent.PackageBinding.ValidateFor(intent.PackageKind, intent.PackageBinding.PackageContentDigest) != nil ||
		!nameutil.IsPlacePackageName(intent.PackageName) ||
		strings.TrimSpace(intent.PackageMarketplaceID) == "" ||
		strings.TrimSpace(intent.PackageRegistryID) == "" {
		return invalid("package identity")
	}
	for _, assertion := range intent.ReadAssertions {
		if err := validateReadAssertion(assertion); err != nil {
			return invalid("read assertion")
		}
	}
	switch intent.Transition {
	case "install":
		if intent.PreviousPath != "" || intent.PreviousGenerationKey != "" ||
			!registerGenerationPath(stateRoot, intent.DesiredPath, intent.DesiredGenerationKey) {
			return invalid("install state")
		}
	case "upgrade":
		if !registerGenerationPath(stateRoot, intent.PreviousPath, intent.PreviousGenerationKey) ||
			!registerGenerationPath(stateRoot, intent.DesiredPath, intent.DesiredGenerationKey) ||
			intent.PreviousPath == intent.DesiredPath {
			return invalid("upgrade state")
		}
	case "verify":
		if !registerGenerationPath(stateRoot, intent.PreviousPath, intent.PreviousGenerationKey) ||
			intent.PreviousPath != intent.DesiredPath ||
			intent.PreviousGenerationKey != intent.DesiredGenerationKey {
			return invalid("verify state")
		}
	case "unregister", "retire":
		if !registerGenerationPath(stateRoot, intent.PreviousPath, intent.PreviousGenerationKey) ||
			intent.DesiredPath != "" || intent.DesiredGenerationKey != "" {
			return invalid("unregister state")
		}
	default:
		return invalid("transition")
	}
	ownershipPath, err := canonicalDestination(intent.Ownership.Path)
	wantOwnershipPath := filepath.Join(stateRoot, "ownership", rootkey.ForCanonicalRoot(intent.TargetRoot), "state.json")
	if err != nil || ownershipPath != intent.Ownership.Path || intent.Ownership.Path != wantOwnershipPath ||
		intent.Ownership.Delete || intent.Ownership.Mode != 0o600 ||
		intent.Ownership.ExpectedMode != intent.Ownership.ExpectedMode.Perm() ||
		(!intent.Ownership.Expected.Exists && intent.Ownership.ExpectedMode != 0) ||
		validateGeneration(intent.Ownership.Expected) != nil || int64(len(intent.Ownership.Bytes)) > maxDependencyFileSize {
		return invalid("ownership participant")
	}
	desiredRecord, err := validateRegisterOwnershipBytes(intent.Ownership.Bytes, intent.TargetRoot, stateRoot)
	if err != nil {
		return invalid("desired ownership record")
	}
	if err := validateDesiredRegisterInstallation(intent, desiredRecord); err != nil {
		return invalid("desired ownership installation")
	}
	return nil
}

func registerGenerationPath(stateRoot, path, key string) bool {
	return len(key) == 64 && validDigest(key) && filepath.IsAbs(path) &&
		filepath.Clean(path) == path && path == filepath.Join(stateRoot, "packages", key)
}

type registerOwnershipRecord struct {
	Version             int                      `json:"version"`
	CanonicalRoot       string                   `json:"canonical_root"`
	RootKey             string                   `json:"root_key"`
	Generation          uint64                   `json:"generation"`
	UpdatedAt           string                   `json:"updated_at"`
	Files               any                      `json:"files"`
	PlacePackages       any                      `json:"place_packages,omitempty"`
	RegisterPackages    []registerOwnershipEntry `json:"register_packages,omitempty"`
	PlaceDirectories    any                      `json:"place_directories,omitempty"`
	CededProfileEntries any                      `json:"ceded_profile_entries,omitempty"`
	HerdrKeysWarning    bool                     `json:"herdr_keys_warning,omitempty"`
}

type registerOwnershipEntry struct {
	InstallationID string                `json:"installation_id"`
	RegistrationID string                `json:"registration_id"`
	MarketplaceID  string                `json:"marketplace_id"`
	RegistryID     string                `json:"registry_id"`
	Kind           string                `json:"kind"`
	Name           string                `json:"name"`
	Binding        targetprofile.Binding `json:"binding"`
	GenerationKey  string                `json:"generation_key"`
	Path           string                `json:"path"`
}

type registerOwnershipSnapshot struct {
	bytes      []byte
	generation Generation
	mode       os.FileMode
}

func validateRegisterOwnershipBytes(raw []byte, root, stateRoot string) (registerOwnershipRecord, error) {
	var record registerOwnershipRecord
	if err := json.Unmarshal(raw, &record); err != nil || record.Version != 1 ||
		record.CanonicalRoot != root || record.RootKey != rootkey.ForCanonicalRoot(root) ||
		record.Files == nil {
		return registerOwnershipRecord{}, fmt.Errorf("%w: invalid ownership record identity", ErrRecoveryBlocked)
	}
	seen := make(map[string]bool, len(record.RegisterPackages))
	for _, item := range record.RegisterPackages {
		targetID, _, scoped := nameutil.SplitPlaceKind(item.Kind)
		if !scoped || targetID != item.Binding.ProfileIdentity.TargetID ||
			item.InstallationID != targetprofile.InstallationID(targetID, root, stateRoot) ||
			targetprofile.ValidateRegistrationID(item.RegistrationID) != nil ||
			item.MarketplaceID == "" || item.RegistryID == "" || !nameutil.IsPlacePackageName(item.Name) ||
			!registerGenerationPath(stateRoot, item.Path, item.GenerationKey) ||
			item.Binding.ValidateFor(item.Kind, item.Binding.PackageContentDigest) != nil {
			return registerOwnershipRecord{}, fmt.Errorf("%w: invalid register ownership item", ErrRecoveryBlocked)
		}
		if seen[item.RegistrationID] {
			return registerOwnershipRecord{}, fmt.Errorf("%w: duplicate register ownership ID", ErrRecoveryBlocked)
		}
		seen[item.RegistrationID] = true
	}
	return record, nil
}

func validateDesiredRegisterInstallation(intent *RegisterIntent, desired registerOwnershipRecord) error {
	matches := 0
	for _, item := range desired.RegisterPackages {
		if item.RegistrationID != intent.RegistrationID {
			continue
		}
		matches++
		if intent.Transition == "unregister" || intent.Transition == "retire" ||
			item.InstallationID != intent.InstallationID ||
			item.MarketplaceID != intent.PackageMarketplaceID ||
			item.RegistryID != intent.PackageRegistryID || item.Kind != intent.PackageKind ||
			item.Name != intent.PackageName || item.Binding != intent.PackageBinding ||
			item.GenerationKey != intent.DesiredGenerationKey || item.Path != intent.DesiredPath {
			return fmt.Errorf("%w: desired register ownership differs from journal", ErrRecoveryBlocked)
		}
	}
	if intent.Transition == "unregister" || intent.Transition == "retire" {
		if matches != 0 {
			return fmt.Errorf("%w: unregister still contains its ownership item", ErrRecoveryBlocked)
		}
		return nil
	}
	if matches != 1 {
		return fmt.Errorf("%w: desired ownership item is missing", ErrRecoveryBlocked)
	}
	return nil
}

func inspectRegisterOwnership(intent RegisterIntent) (registerOwnershipSnapshot, error) {
	stateRoot := intent.Approval.CanonicalStateRoot
	root, err := fsboundary.OpenCanonicalDir(stateRoot)
	if err != nil {
		return registerOwnershipSnapshot{}, err
	}
	defer func() { _ = root.Close() }()
	rel := filepath.ToSlash(filepath.Join("ownership", rootkey.ForCanonicalRoot(intent.TargetRoot), "state.json"))
	parent, err := root.EnsurePath(filepath.ToSlash(filepath.Dir(rel)))
	if err != nil {
		return registerOwnershipSnapshot{}, err
	}
	_ = parent.Close()
	destination, err := fsboundary.CaptureDestination(root, rel, fsboundary.LinkPolicyRepository)
	if err != nil {
		return registerOwnershipSnapshot{}, err
	}
	defer func() { _ = destination.Close() }()
	if destination.Link() != nil {
		return registerOwnershipSnapshot{}, fmt.Errorf("%w: ownership destination is a symbolic link", ErrUnsafePath)
	}
	if !destination.Exists() {
		return registerOwnershipSnapshot{}, nil
	}
	raw, identity, err := destination.ReadTarget(maxDependencyFileSize)
	if err != nil {
		return registerOwnershipSnapshot{}, err
	}
	return registerOwnershipSnapshot{
		bytes: raw, generation: Generation{Exists: true, Digest: Digest(raw)}, mode: identity.Mode.Perm(),
	}, nil
}

func classifyRegisterOwnership(intent RegisterIntent, state registerOwnershipSnapshot) (string, error) {
	desired := Generation{Exists: true, Digest: Digest(intent.Ownership.Bytes)}
	if state.generation == desired && state.mode == intent.Ownership.Mode {
		if _, err := validateRegisterOwnershipBytes(state.bytes, intent.TargetRoot, intent.Approval.CanonicalStateRoot); err != nil {
			return "", err
		}
		return "desired", nil
	}
	if state.generation != intent.Ownership.Expected ||
		intent.Ownership.Expected.Exists && state.mode != intent.Ownership.ExpectedMode {
		return "", fmt.Errorf("%w: durable ownership generation changed", ErrGenerationConflict)
	}
	if err := validateRegisterOwnershipChange(intent, state.bytes); err != nil {
		return "", err
	}
	return "previous", nil
}

func validateRegisterOwnershipChange(intent RegisterIntent, previousBytes []byte) error {
	var previous registerOwnershipRecord
	if len(previousBytes) != 0 {
		var err error
		previous, err = validateRegisterOwnershipBytes(
			previousBytes, intent.TargetRoot, intent.Approval.CanonicalStateRoot,
		)
		if err != nil {
			return err
		}
	}
	desired, err := validateRegisterOwnershipBytes(
		intent.Ownership.Bytes, intent.TargetRoot, intent.Approval.CanonicalStateRoot,
	)
	if err != nil {
		return err
	}
	oldItem, newItem := findRegisterOwnership(previous.RegisterPackages, intent.RegistrationID),
		findRegisterOwnership(desired.RegisterPackages, intent.RegistrationID)
	if intent.Transition == "install" {
		if oldItem != nil {
			return fmt.Errorf("target.register.unowned-collision: registration ID already has durable ownership")
		}
	} else if oldItem == nil || oldItem.InstallationID != intent.InstallationID ||
		oldItem.MarketplaceID != intent.PackageMarketplaceID || oldItem.RegistryID != intent.PackageRegistryID ||
		oldItem.Kind != intent.PackageKind || oldItem.Name != intent.PackageName ||
		oldItem.Binding.ProfileIdentity != intent.Approval.Profile ||
		oldItem.Path != intent.PreviousPath || oldItem.GenerationKey != intent.PreviousGenerationKey {
		return fmt.Errorf("target.register.ownership-mismatch: previous ownership does not authorize this package")
	}
	if intent.Transition == "unregister" || intent.Transition == "retire" {
		if newItem != nil {
			return fmt.Errorf("%w: desired record retains retired ownership", ErrRecoveryBlocked)
		}
	} else if newItem == nil || newItem.InstallationID != intent.InstallationID ||
		newItem.MarketplaceID != intent.PackageMarketplaceID || newItem.RegistryID != intent.PackageRegistryID ||
		newItem.Kind != intent.PackageKind || newItem.Name != intent.PackageName ||
		newItem.Binding != intent.PackageBinding ||
		newItem.Path != intent.DesiredPath || newItem.GenerationKey != intent.DesiredGenerationKey {
		return fmt.Errorf("%w: desired record does not contain the selected package", ErrRecoveryBlocked)
	}
	unrelatedStateMatches := len(previousBytes) != 0 &&
		sameRegisterOwnerSet(previous.RegisterPackages, desired.RegisterPackages, intent.RegistrationID) &&
		previous.Version == desired.Version && previous.CanonicalRoot == desired.CanonicalRoot &&
		previous.RootKey == desired.RootKey && sameRegisterRecordRemainder(previous, desired)
	if len(previousBytes) == 0 && intent.Transition == "install" {
		unrelatedStateMatches = len(desired.RegisterPackages) == 1
	}
	if !unrelatedStateMatches {
		return fmt.Errorf("%w: ownership update changes unrelated state", ErrRecoveryBlocked)
	}
	return nil
}

func findRegisterOwnership(items []registerOwnershipEntry, id string) *registerOwnershipEntry {
	for index := range items {
		if items[index].RegistrationID == id {
			return &items[index]
		}
	}
	return nil
}

func sameRegisterOwnerSet(previous, desired []registerOwnershipEntry, id string) bool {
	oldOthers := make([]registerOwnershipEntry, 0, len(previous))
	newOthers := make([]registerOwnershipEntry, 0, len(desired))
	for _, item := range previous {
		if item.RegistrationID != id {
			oldOthers = append(oldOthers, item)
		}
	}
	for _, item := range desired {
		if item.RegistrationID != id {
			newOthers = append(newOthers, item)
		}
	}
	return slices.Equal(oldOthers, newOthers)
}

func sameRegisterRecordRemainder(previous, desired registerOwnershipRecord) bool {
	previous.Generation, desired.Generation = 0, 0
	previous.UpdatedAt, desired.UpdatedAt = "", ""
	previous.RegisterPackages, desired.RegisterPackages = nil, nil
	return reflect.DeepEqual(previous, desired)
}

func withRegisterLocks(ctx context.Context, intent RegisterIntent, fn func() error) error {
	paths := []string{intent.TargetRoot, intent.Ownership.Path}
	sort.Strings(paths)
	locks, err := acquireLocks(ctx, paths)
	if err != nil {
		return err
	}
	defer releaseLocks(locks)
	return fn()
}

func registerInventoryPath(ctx context.Context, intent RegisterIntent) (string, error) {
	raw, err := runRegisterHost(ctx, intent, "inventory", "")
	if err != nil {
		return "", fmt.Errorf("target.register.inventory-unavailable: %w", err)
	}
	_, kind, err := registerProfileKind(intent)
	if err != nil {
		return "", err
	}
	entries, err := targetprofile.ParseRegisterInventory(kind.Inventory, raw)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if entry.ID == intent.RegistrationID {
			return entry.Path, nil
		}
	}
	return "", nil
}

func runRegisterTransition(ctx context.Context, intent RegisterIntent) error {
	role := "register"
	path := intent.DesiredPath
	if intent.Transition == "unregister" || intent.Transition == "retire" {
		role = "unregister"
		path = ""
	}
	if role == "register" {
		if err := verifyRegisterGeneration(intent); err != nil {
			return err
		}
	}
	_, err := runRegisterHost(ctx, intent, role, path)
	if err != nil {
		return fmt.Errorf("target.register.command-failed: %w", err)
	}
	return nil
}

func verifyRegisterGeneration(intent RegisterIntent) error {
	if intent.DesiredPath == "" {
		return nil
	}
	unavailable := func(err error) error {
		return fmt.Errorf("target.register.generation-unavailable: %w", err)
	}
	dir, err := fsboundary.OpenCanonicalDir(intent.DesiredPath)
	if err != nil {
		return unavailable(err)
	}
	defer func() { _ = dir.Close() }()
	native, err := dir.NativeRoot()
	if err != nil {
		return unavailable(err)
	}
	defer func() { _ = native.Close() }()
	limits := artifact.DefaultArchiveLimits()
	var files []targetprofile.PackageFile
	var fileCount, payloadBytes int64
	err = fs.WalkDir(native.FS(), ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if name == "." {
			return nil
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			return errors.New("package generation contains a symbolic link")
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return errors.New("package generation contains a non-regular file")
		}
		if fileCount >= limits.MaxTotalFiles {
			return fmt.Errorf("package generation exceeds %d files", limits.MaxTotalFiles)
		}
		fileCount++
		remaining := limits.MaxPayloadBytes - payloadBytes
		data, identity, err := dir.ReadFile(filepath.FromSlash(name), remaining)
		if err != nil {
			return err
		}
		payloadBytes += int64(len(data))
		files = append(files, targetprofile.PackageFile{
			SourcePath: name, DestinationPath: name,
			Mode:  identity.Mode & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky),
			Bytes: data,
		})
		return nil
	})
	if err != nil {
		return unavailable(err)
	}
	binding, err := targetprofile.BuildBinding(intent.Approval.Profile, files)
	if err != nil {
		return unavailable(err)
	}
	if binding.PackageContentDigest != intent.PackageBinding.PackageContentDigest {
		return unavailable(errors.New("package content does not match the journal"))
	}
	return nil
}

func registerProfileKind(intent RegisterIntent) (targetprofile.Profile, targetprofile.Kind, error) {
	profile, err := targetprofile.Parse(intent.ProfileBytes, intent.Approval.Profile)
	if err != nil {
		return targetprofile.Profile{}, targetprofile.Kind{}, err
	}
	kind, ok := profile.Kinds[intent.KindName]
	if !ok || kind.Deliver != "register" {
		return targetprofile.Profile{}, targetprofile.Kind{}, fmt.Errorf("%w: register profile kind is unavailable", ErrRecoveryBlocked)
	}
	return profile, kind, nil
}

func runRegisterHost(ctx context.Context, intent RegisterIntent, role, path string) ([]byte, error) {
	profile, kind, err := registerProfileKind(intent)
	if err != nil {
		return nil, err
	}
	var argv []string
	switch role {
	case "inventory":
		argv = kind.Inventory.Command
	case "register":
		argv = kind.Register
	case "unregister":
		argv = kind.Unregister
	default:
		return nil, fmt.Errorf("%w: invalid register command role", ErrRecoveryBlocked)
	}
	env, err := targetprofile.CurrentApprovalEnvironment(intent.Approval.CanonicalStateRoot)
	if err != nil {
		return nil, err
	}
	env = env.ForProfile(profile)
	root, override, err := targetprofile.ResolvePlaceRoot(profile, intent.Approval.Profile, env)
	if err != nil {
		return nil, err
	}
	if root != intent.Approval.CanonicalRoot || override != intent.Approval.UsedOverride ||
		env.Platform != intent.Approval.OS {
		return nil, fmt.Errorf("target.approval.root-mismatch: current host root does not match register approval")
	}
	if err := targetprofile.RequireApproval(intent.Approval); err != nil {
		return nil, err
	}
	args := make([]string, 0, len(argv)-1)
	for _, arg := range argv[1:] {
		switch arg {
		case "{id}":
			args = append(args, intent.RegistrationID)
		case "{path}":
			args = append(args, path)
		default:
			args = append(args, arg)
		}
	}
	hostCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(hostCtx, intent.Approval.Executable.CanonicalPath, args...)
	cmd.Dir = intent.WorkingDirectory
	cmd.WaitDelay = 2 * time.Second
	if role != "inventory" {
		cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
		if err := cmd.Run(); err != nil {
			return nil, err
		}
		return nil, nil
	}
	output := &registerBuffer{limit: maxRegisterInventoryBytes}
	cmd.Stdout, cmd.Stderr = output, io.Discard
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

func finishRegisterTransition(ctx context.Context, journalPath, stateDir string, j journal, cfg options, commandErr error) error {
	intent := *j.Register
	current, err := registerInventoryPath(ctx, intent)
	if err != nil {
		return err
	}
	if current == intent.DesiredPath {
		if err := commitRegisterOwnership(ctx, intent, cfg); err != nil {
			return err
		}
		return finalizeJournal(journalPath, stateDir, cfg.syncDir)
	}
	if current != intent.PreviousPath {
		return fmt.Errorf("target.register.unexpected-inventory-path: live registration matches neither previous nor desired path")
	}
	if commandErr != nil {
		return commandErr
	}
	return fmt.Errorf("target.register.previous-state-pending: host registration remains at its previous path")
}

func recoverRegisterJournal(ctx context.Context, journalPath, stateDir string, j journal, cfg options) error {
	intent := *j.Register
	return withRegisterLocks(ctx, intent, func() error {
		if _, err := os.Lstat(journalPath); errors.Is(err, os.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
		if err := ValidateReadAssertions(intent.ReadAssertions); err != nil {
			return err
		}
		state, err := inspectRegisterOwnership(intent)
		if err != nil {
			return err
		}
		ownershipState, err := classifyRegisterOwnership(intent, state)
		if err != nil {
			return err
		}
		current, err := registerInventoryPath(ctx, intent)
		if err != nil {
			return err
		}
		if current == intent.DesiredPath {
			if err := commitRegisterOwnership(ctx, intent, cfg); err != nil {
				return err
			}
			return finalizeJournal(journalPath, stateDir, cfg.syncDir)
		}
		if current != intent.PreviousPath {
			return fmt.Errorf("target.register.unexpected-inventory-path: live registration matches neither previous nor desired path")
		}
		if ownershipState != "previous" {
			return fmt.Errorf("target.register.ownership-mismatch: durable ownership cannot authorize a retry")
		}
		if len(intent.ReadAssertions) == 0 {
			return fmt.Errorf("target.register.retry-authority-unavailable: no persisted selection authority")
		}
		if err := ValidateReadAssertions(intent.ReadAssertions); err != nil {
			return err
		}
		if err := inject(cfg, FaultPoint{Stage: FaultRegisterBeforeCommand, Index: 0}); err != nil {
			return err
		}
		state, err = inspectRegisterOwnership(intent)
		if err != nil {
			return err
		}
		if _, err := classifyRegisterOwnership(intent, state); err != nil ||
			state.generation != intent.Ownership.Expected || state.mode != intent.Ownership.ExpectedMode {
			if err != nil {
				return err
			}
			return fmt.Errorf("target.register.ownership-mismatch: durable ownership changed before retry")
		}
		commandErr := runRegisterTransition(ctx, intent)
		if err := inject(cfg, FaultPoint{Stage: FaultRegisterAfterCommand, Index: 0}); err != nil {
			return err
		}
		return finishRegisterTransition(ctx, journalPath, stateDir, j, cfg, commandErr)
	})
}

func commitRegisterOwnership(ctx context.Context, intent RegisterIntent, cfg options) error {
	if err := verifyRegisterGeneration(intent); err != nil {
		return err
	}
	if err := ValidateReadAssertions(intent.ReadAssertions); err != nil {
		return err
	}
	stateRoot := intent.Approval.CanonicalStateRoot
	root, err := fsboundary.OpenCanonicalDir(stateRoot)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	rel := filepath.ToSlash(filepath.Join("ownership", rootkey.ForCanonicalRoot(intent.TargetRoot), "state.json"))
	parent, err := root.EnsurePath(filepath.ToSlash(filepath.Dir(rel)))
	if err != nil {
		return err
	}
	defer func() { _ = parent.Close() }()
	ownerDir, err := root.OpenPath("ownership")
	if err != nil {
		return err
	}
	if err := root.Sync(); err != nil {
		_ = ownerDir.Close()
		return err
	}
	if err := ownerDir.Sync(); err != nil {
		_ = ownerDir.Close()
		return err
	}
	_ = ownerDir.Close()
	destination, err := fsboundary.CaptureDestination(root, rel, fsboundary.LinkPolicyRepository)
	if err != nil {
		return err
	}
	defer func() { _ = destination.Close() }()
	if destination.Link() != nil {
		return fmt.Errorf("%w: ownership destination is a symbolic link", ErrUnsafePath)
	}
	actual, err := readRegisterDestination(destination)
	if err != nil {
		return err
	}
	ownershipState, err := classifyRegisterOwnership(intent, actual)
	if err != nil {
		return err
	}
	if ownershipState == "desired" {
		return syncPlaceDestinationParent(destination, cfg.syncPruneParent)
	}
	if ownershipState != "previous" {
		return ErrGenerationConflict
	}
	staging, err := destination.StagingDir()
	if err != nil {
		return err
	}
	defer func() { _ = staging.Close() }()
	file, name, err := staging.CreateTemp(".register-ownership-*.tmp")
	if err != nil {
		return err
	}
	staged := true
	defer func() {
		if staged {
			_ = staging.Unlink(name)
		}
	}()
	if err := file.Chmod(intent.Ownership.Mode); err != nil {
		_ = file.Close()
		return err
	}
	if _, err := file.Write(intent.Ownership.Bytes); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := inject(cfg, FaultPoint{Stage: FaultBeforePublish, Index: 0, Path: intent.Ownership.Path}); err != nil {
		return err
	}
	if err := destination.Publish(staging, name); err != nil {
		return err
	}
	staged = false
	if err := inject(cfg, FaultPoint{Stage: FaultAfterPublish, Index: 0, Path: intent.Ownership.Path}); err != nil {
		return err
	}
	return nil
}

func readRegisterDestination(destination *fsboundary.Destination) (registerOwnershipSnapshot, error) {
	if !destination.Exists() {
		return registerOwnershipSnapshot{}, nil
	}
	raw, identity, err := destination.ReadTarget(maxDependencyFileSize)
	if err != nil {
		return registerOwnershipSnapshot{}, err
	}
	return registerOwnershipSnapshot{
		bytes: raw, generation: Generation{Exists: true, Digest: Digest(raw)}, mode: identity.Mode.Perm(),
	}, nil
}
