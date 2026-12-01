package targetprofile

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"

	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"github.com/Adyen/agent-marketplace/internal/rootkey"
)

// ErrPlaceTargetUnavailable identifies a selected target that cannot be used
// in the current environment without invalidating collection-only selections.
var ErrPlaceTargetUnavailable = errors.New("place target unavailable")

type ApprovalEnvironment struct {
	Platform, Home, XDGConfig, CanonicalStateRoot string
	Override                                      *string
}

type ExecutableBinding struct {
	CanonicalPath string `json:"canonical_path" yaml:"canonical_path"`
	SHA256        string `json:"sha256" yaml:"sha256"`
}

type ApprovalBinding struct {
	OS, CanonicalRoot, CanonicalStateRoot, StateRootKey string
	Profile                                             Identity
	UsedOverride                                        bool
	CommandRoles                                        []string
	Executable                                          ExecutableBinding
}

func CurrentApprovalEnvironment(stateRoot string) (ApprovalEnvironment, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return ApprovalEnvironment{}, fmt.Errorf("resolve home for place approval: %w", err)
	}
	platform := runtime.GOOS
	if platform == "darwin" {
		platform = "macos"
	}
	if platform != "macos" && platform != "linux" {
		return ApprovalEnvironment{}, fmt.Errorf("target.approval.unsupported-platform: %q", platform)
	}
	xdgConfig := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(xdgConfig) {
		xdgConfig = filepath.Join(home, ".config")
	}
	return ApprovalEnvironment{
		Platform: platform, Home: home, XDGConfig: xdgConfig, CanonicalStateRoot: stateRoot,
	}, nil
}

func (environment ApprovalEnvironment) ForProfile(profile Profile) ApprovalEnvironment {
	profileEnvironment := environment
	profileEnvironment.Override = nil
	if key := profile.Roots.User.Override; key != "" {
		if value, exists := os.LookupEnv(key); exists {
			profileEnvironment.Override = &value
		}
	}
	return profileEnvironment
}

func ResolveApprovalBinding(profile Profile, identity Identity, env ApprovalEnvironment) (ApprovalBinding, error) {
	root, usedOverride, err := ResolvePlaceRoot(profile, identity, env)
	if err != nil {
		return ApprovalBinding{}, err
	}
	roles := approvalCommandRoles(profile)
	executable := ExecutableBinding{}
	if len(roles) != 0 {
		executable, err = approvalExecutable(profile.Host.Executable)
		if err != nil {
			return ApprovalBinding{}, err
		}
	}
	return ApprovalBinding{
		OS: env.Platform, Profile: identity, CanonicalRoot: root,
		CanonicalStateRoot: env.CanonicalStateRoot,
		StateRootKey:       rootkey.ForCanonicalRoot(env.CanonicalStateRoot),
		UsedOverride:       usedOverride, CommandRoles: roles, Executable: executable,
	}, nil
}

// ResolvePlaceRoot admits the current canonical target root without resolving a host executable.
func ResolvePlaceRoot(profile Profile, identity Identity, env ApprovalEnvironment) (root string, usedOverride bool, err error) {
	if err := identity.Validate(); err != nil {
		return "", false, err
	}
	if err := validateProfile(profile, identity.TargetID); err != nil {
		return "", false, err
	}
	if (env.Platform != "macos" && env.Platform != "linux") || !slices.Contains(profile.Platforms, env.Platform) {
		return "", false, fmt.Errorf("target.approval.unsupported-platform: %q: %w", env.Platform, ErrPlaceTargetUnavailable)
	}
	if !filepath.IsAbs(env.CanonicalStateRoot) || filepath.Clean(env.CanonicalStateRoot) != env.CanonicalStateRoot {
		return "", false, fmt.Errorf("target.approval.state-root-invalid: state root must be absolute and clean")
	}
	bases, err := approvalBases(profile.Roots.User, env)
	if err != nil {
		return "", false, err
	}
	root, usedOverride, err = approvalRoot(profile.Roots.User, env, bases)
	if err != nil {
		return "", false, err
	}
	return root, usedOverride, nil
}

