package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/semver"
)

var goPatchVersionPattern = regexp.MustCompile(`^1\.[0-9]+\.[0-9]+$`)

type goPinRule struct {
	relPath       string
	expectedCount int
	pattern       func(version string) string
	replacement   func(version string) string
}

// goPinRules lists every repository file that pins the exact Go patch version
// alongside go.mod. Keep this list aligned with container-check and site tests;
// TestRepoGoPinsMatchGoMod verifies every rule against the live repository.
var goPinRules = []goPinRule{
	{
		relPath:       "go.mod",
		expectedCount: 1,
		pattern:       goDirectivePattern,
		replacement:   func(v string) string { return "go " + v },
	},
	{
		relPath:       "e2e/go.mod",
		expectedCount: 1,
		pattern:       goDirectivePattern,
		replacement:   func(v string) string { return "go " + v },
	},
	{
		relPath:       "go.work",
		expectedCount: 1,
		pattern:       goDirectivePattern,
		replacement:   func(v string) string { return "go " + v },
	},
	{
		relPath:       "Dockerfile.marketplace",
		expectedCount: 1,
		pattern:       func(v string) string { return `ARG GO_BUILD_IMAGE=golang:` + regexp.QuoteMeta(v) + `-bookworm` },
		replacement:   func(v string) string { return "ARG GO_BUILD_IMAGE=golang:" + v + "-bookworm" },
	},
	{
		relPath:       "Makefile",
		expectedCount: 3,
		pattern:       func(v string) string { return `golang:` + regexp.QuoteMeta(v) + `-bookworm` },
		replacement:   func(v string) string { return "golang:" + v + "-bookworm" },
	},
	{
		relPath:       "compose.yaml",
		expectedCount: 1,
		pattern:       func(v string) string { return `golang:` + regexp.QuoteMeta(v) + `-bookworm` },
		replacement:   func(v string) string { return "golang:" + v + "-bookworm" },
	},
	{
		relPath:       "deploy/compose/postgres-s3/compose.yaml",
		expectedCount: 1,
		pattern:       func(v string) string { return `golang:` + regexp.QuoteMeta(v) + `-bookworm` },
		replacement:   func(v string) string { return "golang:" + v + "-bookworm" },
	},
	{
		relPath:       "deploy/compose/postgres-s3/.env.example",
		expectedCount: 1,
		pattern:       func(v string) string { return `golang:` + regexp.QuoteMeta(v) + `-bookworm` },
		replacement:   func(v string) string { return "golang:" + v + "-bookworm" },
	},
	{
		relPath:       "scripts/security-race.sh",
		expectedCount: 1,
		pattern:       func(v string) string { return `with Go ` + regexp.QuoteMeta(v) + ` and CGO_ENABLED=1` },
		replacement:   func(v string) string { return "with Go " + v + " and CGO_ENABLED=1" },
	},
	{
		relPath:       "site/docs/install.md",
		expectedCount: 2,
		pattern:       func(v string) string { return `Go ` + regexp.QuoteMeta(v) + ` or newer` },
		replacement:   func(v string) string { return "Go " + v + " or newer" },
	},
	{
		relPath:       "site/docs/quick-start.md",
		expectedCount: 1,
		pattern:       func(v string) string { return `Go ` + regexp.QuoteMeta(v) + ` or newer` },
		replacement:   func(v string) string { return "Go " + v + " or newer" },
	},
	{
		relPath:       "site/tests/public-site.test.ts",
		expectedCount: 1,
		pattern:       func(v string) string { return `'Go ` + regexp.QuoteMeta(v) + `'` },
		replacement:   func(v string) string { return "'Go " + v + "'" },
	},
}

func goDirectivePattern(version string) string {
	return `(?m)^go ` + regexp.QuoteMeta(version) + `$`
}

// checkNoSymlinkPath verifies that every parent segment of relPath is a real
// directory (not a symlink) inside rootFS and that relPath itself is a regular file.
func checkNoSymlinkPath(rootFS *os.Root, relPath string) (os.FileInfo, error) {
	parts := strings.Split(relPath, "/")
	for i := 1; i < len(parts); i++ {
		dir := strings.Join(parts[:i], "/")
		info, err := rootFS.Lstat(dir)
		if err != nil {
			return nil, fmt.Errorf("stat %s: %w", dir, err)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("%s: not a real directory", dir)
		}
	}
	info, err := rootFS.Lstat(relPath)
	if err != nil {
		return nil, fmt.Errorf("stat %s: %w", relPath, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: not a regular file", relPath)
	}
	return info, nil
}

// readRegularFile opens relPath within rootFS, confirms the opened descriptor
// matches the non-symlink Lstat identity, and returns its bytes and FileInfo.
func readRegularFile(rootFS *os.Root, relPath string) ([]byte, os.FileInfo, error) {
	lstatInfo, err := checkNoSymlinkPath(rootFS, relPath)
	if err != nil {
		return nil, nil, err
	}
	f, err := rootFS.Open(relPath)
	if err != nil {
		return nil, nil, fmt.Errorf("open %s: %w", relPath, err)
	}
	statInfo, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, fmt.Errorf("fstat %s: %w", relPath, err)
	}
	if !statInfo.Mode().IsRegular() || !os.SameFile(lstatInfo, statInfo) {
		_ = f.Close()
		return nil, nil, fmt.Errorf("%s: file changed during open", relPath)
	}
	data, err := io.ReadAll(f)
	closeErr := f.Close()
	if err != nil {
		return nil, nil, errors.Join(fmt.Errorf("read %s: %w", relPath, err), closeErr)
	}
	if closeErr != nil {
		return nil, nil, fmt.Errorf("close %s: %w", relPath, closeErr)
	}
	return data, statInfo, nil
}

