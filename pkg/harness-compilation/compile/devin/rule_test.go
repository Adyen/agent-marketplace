package devin

import (
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/compile"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"gopkg.in/yaml.v3"
)

const ruleBody = "# Review\n\nRun the tests before you push.\n"

func compileRule(t *testing.T, rule *ir.Rule, opts ...compile.Option) ([]artifact.Artifact, []diag.Diagnostic) {
	t.Helper()
	result, err := compile.Compile(rule, compile.TargetDevin, opts...)
	if err != nil {
		t.Fatalf("compile rule: %v", err)
	}
	return result.Artifacts, result.Diagnostics
}

// ruleFrontmatter parses the artifact's frontmatter with a YAML decoder, so
// assertions read the values Devin would read rather than the rendered bytes.
func ruleFrontmatter(t *testing.T, content string) (map[string]any, string) {
	t.Helper()
	rest, ok := strings.CutPrefix(content, "---\n")
	if !ok {
		t.Fatalf("rule has no frontmatter:\n%s", content)
	}
	// The closing delimiter is a whole line, so a value that ends in "---"
	// does not close the block.
	block, body, ok := strings.Cut(rest, "\n---\n")
	if !ok {
		t.Fatalf("rule frontmatter is not closed:\n%s", content)
	}
	fields := map[string]any{}
	if err := yaml.Unmarshal([]byte(block), &fields); err != nil {
		t.Fatalf("rule frontmatter is not YAML: %v\n%s", err, block)
	}
	return fields, body
}

// spec: harness-compilation/a-rule-without-metadata-is-a-manual-devin-rule
func TestPlainRuleIsManual(t *testing.T) {
	// An extension field named like Devin frontmatter must not change the
	// activation: only the modeled rule fields decide it.
	extensions := map[string]any{"trigger": "always_on", "globs": "**/*"}
	for name, extra := range map[string]map[string]any{"no extension fields": nil, "extension fields": extensions} {
		artifacts, diagnostics := compileRule(t, ir.NewRule("review", "", ruleBody, nil, false, extra, ir.SourceRef{}))
		if len(artifacts) != 1 || artifacts[0].Path != "rules/review.md" {
			t.Fatalf("%s: artifacts = %+v, want only rules/review.md", name, artifacts)
		}
		if want := "---\ntrigger: manual\n---\n" + ruleBody; string(artifacts[0].Bytes) != want {
			t.Errorf("%s: rule content = %q, want %q", name, artifacts[0].Bytes, want)
		}
		if len(diagnostics) != 0 {
			t.Errorf("%s: diagnostics = %+v, want none", name, diagnostics)
		}
	}
}

// spec: harness-compilation/an-always-applied-rule-is-always-on-in-devin
func TestAlwaysApplyRuleIsAlwaysOn(t *testing.T) {
	artifacts, diagnostics := compileRule(t, ir.NewRule("review", "Always apply", ruleBody, []string{"src/**/*.go"}, true, nil, ir.SourceRef{}))
	if len(artifacts) != 1 || len(diagnostics) != 0 {
		t.Fatalf("artifacts = %+v, diagnostics = %+v", artifacts, diagnostics)
	}
	if want := "---\ntrigger: always_on\ndescription: Always apply\n---\n" + ruleBody; string(artifacts[0].Bytes) != want {
		t.Fatalf("rule content = %q, want %q", artifacts[0].Bytes, want)
	}
}

// spec: harness-compilation/a-glob-scoped-rule-keeps-its-globs-in-devin
func TestGlobRuleKeepsItsGlobs(t *testing.T) {
	globs := []string{"**/*.go", "src/**/*.{ts,tsx}"}
	artifacts, diagnostics := compileRule(t, ir.NewRule("review", "Go and TypeScript sources", ruleBody, globs, false, nil, ir.SourceRef{}))
	if len(artifacts) != 1 || len(diagnostics) != 0 {
		t.Fatalf("artifacts = %+v, diagnostics = %+v", artifacts, diagnostics)
	}
	fields, body := ruleFrontmatter(t, string(artifacts[0].Bytes))
	if fields["trigger"] != "glob" || fields["description"] != "Go and TypeScript sources" || len(fields) != 3 {
		t.Fatalf("frontmatter = %v", fields)
	}
	got, ok := fields["globs"].([]any)
	if !ok || len(got) != 2 || got[0] != globs[0] || got[1] != globs[1] {
		t.Fatalf("globs = %#v, want %v", fields["globs"], globs)
	}
	if body != ruleBody {
		t.Fatalf("body = %q, want %q", body, ruleBody)
	}
}

// spec: harness-compilation/a-described-rule-is-applied-by-model-decision-in-devin
func TestDescribedRuleIsModelDecision(t *testing.T) {
	for _, description := range []string{
		"Use for: migrations #1, \"quoted\" & 'single'",
		"true", "123", "null", "*alias", "- item", "---", " padded ", "first line\nsecond line",
	} {
		artifacts, diagnostics := compileRule(t, ir.NewRule("review", description, ruleBody, nil, false, nil, ir.SourceRef{}))
		if len(artifacts) != 1 || len(diagnostics) != 0 {
			t.Fatalf("%q: artifacts = %+v, diagnostics = %+v", description, artifacts, diagnostics)
		}
		fields, body := ruleFrontmatter(t, string(artifacts[0].Bytes))
		if fields["trigger"] != "model_decision" || fields["description"] != description || len(fields) != 2 {
			t.Errorf("%q: frontmatter = %#v", description, fields)
		}
		if body != ruleBody {
			t.Errorf("%q: body = %q, want %q", description, body, ruleBody)
		}
	}
}

// spec: harness-compilation/a-devin-rule-at-machine-scope-is-not-emitted
func TestMachineScopeRuleIsNotEmitted(t *testing.T) {
	rule := ir.NewRule("review", "", ruleBody, nil, true, nil, ir.SourceRef{File: "rules/review.mdc", Line: 1})
	artifacts, diagnostics := compileRule(t, rule, compile.WithScope(compile.ScopeUser))
	if len(artifacts) != 0 {
		t.Fatalf("artifacts = %+v, want none", artifacts)
	}
	if len(diagnostics) != 1 {
		t.Fatalf("diagnostics = %+v, want one", diagnostics)
	}
	got := diagnostics[0]
	if got.Code != "rule.devin.unsupported" || got.Severity != diag.SeverityWarning || got.Resource != "review" || got.Source.File != "rules/review.mdc" {
		t.Fatalf("diagnostic = %+v", got)
	}
}
