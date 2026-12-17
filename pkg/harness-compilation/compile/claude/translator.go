package claude

import (
	"fmt"
	"strings"

	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/compile"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/compile/mapping"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/hookpolicy"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/toolpolicy"
)

func init() {
	compile.Register(&claudeCompiler{})
}

// claudeCompiler is a near-identity passthrough translator for Claude Code.
// Skills, commands, subagents, hooks and MCP servers pass through with minimal
// transformation; rules are rewritten to Claude Code's rule frontmatter.
type claudeCompiler struct{}

func (c *claudeCompiler) Target() mapping.Target {
	return mapping.TargetClaude
}

func (c *claudeCompiler) Translate(r ir.Resource) ([]artifact.Artifact, []diag.Diagnostic, error) {
	return c.TranslateWithOptions(r, compile.Options{})
}

func (c *claudeCompiler) TranslateWithOptions(r ir.Resource, opts compile.Options) ([]artifact.Artifact, []diag.Diagnostic, error) {
	switch r.Kind() {
	case ir.KindSkill:
		return c.translateSkill(r.(*ir.Skill), opts)
	case ir.KindCommand:
		return c.translateCommand(r.(*ir.Command))
	case ir.KindSubagent:
		return c.translateSubagent(r.(*ir.Subagent), opts)
	case ir.KindHook:
		return c.translateHook(r.(*ir.Hook), opts)
	case ir.KindMcpServer:
		return c.translateMcpServer(r.(*ir.McpServer), opts)
	case ir.KindRule:
		return c.translateRule(r.(*ir.Rule))
	default:
		return nil, nil, fmt.Errorf("claude: unsupported resource kind %v", r.Kind())
	}
}

// translateRule compiles a rule to rules/<name>.md. Claude Code loads a rule
// without frontmatter in every session and scopes one to matching files
// through `paths`, so globs are the only rule metadata it can carry. A rule
// that always applies is emitted without `paths` even when it has globs.
//
// A body emitted alone is the whole file, so a body that opens with a `---`
// block is read by Claude Code as frontmatter and can scope or hide the rule.
// The body is still emitted unchanged, because rewriting it would change the
// rule text, and the block is reported.
func (c *claudeCompiler) translateRule(r *ir.Rule) ([]artifact.Artifact, []diag.Diagnostic, error) {
	var diags []diag.Diagnostic
	if r.Description != "" {
		diags = append(diags, diag.Diagnostic{
			Code:     diag.CodeRuleClaudeMetadataDropped,
			Severity: diag.SeverityWarning,
			Target:   string(mapping.TargetClaude),
			Resource: r.Name(),
			Message:  "Claude Code rules have no description field; the rule description was dropped",
			Hint:     "Claude Code loads a rule in every session unless globs scope it to matching files; it cannot apply a rule by description",
			Source:   compile.DiagSource(r.Source),
		})
	}

	content := r.Body
	if len(r.Globs) > 0 && !r.AlwaysApply {
		fm := compile.Frontmatter{}
		fm.Set("paths", r.Globs)
		frontmatter, err := fm.Render()
		if err != nil {
			return nil, nil, fmt.Errorf("claude: render rule frontmatter: %w", err)
		}
		content = frontmatter + r.Body
	} else if opensWithFrontmatterBlock(r.Body) {
		diags = append(diags, diag.Diagnostic{
			Code:     diag.CodeRuleClaudeBodyFrontmatter,
			Severity: diag.SeverityWarning,
			Target:   string(mapping.TargetClaude),
			Resource: r.Name(),
			Message:  "The rule body starts with a `---` block, which Claude Code reads as rule frontmatter instead of rule text",
			Hint:     "Start the body with text to keep the rule loaded in every session, or scope it with `globs` in a .mdc rule that does not set `alwaysApply: true`. A `paths` entry in the block limits when Claude Code loads the rule",
			Source:   compile.DiagSource(r.Source),
		})
	}
	return []artifact.Artifact{{
		Path:  fmt.Sprintf("rules/%s.md", r.Name()),
		Bytes: []byte(content),
	}}, diags, nil
}

