package claude

import (
	"slices"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/compile"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"gopkg.in/yaml.v3"
)

const ruleBody = "# Review\n\nRun the tests before you push.\n"

var ruleScopes = []compile.Scope{compile.ScopeProject, compile.ScopeUser}

func compileRule(t *testing.T, rule *ir.Rule, scope compile.Scope) *compile.Result {
	t.Helper()
	result, err := compile.Compile(rule, compile.TargetClaude, compile.WithScope(scope))
	if err != nil {
		t.Fatalf("%s: compile rule: %v", scope, err)
	}
	if len(result.Artifacts) != 1 || result.Artifacts[0].Path != "rules/review.md" {
		t.Fatalf("%s: artifacts = %+v, want only rules/review.md", scope, result.Artifacts)
	}
	return result
}

// assertPathScoped requires the artifact to be a `paths` list holding exactly
// globs, read through a YAML decoder, followed by the unchanged body.
func assertPathScoped(t *testing.T, scope compile.Scope, content string, globs []string) {
	t.Helper()
	rest, opened := strings.CutPrefix(content, "---\n")
	block, body, closed := strings.Cut(rest, "\n---\n")
	if !opened || !closed {
		t.Fatalf("%s: rule has no closed frontmatter:\n%s", scope, content)
	}
	var fields map[string][]string
	if err := yaml.Unmarshal([]byte(block), &fields); err != nil {
		t.Fatalf("%s: frontmatter is not YAML: %v\n%s", scope, err, block)
	}
	if len(fields) != 1 || !slices.Equal(fields["paths"], globs) {
		t.Fatalf("%s: frontmatter = %v, want only paths %v", scope, fields, globs)
	}
	if body != ruleBody {
		t.Fatalf("%s: body = %q, want %q", scope, body, ruleBody)
	}
}

// spec: harness-compilation/a-glob-scoped-rule-is-path-scoped-in-claude-code
func TestGlobRuleIsPathScoped(t *testing.T) {
	globs := []string{"**/*.go", "src/**/*.{ts,tsx}"}
	for _, scope := range ruleScopes {
		result := compileRule(t, ir.NewRule("review", "", ruleBody, globs, false, nil, ir.SourceRef{}), scope)
		if len(result.Diagnostics) != 0 {
			t.Fatalf("%s: diagnostics = %+v, want none", scope, result.Diagnostics)
		}
		assertPathScoped(t, scope, string(result.Artifacts[0].Bytes), globs)
	}
}

// spec: harness-compilation/a-rule-without-path-scope-is-emitted-as-its-body-for-claude-code
func TestRuleWithoutPathScopeIsItsBody(t *testing.T) {
	cases := []struct {
		name string
		rule *ir.Rule
	}{
		{"plain", ir.NewRule("review", "", ruleBody, nil, false, nil, ir.SourceRef{})},
		{"always with globs", ir.NewRule("review", "", ruleBody, []string{"src/**/*.go"}, true, nil, ir.SourceRef{})},
		{"extension field named paths", ir.NewRule("review", "", ruleBody, nil, false, map[string]any{"paths": []string{"src/**"}}, ir.SourceRef{})},
	}
	for _, tc := range cases {
		for _, scope := range ruleScopes {
			result := compileRule(t, tc.rule, scope)
			if string(result.Artifacts[0].Bytes) != ruleBody {
				t.Errorf("%s at %s scope: rule content = %q, want the body alone", tc.name, scope, result.Artifacts[0].Bytes)
			}
			if len(result.Diagnostics) != 0 {
				t.Errorf("%s at %s scope: diagnostics = %+v, want none", tc.name, scope, result.Diagnostics)
			}
		}
	}
}

