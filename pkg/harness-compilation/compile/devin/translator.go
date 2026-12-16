package devin

import (
	"fmt"
	"log/slog"

	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/compile"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/compile/mapping"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

// Canonical Devin 3000.3 output path conventions, relative to a target root
// (`<repo>/.devin` for project scope, `~/.config/devin` for user scope). They
// are deliberately unexported: they are this package's internal path contract,
// not public API, and no sibling target package exports such constants.
const (
	skillsDir      = "skills"
	subagentsDir   = "agents"
	skillFile      = "SKILL.md"
	subagentSuffix = ".md"
	rulesDir       = "rules"
	ruleSuffix     = ".md"
	projectHooks   = "hooks.v1.json"
	userConfig     = "config.json"
	mcpConfig      = "mcp_config.json"
)

// Compiler is the Devin target compiler. It covers skills and converted
// commands (work package D4), flat custom subagents (D5), command/prompt hook
// fragments (D6), stdio/HTTP MCP server fragments (D7), and project-scope
// rules.
type Compiler struct{}

func init() {
	compile.Register(Compiler{})
}

// Target returns Devin as the compiler's target.
func (Compiler) Target() compile.Target { return mapping.TargetDevin }

// Translate compiles one resource with default options.
func (c Compiler) Translate(r ir.Resource) ([]artifact.Artifact, []diag.Diagnostic, error) {
	return c.TranslateWithOptions(r, compile.Options{})
}

// TranslateWithOptions is option-aware so the per-kind Devin compilers can add
// managed-aggregate and path options without changing the registration surface.
//
// Compile start/completion logging for every target and kind is already emitted
// by compile.Compile, so this translator only logs its own mapping decisions.
func (c Compiler) TranslateWithOptions(r ir.Resource, opts compile.Options) ([]artifact.Artifact, []diag.Diagnostic, error) {
	return compile.GuardNativeCodexTranslation(r, c.Target(), func(r ir.Resource) ([]artifact.Artifact, []diag.Diagnostic, error) {
		return c.translateWithOptions(r, opts)
	})
}

func (Compiler) translateWithOptions(r ir.Resource, opts compile.Options) ([]artifact.Artifact, []diag.Diagnostic, error) {
	kind, name, err := ir.ValidateResource(r)
	if err != nil {
		return nil, nil, err
	}

	switch resource := r.(type) {
	case *ir.Skill:
		return translateSkill(resource, opts)
	case *ir.Command:
		return translateCommand(resource, opts)
	case *ir.Subagent:
		return translateSubagent(resource, opts)
	case *ir.Hook:
		return translateHook(resource, opts)
	case *ir.McpServer:
		return translateMcpServer(resource, opts)
	case *ir.Rule:
		return translateRule(resource, name, opts)
	}

	// D7 removed the transient `compile.devin.resource-pending` scaffold along
	// with its dispatch branch: every marketplace-selectable kind is now
	// compiled above. An unrecognized kind is a programming error, not a loss
	// to report, so it fails the call the way the sibling targets do rather
	// than being silently absorbed by a catch-all warning diagnostic.
	return nil, nil, fmt.Errorf("devin: unsupported resource kind %v (%s)", kind, name)
}

// translateRule compiles a rule to rules/<name>.md, the one-rule-per-file
// layout Devin reads from `.devin/rules`. Activation is declared in `trigger`
// frontmatter and follows the precedence Devin applies to Cursor rules:
// alwaysApply, then globs, then a description the agent decides on. A rule
// with none of them is `manual`, because that is how Devin treats a file
// without frontmatter and installing a rule must not make it always-on.
//
// Devin reads user rules from `~/.devin/rules`, not from the `~/.config/devin`
// root this target writes at user scope, so a user-scope rule would never be
// discovered. It is dropped with a warning instead of being written unread.
func translateRule(rule *ir.Rule, name string, opts compile.Options) ([]artifact.Artifact, []diag.Diagnostic, error) {
	if opts.Scope() == compile.ScopeUser {
		slog.Warn("devin compile rule skipped", "target", mapping.TargetDevin, "resource", name, "scope", compile.ScopeUser, "reason", "user_rules_outside_target_root")
		return nil, []diag.Diagnostic{{
			Code:     diag.CodeRuleDevinUnsupported,
			Severity: diag.SeverityWarning,
			Target:   string(mapping.TargetDevin),
			Resource: name,
			Message:  "Devin reads user rules from ~/.devin/rules, outside the user root this target writes; no rule artifact was emitted",
			Hint:     "Select the rule at repository scope, where it installs to .devin/rules/<name>.md, or place it under ~/.devin/rules by hand",
			Source:   compile.DiagSource(rule.Source),
		}}, nil
	}

	fm := compile.Frontmatter{}
	switch {
	case rule.AlwaysApply:
		fm.Set("trigger", "always_on")
	case len(rule.Globs) > 0:
		fm.Set("trigger", "glob")
	case rule.Description != "":
		fm.Set("trigger", "model_decision")
	default:
		fm.Set("trigger", "manual")
	}
	if rule.Description != "" {
		fm.Set("description", rule.Description)
	}
	if !rule.AlwaysApply && len(rule.Globs) > 0 {
		fm.Set("globs", rule.Globs)
	}
	frontmatter, err := fm.Render()
	if err != nil {
		return nil, nil, fmt.Errorf("devin: render rule frontmatter: %w", err)
	}
	return []artifact.Artifact{{
		Path:  rulesDir + "/" + name + ruleSuffix,
		Bytes: []byte(frontmatter + rule.Body),
	}}, nil, nil
}
