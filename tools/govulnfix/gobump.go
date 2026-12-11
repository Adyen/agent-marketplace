package main

import (
	"fmt"
	"os"
	"path/filepath"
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

// readGoModInfo reads the root module path and Go directive from <root>/go.mod.
func readGoModInfo(root string) (modulePath, goVersion string, err error) {
	p := filepath.Join(root, "go.mod")
	data, err := os.ReadFile(p)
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
	path string
	data []byte
	perm os.FileMode
}

// validateGoPins checks that every file in goPinRules contains the exact
// expected number of matches for currentVersion.
func validateGoPins(root, currentVersion string) error {
	if _, ok := normalizeGoVersion(currentVersion); !ok {
		return fmt.Errorf("invalid current Go patch version %q", currentVersion)
	}
	for _, rule := range goPinRules {
		p := filepath.Join(root, filepath.FromSlash(rule.relPath))
		data, err := os.ReadFile(p)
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
// All files are validated and prepared in memory before any write occurs.
func applyGoPatchBump(root, fromVersion, toVersion string) ([]string, error) {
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

	writes := make([]plannedWrite, 0, len(goPinRules))
	changed := make([]string, 0, len(goPinRules))
	for _, rule := range goPinRules {
		p := filepath.Join(root, filepath.FromSlash(rule.relPath))
		info, err := os.Lstat(p)
		if err != nil {
			return nil, fmt.Errorf("stat %s: %w", rule.relPath, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s: not a regular file", rule.relPath)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", rule.relPath, err)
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
			path: p,
			data: updated,
			perm: info.Mode().Perm(),
		})
		changed = append(changed, rule.relPath)
	}

	for _, w := range writes {
		if err := os.WriteFile(w.path, w.data, w.perm); err != nil {
			return nil, fmt.Errorf("write %s: %w", w.path, err)
		}
	}
	return changed, nil
}