func (b ApprovalBinding) Match(current ApprovalBinding) error {
	for _, diff := range []struct {
		mismatch          bool
		category, message string
	}{
		{b.OS != current.OS, "os", "approved OS differs from current OS"},
		{b.Profile != current.Profile, "profile-identity", "approved profile identity differs from current identity"},
		{b.CanonicalRoot != current.CanonicalRoot, "root", "approved root differs from current root"},
		{b.UsedOverride != current.UsedOverride, "override", "approved override state differs from current state"},
		{b.CanonicalStateRoot != current.CanonicalStateRoot, "state-root", fmt.Sprintf("expected state root %q, actual state root %q", b.CanonicalStateRoot, current.CanonicalStateRoot)},
		{b.StateRootKey != current.StateRootKey, "state-root-key", "state root keys differ"},
		{!slices.Equal(b.CommandRoles, current.CommandRoles), "command-roles", "approved command roles differ from current roles"},
		{b.Executable != current.Executable, "executable", "approved executable binding differs from current binding"},
	} {
		if diff.mismatch {
			return fmt.Errorf("target.approval.%s-mismatch: %s", diff.category, diff.message)
		}
	}
	return nil
}

func (b ApprovalBinding) VerifyExecutable() error {
	if len(b.CommandRoles) == 0 || b.Executable == (ExecutableBinding{}) {
		return fmt.Errorf("target.approval.no-execution: binding does not authorize execution")
	}
	digest, err := captureExecutableDigest(b.Executable.CanonicalPath)
	if err != nil || digest != b.Executable.SHA256 {
		return fmt.Errorf("target.approval.executable-mismatch: approved executable is missing, changed or not executable")
	}
	return nil
}

func approvalBases(root UserRoot, env ApprovalEnvironment) (map[string]string, error) {
	home, err := canonicalApprovalDirectory(env.Home)
	if err != nil {
		return nil, fmt.Errorf("target.approval.home-invalid: %w", err)
	}
	bases := make(map[string]string, len(root.AllowedBases))
	for _, name := range root.AllowedBases {
		if name == "home" {
			bases[name] = home
			continue
		}
		path := env.XDGConfig
		if path == "" {
			path = filepath.Join(home, ".config")
		}
		if !filepath.IsAbs(path) {
			return nil, fmt.Errorf("target.approval.root-base-invalid: %s: directory must be absolute", name)
		}
		canonical, err := fsboundary.ResolveExistingPrefix(filepath.Clean(path))
		if err != nil {
			return nil, fmt.Errorf("target.approval.root-base-invalid: %s: %w", name, err)
		}
		bases[name] = canonical
	}
	return bases, nil
}

