package factory

import (
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"

	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/bundle"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/internal/yamlfm"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

var skillKnownKeys = map[string]bool{
	"name": true, "description": true, "triggers": true,
	"argument-hint": true, "model": true, "allowed-tools": true, "permissions": true,
	"subagent": true, "agent": true,
}

var commandKnownKeys = map[string]bool{
	"name":        true,
	"description": true,
}

var subagentKnownKeys = map[string]bool{
	"name": true, "description": true, "model": true,
	"tools": true, "disallowedTools": true, "reasoningEffort": true,
	"isolation": true, "max-nesting": true, "maxNesting": true,
}

func parseMarkdownResource(src fs.FS, p string) (map[string]any, string, error) {
	if err := validatePath(p); err != nil {
		return nil, "", err
	}
	f, err := src.Open(p)
	if err != nil {
		return nil, "", fmt.Errorf("ingest/factory: open %s: %w", p, err)
	}
	defer func() { _ = f.Close() }()

	fm, body, err := yamlfm.ParseYAMLFrontmatter(f)
	if err != nil {
		return nil, "", fmt.Errorf("ingest/factory: parse frontmatter %s: %w", p, err)
	}
	if fm == nil {
		fm = map[string]any{}
	}
	return fm, body, nil
}

func validatePath(p string) error         { return yamlfm.ValidatePath("ingest/factory", p) }
func validateKebabName(name string) error { return yamlfm.ValidateKebabName("ingest/factory", name) }
func extraFields(fm map[string]any, known map[string]bool) map[string]any {
	return yamlfm.ExtraFields(fm, known)
}
func dirName(p string) string                        { return yamlfm.DirName(p) }
func stringValue(v any) string                       { s, _ := v.(string); return s }
func toIntPtr(v any) (*int, error)                   { return yamlfm.ToIntPtr(v) }
func skillPermissions(v any) (ir.Permissions, error) { return yamlfm.SkillPermissions(v) }
func toStringSlice(v any) ([]string, error)          { return yamlfm.ToStringSlice(v) }
func sourceRef(p string) ir.SourceRef                { return ir.SourceRef{File: p, Line: 1} }

func baseNameWithoutExt(p string) string {
	return strings.TrimSuffix(path.Base(p), ".md")
}

func supportFiles(src fs.FS, root string) ([]string, error) {
	var files []string
	err := fs.WalkDir(src, root, func(current string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if bundle.IsSkillSupportMetadataName(d.Name()) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel := strings.TrimPrefix(current, root+"/")
		if rel == "SKILL.md" {
			return nil
		}
		files = append(files, rel)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}