func stageTempFile(rootFS *os.Root, relPath string, data []byte, perm os.FileMode) (string, error) {
	var randBytes [8]byte
	if _, err := rand.Read(randBytes[:]); err != nil {
		return "", fmt.Errorf("generate temp suffix for %s: %w", relPath, err)
	}
	name := fmt.Sprintf(".govulnfix-%s-%s.tmp", path.Base(relPath), hex.EncodeToString(randBytes[:]))
	dir := path.Dir(relPath)
	tmpRel := name
	if dir != "." {
		tmpRel = dir + "/" + name
	}

	f, err := rootFS.OpenFile(tmpRel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return "", fmt.Errorf("stage %s: %w", relPath, err)
	}
	writeErr := writeAll(f, data)
	var chmodErr error
	if writeErr == nil {
		chmodErr = f.Chmod(perm)
	}
	closeErr := f.Close()
	if err := errors.Join(writeErr, chmodErr, closeErr); err != nil {
		_ = rootFS.Remove(tmpRel)
		return "", fmt.Errorf("stage %s: %w", relPath, err)
	}
	return tmpRel, nil
}

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}

// readGoModInfo reads the root module path and Go directive from <root>/go.mod.
func readGoModInfo(root string) (modulePath, goVersion string, retErr error) {
	rootFS, err := os.OpenRoot(root)
	if err != nil {
		return "", "", fmt.Errorf("open root %s: %w", root, err)
	}
	defer func() {
		if closeErr := rootFS.Close(); closeErr != nil {
			retErr = errors.Join(retErr, fmt.Errorf("close root %s: %w", root, closeErr))
		}
	}()

	data, _, err := readRegularFile(rootFS, "go.mod")
	if err != nil {
		return "", "", fmt.Errorf("read go.mod: %w", err)
	}
	f, err := modfile.ParseLax("go.mod", data, nil)
	if err != nil {
		return "", "", fmt.Errorf("parse go.mod: %w", err)
	}
	if f.Module == nil || f.Module.Mod.Path == "" {
		return "", "", fmt.Errorf("parse go.mod: missing module directive")
	}
	if f.Go == nil || f.Go.Version == "" {
		return "", "", fmt.Errorf("parse go.mod: missing go directive")
	}
	return f.Module.Mod.Path, f.Go.Version, nil
}

// normalizeGoVersion converts a govulncheck/OSV stdlib version such as
// "v1.27.5", "go1.27.5", or "1.27.5" into a canonical three-part patch string.
func normalizeGoVersion(raw string) (string, bool) {
	v := strings.TrimSpace(raw)
	v = strings.TrimPrefix(v, "go")
	v = strings.TrimPrefix(v, "v")
	if !goPatchVersionPattern.MatchString(v) {
		return "", false
	}
	if !semver.IsValid("v" + v) {
		return "", false
	}
	return v, true
}

type plannedWrite struct {
	relPath  string
	tmpRel   string
	origData []byte
	data     []byte
	perm     os.FileMode
	readInfo os.FileInfo
}

// validateGoPins checks that every file in goPinRules contains the exact
// expected number of matches for currentVersion.
func validateGoPins(root, currentVersion string) (retErr error) {
	if _, ok := normalizeGoVersion(currentVersion); !ok {
		return fmt.Errorf("invalid current Go patch version %q", currentVersion)
	}
	rootFS, err := os.OpenRoot(root)
	if err != nil {
		return fmt.Errorf("open root %s: %w", root, err)
	}
	defer func() {
		if closeErr := rootFS.Close(); closeErr != nil {
			retErr = errors.Join(retErr, fmt.Errorf("close root %s: %w", root, closeErr))
		}
	}()

	for _, rule := range goPinRules {
		data, _, err := readRegularFile(rootFS, rule.relPath)
		if err != nil {
			return fmt.Errorf("read %s: %w", rule.relPath, err)
		}
		re, err := regexp.Compile(rule.pattern(currentVersion))
		if err != nil {
			return fmt.Errorf("compile pattern for %s: %w", rule.relPath, err)
		}
		if got := len(re.FindAllIndex(data, -1)); got != rule.expectedCount {
			return fmt.Errorf("%s: found %d matches for Go %s, want %d", rule.relPath, got, currentVersion, rule.expectedCount)
		}
	}
	return nil
}

