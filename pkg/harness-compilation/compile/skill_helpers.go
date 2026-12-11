package compile

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/compile/mapping"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

// SkillRenderConfig parameterizes the shared SKILL.md frontmatter renderer
// across targets that emit canonical agentskills.io frontmatter.
type SkillRenderConfig struct {
	Target             mapping.Target
	PathPrefix         string // e.g. "skills/", ".gemini/skills/", ".windsurf/skills/"
	Model              string // emitted model value (defaults to s.Model when UseCustomModel is false)
	UseCustomModel     bool
	PreApprovalTools   bool
	Extra              map[string]any // optional override for s.Extra
	UseModelExtraKeys  bool
	EnsureTrailingNL   bool
	InitialDiagnostics []diag.Diagnostic
}

// RenderSkillArtifact renders a standard SKILL.md artifact with canonical
// frontmatter fields, preserved extras, and support-file diagnostics.
func RenderSkillArtifact(s *ir.Skill, cfg SkillRenderConfig) ([]artifact.Artifact, []diag.Diagnostic, error) {
	fm := &Frontmatter{}
	fm.Set("name", s.Name())
	fm.Set("description", s.Description)
	if s.Triggers != nil {
		fm.Set("triggers", s.Triggers)
	}
	if s.ArgumentHint != "" {
		fm.Set("argument-hint", s.ArgumentHint)
	}
	model := s.Model
	if cfg.UseCustomModel {
		model = cfg.Model
	}
	if model != "" {
		fm.Set("model", model)
	}
	var toolDiags []diag.Diagnostic
	allowedTools := s.AllowedTools
	if cfg.PreApprovalTools {
		allowedTools, toolDiags = PreApprovalSkillTools(s, cfg.Target)
	}
	if allowedTools != nil {
		fm.Set("allowed-tools", allowedTools)
	}
	permissions := SkillPermissionsValueWithExtra(s.Permissions.Allow, s.Permissions.Ask, s.Permissions.Deny, s.Permissions.Extra, s.PermissionsSet)
	if permissions != nil {
		fm.Set("permissions", permissions)
	}
	if s.Subagent != "" {
		fm.Set("subagent", s.Subagent)
	}
	if s.Agent != "" {
		fm.Set("agent", s.Agent)
	}
	canonical := PresentFields(map[string]bool{
		"name":          true,
		"description":   true,
		"triggers":      s.Triggers != nil,
		"argument-hint": s.ArgumentHint != "",
		"model":         s.Model != "",
		"allowed-tools": s.AllowedTools != nil,
		"permissions":   permissions != nil,
		"subagent":      s.Subagent != "",
		"agent":         s.Agent != "",
	})
	extra := s.Extra
	if cfg.Extra != nil {
		extra = cfg.Extra
	}
	var extraKeys []string
	var extraDiags []diag.Diagnostic
	if cfg.UseModelExtraKeys {
		extraKeys, extraDiags = SkillModelExtraKeys(extra, canonical, cfg.Target, s.Name(), diag.SourceRef(s.Source))
	} else {
		extraKeys, extraDiags = ExtraKeys(extra, canonical, cfg.Target, s.Name(), diag.SourceRef(s.Source))
	}
	allDiags := append([]diag.Diagnostic(nil), cfg.InitialDiagnostics...)
	allDiags = append(allDiags, toolDiags...)
	allDiags = append(allDiags, SupportFileDiagnostics(s, cfg.Target)...)
	allDiags = append(allDiags, extraDiags...)
	for _, k := range extraKeys {
		fm.Set(k, extra[k])
	}
	frontmatter, err := fm.Render()
	if err != nil {
		return nil, nil, fmt.Errorf("%s: render skill frontmatter: %w", cfg.Target, err)
	}
	body := frontmatter + s.Body
	if cfg.EnsureTrailingNL && body != "" && !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	return []artifact.Artifact{{
		Path:  cfg.PathPrefix + s.Name() + "/SKILL.md",
		Bytes: []byte(body),
	}}, allDiags, nil
}

// JSONFragmentArtifact marshals fragment into a merge-capable JSON fragment artifact.
func JSONFragmentArtifact(path, key string, fragment any, opts Options, indent bool) (artifact.Artifact, error) {
	var data []byte
	var err error
	if indent {
		data, err = json.MarshalIndent(fragment, "", "  ")
	} else {
		data, err = json.Marshal(fragment)
	}
	if err != nil {
		return artifact.Artifact{}, err
	}
	art := artifact.Artifact{
		Path:        path,
		Bytes:       data,
		Fragment:    true,
		FragmentKey: key,
	}
	art.ManagedByField, art.ManagedByValue = opts.ManagedBy()
	art.MergeWithExisting = art.ManagedByField != ""
	return art, nil
}
