package bundle

import (
	"fmt"
	"strings"

	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/internal/yamlfm"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

func validatePath(path string) error                 { return yamlfm.ValidatePath("bundle", path) }
func validateKebabName(name string) error            { return yamlfm.ValidateKebabName("bundle", name) }
func toStringSlice(v any) ([]string, error)          { return yamlfm.ToStringSlice(v) }
func toIntPtr(v any) (*int, error)                   { return yamlfm.ToIntPtr(v) }
func skillPermissions(v any) (ir.Permissions, error) { return yamlfm.SkillPermissions(v) }
func extraFields(fm map[string]any, known map[string]bool) map[string]any {
	return yamlfm.ExtraFields(fm, known)
}
func dirName(path string) string { return yamlfm.DirName(path) }

var skillKnownKeys = map[string]bool{
	"name": true, "description": true, "argument-hint": true,
	"model": true, "allowed-tools": true, "permissions": true,
	"triggers": true, "subagent": true, "agent": true,
}

var commandKnownKeys = map[string]bool{
	"name": true, "description": true,
}

var subagentKnownKeys = map[string]bool{
	"name": true, "description": true, "model": true,
	"tools": true, "effort": true, "disallowedTools": true,
	"isolation": true, "max-nesting": true, "maxNesting": true,
}

var ruleKnownKeys = map[string]bool{
	"name": true, "description": true, "globs": true, "alwaysApply": true,
}

func stringValueStrict(v any) (string, error) {
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("value has unsupported type %T", v)
	}
	return s, nil
}

func toToolList(v any) ([]string, error) {
	text, ok := v.(string)
	if !ok {
		return toStringSlice(v)
	}
	tools := make([]string, 0, strings.Count(text, ",")+1)
	depth := 0
	start := 0
	appendTool := func(end int) {
		item := strings.TrimSpace(text[start:end])
		if item != "" {
			tools = append(tools, item)
		}
	}
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '\\':
			i++
			if i >= len(text) {
				return toStringSlice(v)
			}
		case '(':
			depth++
		case ')':
			if depth == 0 {
				return toStringSlice(v)
			}
			depth--
		case ',':
			if depth == 0 {
				appendTool(i)
				start = i + 1
			}
		}
	}
	appendTool(len(text))
	if depth != 0 || len(tools) == 0 {
		return toStringSlice(v)
	}
	return tools, nil
}