// applyGoPatchBump updates every pinned Go patch version across goPinRules.
// All reads and writes are anchored inside root via os.Root, staged before
// publish, and rolled back if any publish rename fails.
func applyGoPatchBump(root, fromVersion, toVersion string) ([]string, error) {
	return applyGoPatchBumpWith(root, fromVersion, toVersion, nil)
}

func applyGoPatchBumpWith(
	root, fromVersion, toVersion string,
	renameFn func(rootFS *os.Root, oldname, newname string) error,
) (changed []string, retErr error) {
	from, ok := normalizeGoVersion(fromVersion)
	if !ok {
		return nil, fmt.Errorf("invalid source Go patch version %q", fromVersion)
	}
	to, ok := normalizeGoVersion(toVersion)
	if !ok {
		return nil, fmt.Errorf("invalid target Go patch version %q", toVersion)
	}
	if semver.MajorMinor("v"+from) != semver.MajorMinor("v"+to) {
		return nil, fmt.Errorf("refusing cross-minor Go bump %s -> %s", from, to)
	}
	if semver.Compare("v"+to, "v"+from) <= 0 {
		return nil, fmt.Errorf("target Go version %s is not newer than %s", to, from)
	}

	rootFS, err := os.OpenRoot(root)
	if err != nil {
		return nil, fmt.Errorf("open root %s: %w", root, err)
	}
	defer func() {
		if closeErr := rootFS.Close(); closeErr != nil {
			retErr = errors.Join(retErr, fmt.Errorf("close root %s: %w", root, closeErr))
		}
	}()

	if renameFn == nil {
		renameFn = func(r *os.Root, oldname, newname string) error {
			return r.Rename(oldname, newname)
		}
	}

	writes := make([]plannedWrite, 0, len(goPinRules))
	changed = make([]string, 0, len(goPinRules))
	for _, rule := range goPinRules {
		data, info, err := readRegularFile(rootFS, rule.relPath)
		if err != nil {
			return nil, err
		}
		re, err := regexp.Compile(rule.pattern(from))
		if err != nil {
			return nil, fmt.Errorf("compile pattern for %s: %w", rule.relPath, err)
		}
		matches := re.FindAllIndex(data, -1)
		if len(matches) != rule.expectedCount {
			return nil, fmt.Errorf("%s: found %d matches for Go %s, want %d", rule.relPath, len(matches), from, rule.expectedCount)
		}
		updated := re.ReplaceAllLiteral(data, []byte(rule.replacement(to)))
		writes = append(writes, plannedWrite{
			relPath:  rule.relPath,
			origData: data,
			data:     updated,
			perm:     info.Mode().Perm(),
			readInfo: info,
		})
		changed = append(changed, rule.relPath)
	}

	for i := range writes {
		tmpRel, err := stageTempFile(rootFS, writes[i].relPath, writes[i].data, writes[i].perm)
		if err != nil {
			var cleanupErr error
			for j := 0; j < i; j++ {
				if rmErr := rootFS.Remove(writes[j].tmpRel); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
					cleanupErr = errors.Join(cleanupErr, rmErr)
				}
			}
			return nil, errors.Join(err, cleanupErr)
		}
		writes[i].tmpRel = tmpRel
	}

	for i := range writes {
		w := writes[i]
		curInfo, err := checkNoSymlinkPath(rootFS, w.relPath)
		if err == nil && !os.SameFile(w.readInfo, curInfo) {
			err = fmt.Errorf("%s: file changed before publish", w.relPath)
		}
		if err == nil {
			if renameErr := renameFn(rootFS, w.tmpRel, w.relPath); renameErr != nil {
				err = fmt.Errorf("publish %s: %w", w.relPath, renameErr)
			}
		}
		if err != nil {
			var rollbackErr error
			for j := i; j < len(writes); j++ {
				if rmErr := rootFS.Remove(writes[j].tmpRel); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
					rollbackErr = errors.Join(rollbackErr, fmt.Errorf("remove staged %s: %w", writes[j].tmpRel, rmErr))
				}
			}
			for k := i - 1; k >= 0; k-- {
				rb := writes[k]
				rbTmp, stageErr := stageTempFile(rootFS, rb.relPath, rb.origData, rb.perm)
				if stageErr != nil {
					rollbackErr = errors.Join(rollbackErr, fmt.Errorf("rollback stage %s: %w", rb.relPath, stageErr))
					continue
				}
				if renErr := rootFS.Rename(rbTmp, rb.relPath); renErr != nil {
					_ = rootFS.Remove(rbTmp)
					rollbackErr = errors.Join(rollbackErr, fmt.Errorf("rollback publish %s: %w", rb.relPath, renErr))
				}
			}
			return nil, errors.Join(err, rollbackErr)
		}
	}

	return changed, nil
}