// spec: harness-compilation/a-rule-description-is-dropped-for-claude-code-with-a-warning
func TestRuleDescriptionIsDroppedWithWarning(t *testing.T) {
	const description = "Use when writing migrations"
	globs := []string{"db/**/*.sql", "migrations/**"}
	source := ir.SourceRef{File: "rules/review.mdc", Line: 1}
	for _, scope := range ruleScopes {
		described := compileRule(t, ir.NewRule("review", description, ruleBody, nil, false, nil, source), scope)
		if string(described.Artifacts[0].Bytes) != ruleBody {
			t.Fatalf("%s: rule content = %q, want the body alone", scope, described.Artifacts[0].Bytes)
		}
		scoped := compileRule(t, ir.NewRule("review", description, ruleBody, globs, false, nil, source), scope)
		assertPathScoped(t, scope, string(scoped.Artifacts[0].Bytes), globs)

		for name, result := range map[string]*compile.Result{"described": described, "described with globs": scoped} {
			if strings.Contains(string(result.Artifacts[0].Bytes), description) {
				t.Errorf("%s at %s scope: artifact contains the description:\n%s", name, scope, result.Artifacts[0].Bytes)
			}
			if len(result.Diagnostics) != 1 {
				t.Fatalf("%s at %s scope: diagnostics = %+v, want one", name, scope, result.Diagnostics)
			}
			got := result.Diagnostics[0]
			if got.Code != "rule.claude.metadata-dropped" || got.Severity != diag.SeverityWarning || got.Resource != "review" || got.Source.File != "rules/review.mdc" {
				t.Errorf("%s at %s scope: diagnostic = %+v", name, scope, got)
			}
		}
	}
}

// spec: harness-compilation/a-leading-frontmatter-block-in-a-claude-code-rule-body-is-reported
func TestLeadingBodyFrontmatterBlockIsReported(t *testing.T) {
	const blockBody = "---\npaths:\n  - never/**\n---\n# Review\n"
	source := ir.SourceRef{File: "rules/review.md", Line: 1}
	for _, scope := range ruleScopes {
		for _, body := range []string{blockBody, strings.ReplaceAll(blockBody, "\n", "\r\n")} {
			result := compileRule(t, ir.NewRule("review", "", body, nil, false, nil, source), scope)
			if string(result.Artifacts[0].Bytes) != body {
				t.Errorf("%s: rule content = %q, want the body unchanged", scope, result.Artifacts[0].Bytes)
			}
			if len(result.Diagnostics) != 1 {
				t.Fatalf("%s: diagnostics = %+v, want one", scope, result.Diagnostics)
			}
			got := result.Diagnostics[0]
			if got.Code != "rule.claude.body-frontmatter" || got.Severity != diag.SeverityWarning || got.Resource != "review" || got.Source.File != "rules/review.md" {
				t.Errorf("%s: diagnostic = %+v", scope, got)
			}
		}

		// A lone thematic break, a block that is not on the first line, and
		// a body behind emitted `paths` frontmatter are not read as metadata.
		quiet := map[string]*ir.Rule{
			"thematic break":      ir.NewRule("review", "", "---\n# Review\n", nil, false, nil, source),
			"block after text":    ir.NewRule("review", "", "# Review\n---\npaths:\n  - never/**\n---\n", nil, false, nil, source),
			"block behind paths":  ir.NewRule("review", "", blockBody, []string{"src/**"}, false, nil, source),
			"dashes inside words": ir.NewRule("review", "", "----\ntext\n---\n", nil, false, nil, source),
		}
		for name, rule := range quiet {
			if result := compileRule(t, rule, scope); len(result.Diagnostics) != 0 {
				t.Errorf("%s at %s scope: diagnostics = %+v, want none", name, scope, result.Diagnostics)
			}
		}
		behind := compileRule(t, quiet["block behind paths"], scope)
		if want := "---\npaths:\n  - src/**\n---\n" + blockBody; string(behind.Artifacts[0].Bytes) != want {
			t.Errorf("%s: scoped rule content = %q, want %q", scope, behind.Artifacts[0].Bytes, want)
		}
	}
}