// opensWithFrontmatterBlock reports whether body's first line is `---` and a
// later `---` line closes it, the shape a Markdown frontmatter reader takes
// for metadata. A lone leading `---` is a thematic break, not a block.
func opensWithFrontmatterBlock(body string) bool {
	first, rest, found := strings.Cut(body, "\n")
	if !found || strings.TrimRight(first, " \t\r") != "---" {
		return false
	}
	for line := range strings.SplitSeq(rest, "\n") {
		if strings.TrimRight(line, " \t\r") == "---" {
			return true
		}
	}
	return false
}

func (c *claudeCompiler) translateSkill(s *ir.Skill, opts compile.Options) ([]artifact.Artifact, []diag.Diagnostic, error) {
	selection, modelDiags, err := compile.SkillModel(s, mapping.TargetClaude, opts)
	if err != nil {
		return nil, nil, err
	}
	extra, controlDiags := compile.ClaudeExtraWithNativeControls(ir.KindSkill, s.Extra, s.Ext.Claude, mapping.TargetClaude, s.Name(), s.Source)
	return compile.RenderSkillArtifact(s, compile.SkillRenderConfig{
		Target:             mapping.TargetClaude,
		PathPrefix:         "skills/",
		Model:              selection.Model,
		UseCustomModel:     true,
		PreApprovalTools:   true,
		Extra:              extra,
		UseModelExtraKeys:  true,
		InitialDiagnostics: append(modelDiags, controlDiags...),
	})
}

func (c *claudeCompiler) translateCommand(cmd *ir.Command) ([]artifact.Artifact, []diag.Diagnostic, error) {
	extra, toolDiags := compile.PreApprovalCommandExtra(cmd, mapping.TargetClaude)
	extra, controlDiags := compile.ClaudeExtraWithNativeControls(ir.KindCommand, extra, cmd.Ext.Claude, mapping.TargetClaude, cmd.Name(), cmd.Source)
	extraKeys, diags := compile.ExtraKeys(extra, compile.PresentFields(map[string]bool{"name": true, "description": cmd.Description != ""}), mapping.TargetClaude, cmd.Name(), diag.SourceRef(cmd.Source))
	diags = append(append(toolDiags, controlDiags...), diags...)
	if len(extraKeys) == 0 && cmd.Description == "" {
		return []artifact.Artifact{{Path: fmt.Sprintf("commands/%s.md", cmd.Name()), Bytes: []byte(cmd.Body)}}, diags, nil
	}
	fm := compile.Frontmatter{}
	fm.Set("name", cmd.Name())
	if cmd.Description != "" {
		fm.Set("description", cmd.Description)
	}
	for _, key := range extraKeys {
		fm.Set(key, extra[key])
	}
	frontmatter, err := fm.Render()
	if err != nil {
		return nil, nil, fmt.Errorf("claude: render command frontmatter: %w", err)
	}
	return []artifact.Artifact{{Path: fmt.Sprintf("commands/%s.md", cmd.Name()), Bytes: []byte(frontmatter + cmd.Body)}}, diags, nil
}