func canonicalApprovalDirectory(path string) (string, error) {
	if path == "" || !filepath.IsAbs(path) {
		return "", errors.New("directory must be absolute")
	}
	dir, err := fsboundary.OpenDir(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	defer func() { _ = dir.Close() }()
	return dir.Path(), nil
}

func approvalRoot(profileRoot UserRoot, env ApprovalEnvironment, bases map[string]string) (string, bool, error) {
	usedOverride := env.Override != nil
	root := ""
	if usedOverride {
		root = *env.Override
		if profileRoot.Override == "" || root == "" || !filepath.IsAbs(root) || filepath.Clean(root) != root {
			return "", false, fmt.Errorf("target.approval.override-invalid: override must be declared, nonempty, absolute and clean")
		}
	} else {
		defaultRoot := profileRoot.Default[env.Platform]
		base := bases[defaultRoot.Base]
		root = filepath.Join(base, defaultRoot.Path)
	}
	contained := false
	for _, base := range bases {
		rel, err := filepath.Rel(base, root)
		contained = contained || err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	if !contained {
		return "", false, fmt.Errorf("target.approval.root-outside-allowed-bases: requested root is not strictly within an allowed base")
	}
	captured, err := fsboundary.OpenCanonicalDir(root)
	if errors.Is(err, fsboundary.ErrNonCanonicalDir) {
		return "", false, fmt.Errorf("target.approval.root-alias: %w", err)
	}
	if err != nil {
		return "", false, fmt.Errorf("target.approval.root-unavailable: %w: %w", err, ErrPlaceTargetUnavailable)
	}
	defer func() { _ = captured.Close() }()
	return root, usedOverride, nil
}

func approvalCommandRoles(profile Profile) []string {
	roles := make([]string, 0, len(profile.Checks)+4)
	if profile.Host.VersionProbe != nil {
		roles = append(roles, "version_probe")
	}
	if hasRegisterKinds(profile.Kinds) {
		roles = append(roles, "inventory", "register", "unregister")
	}
	checks := make([]string, 0, len(profile.Checks))
	for name := range profile.Checks {
		checks = append(checks, name)
	}
	roles = append(roles, checks...)
	start := 0
	if profile.Host.VersionProbe != nil {
		start = 1
	}
	sort.Strings(roles[start:])
	return roles
}

func approvalExecutable(command string) (ExecutableBinding, error) {
	located, err := exec.LookPath(command)
	if err != nil || !filepath.IsAbs(located) {
		return ExecutableBinding{}, fmt.Errorf("target.approval.executable-unavailable: declared executable must resolve to an absolute path: %w", ErrPlaceTargetUnavailable)
	}
	canonical, err := filepath.EvalSymlinks(located)
	if err != nil || !filepath.IsAbs(canonical) || filepath.Clean(canonical) != canonical {
		return ExecutableBinding{}, fmt.Errorf("target.approval.executable-unavailable: declared executable has no canonical absolute path: %w", ErrPlaceTargetUnavailable)
	}
	digest, err := captureExecutableDigest(canonical)
	if err != nil {
		if executableCaptureUnavailable(err) {
			return ExecutableBinding{}, fmt.Errorf("target.approval.executable-unavailable: %w: %w", ErrPlaceTargetUnavailable, err)
		}
		return ExecutableBinding{}, fmt.Errorf("target.approval.executable-invalid: declared executable is not a readable regular executable: %w", err)
	}
	return ExecutableBinding{CanonicalPath: canonical, SHA256: digest}, nil
}

// A read failure can be joined with a revalidation failure. A collection may
// skip the host only if every cause is an ordinary availability error.
func executableCaptureUnavailable(err error) bool {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, cause := range joined.Unwrap() {
			if !executableCaptureUnavailable(cause) {
				return false
			}
		}
		return len(joined.Unwrap()) != 0
	}
	if cause := errors.Unwrap(err); cause != nil {
		return executableCaptureUnavailable(cause)
	}
	return errors.Is(err, fs.ErrPermission) || errors.Is(err, fs.ErrNotExist)
}

func captureExecutableDigest(path string) (string, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", errors.New("executable path is not canonical")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if resolved != path {
		return "", errors.New("executable path is no longer canonical")
	}
	parentPath := filepath.Dir(path)
	parent, err := fsboundary.OpenDir(parentPath)
	if err != nil {
		return "", err
	}
	defer func() { _ = parent.Close() }()
	if parent.Path() != parentPath {
		return "", errors.New("executable parent is not canonical")
	}
	destination, err := fsboundary.CaptureDestination(parent, filepath.Base(path), fsboundary.LinkPolicyUser)
	if err != nil {
		return "", err
	}
	defer func() { _ = destination.Close() }()
	mode := destination.Identity().Mode
	if !destination.Exists() {
		return "", fs.ErrNotExist
	}
	if destination.Path() != path || !mode.IsRegular() || mode.Perm()&0o111 == 0 {
		return "", errors.New("executable is not a regular executable file")
	}
	hash := sha256.New()
	if err := destination.ReadTargetWith(func(reader io.Reader) error {
		_, err := io.Copy(hash, reader)
		return err
	}); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(hash.Sum(nil)), nil
}