func (c *claudeCompiler) translateSubagent(s *ir.Subagent, opts compile.Options) ([]artifact.Artifact, []diag.Diagnostic, error) {
	selection, modelDiags, err := compile.SubagentModel(s, mapping.TargetClaude, opts)
	if err != nil {
		return nil, nil, err
	}
	model, effort := selection.Model, selection.Effort
	tools := s.Tools
	var diags []diag.Diagnostic
	if source := mapping.Target(s.ToolSource); source != "" && source != mapping.TargetClaude {
		// A foreign-harness tool list is re-emitted with Claude catalog
		// names; a name no Claude tool covers suppresses the artifact
		// rather than emitting an unenforced restriction (design D5).
		emitted, uncovered, toolErr := toolpolicy.TranslateToolList(source, mapping.TargetClaude, toolpolicy.SurfaceSubagentTools, s.Tools, opts.ToolOverride())
		if toolErr != nil {
			return nil, nil, fmt.Errorf("claude: translate subagent tools: %w", toolErr)
		}
		tools = emitted
		if s.Tools != nil && tools == nil {
			tools = []string{}
		}
		for range uncovered {
			diags = append(diags, diag.Diagnostic{
				Code:     diag.CodeSubagentClaudeToolUnknown,
				Severity: diag.SeverityError,
				Target:   string(mapping.TargetClaude),
				Resource: s.Name(),
				Message:  "Claude cannot map an explicit subagent tool; artifact suppressed",
				Hint:     "Use a tool name the Claude tool catalog covers or remove the restriction explicitly",
				Source:   diag.SourceRef(s.Source),
			})
		}
		if len(uncovered) > 0 {
			return nil, append(modelDiags, diags...), nil
		}
	}
	isolation := s.Isolation
	if sidecar := s.Ext.Claude; sidecar != nil {
		if !compile.SidecarToolsWithinCanonical(mapping.TargetClaude, tools, sidecar.Tools, mapping.TargetClaude, opts.ToolOverride()) {
			return nil, append(modelDiags, diag.Diagnostic{
				Code:     diag.CodeSubagentSecurityRestrictionUnsupported,
				Severity: diag.SeverityError,
				Target:   string(mapping.TargetClaude),
				Resource: s.Name(),
				Message:  "A preserved Claude tool list grants tools the canonical subagent does not; subagent suppressed",
				Hint:     "Remove the preserved sidecar or align it with the canonical tool list",
				Source:   compile.DiagSource(s.Source),
			}), nil
		}
		if sidecar.Tools != nil {
			tools = sidecar.Tools
		}
		if sidecar.Isolation != "" {
			isolation = sidecar.Isolation
		}
	}

	// Build frontmatter
	fm := compile.Frontmatter{}
	fm.Set("name", s.Name())
	fm.Set("description", s.Description)
	if model != "" {
		fm.Set("model", model)
	}
	if tools != nil {
		fm.Set("tools", tools)
	}
	if effort != "" {
		fm.Set("effort", effort)
	}
	if len(s.DisallowedTools) > 0 {
		fm.Set("disallowedTools", s.DisallowedTools)
	}
	if isolation != "" {
		fm.Set("isolation", isolation)
	}
	if s.MaxNesting != nil {
		fm.Set("max-nesting", *s.MaxNesting)
	}
	extra, controlDiags := compile.ClaudeExtraWithNativeControls(ir.KindSubagent, s.Extra, s.Ext.Claude, mapping.TargetClaude, s.Name(), s.Source)
	if compile.SubagentReadOnly(s) && !compile.HasReadOnlyClaudeMode(extra) {
		extra = compile.WithExtraKey(extra, "permissionMode", "plan")
	}
	diags = append(diags, controlDiags...)
	extraKeys, extraDiags := compile.ModelExtraKeys(extra, compile.PresentFields(map[string]bool{
		"name": true, "description": true, "model": model != "", "tools": tools != nil,
		"effort": effort != "", "disallowedTools": len(s.DisallowedTools) > 0,
		"isolation": isolation != "", "max-nesting": s.MaxNesting != nil, "maxNesting": false,
	}), mapping.TargetClaude, s.Name(), diag.SourceRef(s.Source))
	for _, k := range extraKeys {
		fm.Set(k, extra[k])
	}

	frontmatter, err := fm.Render()
	if err != nil {
		return nil, nil, fmt.Errorf("claude: render subagent frontmatter: %w", err)
	}
	content := frontmatter + s.Body

	agentArt := artifact.Artifact{
		Path:  fmt.Sprintf("agents/%s.md", s.Name()),
		Bytes: []byte(content),
	}

	return []artifact.Artifact{agentArt}, append(diags, append(modelDiags, extraDiags...)...), nil
}

func (c *claudeCompiler) translateHook(h *ir.Hook, opts compile.Options) ([]artifact.Artifact, []diag.Diagnostic, error) {
	// Event, matcher, timeout, handler type, and command translation come
	// from the catalog-driven hookpolicy resolver (OpenSpec
	// native-hook-integration, task 3.5). Canonical input decodes through
	// the Claude source catalog, so events the catalog does not map and
	// handler types it does not declare fail closed instead of passing
	// through unchecked.
	scope := hookpolicy.ScopeRepository
	if opts.Scope() == compile.ScopeUser {
		scope = hookpolicy.ScopeMachine
	}
	resolved := hookpolicy.Resolve(h, mapping.TargetClaude, scope, opts.PluginRoot())
	if resolved.Failed() {
		return nil, resolved.Diagnostics, nil
	}

	hookType := resolved.Type
	if sidecar := h.Ext.Claude; sidecar != nil && sidecar.HookType != "" && sidecar.HookType != resolved.Type {
		return nil, []diag.Diagnostic{{
			Code:     diag.CodeHookClaudeUnsupportedType,
			Severity: diag.SeverityError,
			Target:   string(mapping.TargetClaude),
			Resource: h.Name(),
			Message:  "A preserved Claude hook type contradicts the catalog-resolved type; hook suppressed",
			Hint:     "Remove the preserved sidecar or align it with the declared hook type",
			Source:   diag.SourceRef(h.Source),
		}}, nil
	}

	// Build hooks.json fragment without inventing command for prompt-only hooks.
	rule := map[string]any{"type": hookType}
	if resolved.Command != "" {
		rule["command"] = resolved.Command
	}
	if resolved.Matcher != "" {
		rule["matcher"] = resolved.Matcher
	}
	if h.Prompt != "" {
		rule["prompt"] = h.Prompt
	}
	if resolved.Timeout != nil {
		rule["timeout"] = *resolved.Timeout
	}
	extraKeys, diags := compile.HookExtraKeys(h.Extra, compile.PresentFields(map[string]bool{"event": true, "matcher": resolved.Matcher != "", "type": true, "command": resolved.Command != "", "prompt": h.Prompt != "", "timeout": resolved.Timeout != nil}), mapping.TargetClaude, h.Name(), diag.SourceRef(h.Source))
	for _, k := range extraKeys {
		rule[k] = h.Extra[k]
	}
	return c.hookFragmentArtifact(h, opts, resolved.Event, rule, append(resolved.Diagnostics, diags...))
}

// hookFragmentArtifact marshals one resolved rule into the hooks.json
// fragment artifact for the given native event.
func (c *claudeCompiler) hookFragmentArtifact(h *ir.Hook, opts compile.Options, event string, rule map[string]any, diags []diag.Diagnostic) ([]artifact.Artifact, []diag.Diagnostic, error) {
	fragment := map[string]any{
		"hooks": map[string]any{
			event: []any{rule},
		},
	}
	art, err := compile.JSONFragmentArtifact("hooks/hooks.json", "hooks.json", fragment, opts, false)
	if err != nil {
		return nil, nil, fmt.Errorf("claude: marshal hooks.json: %w", err)
	}
	return []artifact.Artifact{art}, diags, nil
}

func (c *claudeCompiler) translateMcpServer(m *ir.McpServer, opts compile.Options) ([]artifact.Artifact, []diag.Diagnostic, error) {
	// Build .mcp.json fragment: { "mcpServers": { "<name>": { "command": ..., "args": [...], "env": {...} } } }
	serverEntry, canonical := compile.McpServerEntry(m, func(s string) string { return s }, true)
	extraKeys, diags := compile.ExtraKeys(m.Extra, canonical, mapping.TargetClaude, m.Name(), diag.SourceRef(m.Source))
	diags = append(compile.McpCredentialDiagnostics(m, mapping.TargetClaude, compile.WithMcpOptions(opts)), diags...)
	for _, k := range extraKeys {
		serverEntry[k] = m.Extra[k]
	}

	fragment := map[string]any{
		"mcpServers": map[string]any{
			m.Name(): serverEntry,
		},
	}
	art, err := compile.JSONFragmentArtifact(".mcp.json", ".mcp.json", fragment, opts, false)
	if err != nil {
		return nil, nil, fmt.Errorf("claude: marshal .mcp.json: %w", err)
	}
	return []artifact.Artifact{art}, diags, nil
}
