// Package compile provides the Compiler interface and per-target registry.
package compile

import (
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/compile/mapping"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/hookpolicy"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	extpkg "github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir/ext"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/toolpolicy"
)

// Target represents a compilation target harness.
type Target = mapping.Target

// Target constants are re-exported from the mapping package for convenience.
const (
	TargetClaude   = mapping.TargetClaude
	TargetFactory  = mapping.TargetFactory
	TargetCursor   = mapping.TargetCursor
	TargetWindsurf = mapping.TargetWindsurf
	TargetGemini   = mapping.TargetGemini
	TargetDevin    = mapping.TargetDevin
	TargetCodex    = mapping.TargetCodex
	TargetOpenCode = mapping.TargetOpenCode
)

// Compiler is the interface that each target compiler must implement.
type Compiler interface {
	// Target returns the target that this compiler handles.
	Target() Target
	// Translate compiles a single IR resource into target-specific artifacts
	// and diagnostics.
	Translate(r ir.Resource) ([]artifact.Artifact, []diag.Diagnostic, error)
}

// Scope is the installation scope a caller is compiling for.
//
// Almost every target output path is scope-independent: the same relative path
// is written under the repository root or under the user root, and the caller
// picks the root at materialization time. Devin hooks are the first output
// whose relative path and JSON envelope differ by scope — plan, resource
// mapping: "Hook | Project: `hooks.v1.json`; user: `config.json#hooks`" — so
// the decision has to be available during translation, not only during
// materialization.
type Scope string

const (
	// ScopeProject compiles for a repository-local target root
	// (`<repo>/.devin`). It is the zero value's meaning, so every existing
	// caller keeps its current behavior.
	ScopeProject Scope = "project"
	// ScopeUser compiles for the user target root (`~/.config/devin`).
	ScopeUser Scope = "user"
)

// Options holds the resolved compilation options for a compile invocation.
type Options struct {
	modelOverride            map[string]string
	toolOverride             map[string]string
	pluginRoot               string
	nativeHookGenerationRoot string
	managedByField           string
	managedByValue           string
	nativeHookOutput         bool
	scope                    Scope
	mcpInterpolationPattern  *regexp.Regexp
}

// ModelOverride returns the configured model override table, if any.
func (o Options) ModelOverride() map[string]string { return o.modelOverride }

// ToolOverride returns the configured tool override table, if any.
func (o Options) ToolOverride() map[string]string { return o.toolOverride }

// PluginRoot returns the caller-provided plugin root for targets that require
// compile-time literal path expansion.
func (o Options) PluginRoot() string { return o.pluginRoot }

func (o Options) ManagedBy() (string, string) { return o.managedByField, o.managedByValue }

func (o Options) NativeHookOutput() bool { return o.nativeHookOutput }

// Scope returns the configured installation scope. The zero value is
// ScopeProject: a caller that never thought about scope keeps compiling
// repository-local output, and an unset option can never silently redirect a
// resource into a user-wide configuration file.
func (o Options) Scope() Scope {
	if o.scope == "" {
		return ScopeProject
	}
	return o.scope
}

// McpCredentialKeyTokens returns the credential-key token list for MCP
// literal-credential detection.
func (o Options) McpCredentialKeyTokens() []string {
	return slices.Clone(defaultMcpCredentialKeyTokens)
}

// McpInterpolationPattern returns the configured interpolation pattern for
// MCP literal-credential detection. The zero value uses the default pattern.
func (o Options) McpInterpolationPattern() *regexp.Regexp {
	if o.mcpInterpolationPattern == nil {
		return defaultMcpInterpolationPattern
	}
	return o.mcpInterpolationPattern
}

// OptionAwareCompiler is implemented by compilers that need access to
// invocation options in addition to the IR resource.
type OptionAwareCompiler interface {
	Compiler
	TranslateWithOptions(r ir.Resource, opts Options) ([]artifact.Artifact, []diag.Diagnostic, error)
}

// registry holds the set of registered compilers, keyed by Target.
var registry = map[Target]Compiler{}

// Register adds a Compiler to the global registry. It panics if a compiler
// is already registered for the same Target.
func Register(c Compiler) {
	t := c.Target()
	if _, exists := registry[t]; exists {
		panic(fmt.Sprintf("compile: compiler already registered for target %q", t))
	}
	registry[t] = c
}

// Lookup returns the Compiler registered for the given target, if any.
func Lookup(t Target) (Compiler, bool) {
	c, ok := registry[t]
	if !ok {
		return nil, false
	}
	return guardedCompiler{Compiler: c}, true
}

type guardedCompiler struct{ Compiler }

func (c guardedCompiler) Translate(resource ir.Resource) ([]artifact.Artifact, []diag.Diagnostic, error) {
	return c.translate(resource, c.Compiler.Translate)
}

func (c guardedCompiler) TranslateWithOptions(resource ir.Resource, opts Options) ([]artifact.Artifact, []diag.Diagnostic, error) {
	if configurable, ok := c.Compiler.(OptionAwareCompiler); ok {
		return c.translate(resource, func(resource ir.Resource) ([]artifact.Artifact, []diag.Diagnostic, error) {
			return configurable.TranslateWithOptions(resource, opts)
		})
	}
	return c.Translate(resource)
}

func (c guardedCompiler) translate(resource ir.Resource, translate func(ir.Resource) ([]artifact.Artifact, []diag.Diagnostic, error)) ([]artifact.Artifact, []diag.Diagnostic, error) {
	return GuardNativeCodexTranslation(resource, c.Target(), translate)
}

// GuardNativeCodexTranslation prevents public target compilers from bypassing
// the cross-target loss policy enforced by Compile and Lookup.
func GuardNativeCodexTranslation(resource ir.Resource, target Target, translate func(ir.Resource) ([]artifact.Artifact, []diag.Diagnostic, error)) ([]artifact.Artifact, []diag.Diagnostic, error) {
	if _, _, err := ir.ValidateResource(resource); err != nil {
		return nil, nil, err
	}
	if subagent, ok := resource.(*ir.Subagent); ok && subagent.RequireFactoryToolIDs {
		for _, tool := range subagent.Tools {
			if !toolpolicy.IsToolOnSurface(TargetFactory, toolpolicy.SurfaceSubagentTools, tool) {
				slog.Warn("Factory droid tool unsupported", "target", target, "resource", subagent.Name(), "outcome", "artifact suppressed")
				return nil, []diag.Diagnostic{{
					Code:     diag.CodeSubagentFactoryToolUnknown,
					Severity: diag.SeverityError,
					Target:   string(target),
					Resource: subagent.Name(),
					Message:  "Factory droid declares an unsupported explicit tool; subagent artifact suppressed",
					Hint:     "Use a documented Factory droid tool ID",
					Source:   DiagSource(subagent.Source),
				}}, nil
			}
		}
	}
	// BASE-era Codex-native hooks carry Ext.Codex.NativeHook without the
	// HookSource provenance newer ingesters record. Normalize a clone to the
	// codex source so the catalog resolver understands native-only events on
	// every public path (Compile, Lookup, direct target compilers); the
	// caller's IR is never mutated.
	if hook, ok := resource.(*ir.Hook); ok && hook.HookSource == "" && hook.Ext.Codex != nil && hook.Ext.Codex.NativeHook {
		clone := *hook
		clone.HookSource = string(TargetCodex)
		resource = &clone
	}
	nativeDiagnostics := append(openCodeNativeLossDiagnostics(resource, target), codexNativeLossDiagnostics(resource, target)...)
	if diag.HasErrors(nativeDiagnostics) {
		slog.Warn("compile suppressed native resource", "target", target, "resource", resource.Name(), "diagnostic", nativeDiagnostics[0].Code)
		return nil, nativeDiagnostics, nil
	}
	artifacts, diagnostics, err := translate(resource)
	var missing []diag.Diagnostic
	for _, diagnostic := range nativeDiagnostics {
		if !slices.Contains(diagnostics, diagnostic) {
			missing = append(missing, diagnostic)
		}
	}
	if len(missing) > 0 {
		slog.Warn("compile omitted native field", "target", target, "resource", resource.Name(), "diagnostic", missing[0].Code)
		diagnostics = append(missing, diagnostics...)
	}
	return artifacts, diagnostics, err
}

// RegisteredTargets returns the targets that currently have a registered
// compiler, sorted by name. It is a read-only view for startup diagnostics and
// registration-completeness tests; callers must not mutate the registry.
func RegisteredTargets() []Target {
	targets := make([]Target, 0, len(registry))
	for t := range registry {
		targets = append(targets, t)
	}
	slices.Sort(targets)
	return targets
}

// Result holds the artifacts and diagnostics produced by compilation.
type Result struct {
	Artifacts   []artifact.Artifact
	Diagnostics []diag.Diagnostic
}

// Option configures compilation behavior via functional options.
type Option func(*Options)

// WithModelOverride sets a source-to-target mapping override for model IDs.
func WithModelOverride(m map[string]string) Option {
	return func(o *Options) { o.modelOverride = m }
}

// WithToolOverride sets a source-to-target mapping override for tool IDs.
func WithToolOverride(m map[string]string) Option {
	return func(o *Options) { o.toolOverride = m }
}

// WithPluginRoot sets the literal plugin root used by targets like Windsurf
// that must materialize ${CLAUDE_PLUGIN_ROOT} during translation.
func WithPluginRoot(path string) Option {
	return func(o *Options) { o.pluginRoot = path }
}

// WithNativeHookGenerationRoot identifies an absolute, immutable package root
// for a hook projected into native output.
func WithNativeHookGenerationRoot(path string) Option {
	return func(o *Options) { o.nativeHookGenerationRoot = path }
}

func WithManagedBy(field, value string) Option {
	return func(o *Options) {
		o.managedByField = field
		o.managedByValue = value
	}
}

func WithNativeHookOutput() Option {
	return func(o *Options) { o.nativeHookOutput = true }
}

// WithScope selects the installation scope the caller is compiling for. An
// unrecognized value is ignored so an unknown scope can never quietly land
// output in an unexpected file; Options.Scope then reports ScopeProject.
func WithScope(scope Scope) Option {
	return func(o *Options) {
		if scope != ScopeProject && scope != ScopeUser {
			slog.Warn("compile: ignoring unrecognized scope", "scope", scope)
			return
		}
		o.scope = scope
	}
}

// WithMcpInterpolationPattern overrides the interpolation pattern used by
// MCP literal-credential detection. If pattern is not a valid regular
// expression, the option is ignored and the previous pattern is kept.
func WithMcpInterpolationPattern(pattern string) Option {
	return func(o *Options) {
		re, err := regexp.Compile(pattern)
		if err != nil {
			return
		}
		o.mcpInterpolationPattern = re
	}
}

// WithMcpOptions returns an Option that copies the MCP credential-detection
// settings from opts. It lets callers pass the resolved Options value down to
// helpers that accept variadic Options.
func WithMcpOptions(opts Options) Option {
	return func(o *Options) {
		o.mcpInterpolationPattern = opts.mcpInterpolationPattern
	}
}

// translateSafely dispatches to the option-aware translator when the compiler
// implements it, and converts a panicking translator into an error.
func translateSafely(c Compiler, resource ir.Resource, options Options) (arts []artifact.Artifact, diags []diag.Diagnostic, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			slog.Error("compile: compiler rejected resource after panic",
				"target", c.Target(), "resource_type", fmt.Sprintf("%T", resource),
				"panic", recovered, "stack", string(debug.Stack()))
			err = fmt.Errorf("compile: compiler rejected resource type %T: %v", resource, recovered)
			arts, diags = nil, nil
		}
	}()
	if configurable, ok := c.(OptionAwareCompiler); ok {
		return configurable.TranslateWithOptions(resource, options)
	}
	return c.Translate(resource)
}

// Compile looks up the compiler for the given target in the global registry,
// calls Translate, and wraps the output into a Result.
// If no compiler is registered for the target, it returns an error.
func Compile(r ir.Resource, t Target, opts ...Option) (*Result, error) {
	// A plugin is a package, not a leaf resource: it must be refused before
	// the generic kind-range rejection so the caller gets the code that
	// points at the package compile entry point.
	if _, ok := r.(*ir.Plugin); ok {
		return nil, diag.NewCodedError(diag.CodePluginCompilePackageRequired, diag.SourceRef{},
			fmt.Errorf("a plugin must compile through the package compile entry point"))
	}
	kind, name, validationErr := ir.ValidateResource(r)
	if validationErr != nil {
		return nil, fmt.Errorf("compile: invalid resource: %w", validationErr)
	}
	slog.Debug("compile start", "target", t, "kind", kind, "resource", name)
	c, ok := registry[t]
	if !ok {
		return nil, fmt.Errorf("compile: no compiler registered for target %q", t)
	}

	cfg := &Options{}
	for _, opt := range opts {
		if opt != nil {
			opt(cfg)
		}
	}
	if kind == ir.KindHook && cfg.NativeHookOutput() {
		hook, ok := r.(*ir.Hook)
		if !ok {
			return nil, fmt.Errorf("compile: native hook output requires a hook resource")
		}
		if cfg.nativeHookGenerationRoot != "" {
			return nativeHookProjection(hook, t, cfg.Scope(), cfg.nativeHookGenerationRoot, true)
		}
		return NativeHookProjection(hook, t, cfg.Scope(), cfg.pluginRoot)
	}
	var (
		arts  []artifact.Artifact
		diags []diag.Diagnostic
		err   error
	)
	arts, diags, err = GuardNativeCodexTranslation(r, t, func(resource ir.Resource) ([]artifact.Artifact, []diag.Diagnostic, error) {
		return translateSafely(c, normalizeFactoryToolsCategory(resource), *cfg)
	})
	if err != nil {
		slog.Error("compile failed", "target", t, "kind", kind, "resource", name, "error", err)
		return nil, err
	}
	if kind == ir.KindMcpServer {
		for i := range arts {
			arts[i].Mode = 0o600
		}
	}
	slog.Debug("compile end", "target", t, "kind", kind, "resource", name, "artifacts", len(arts), "diagnostics", len(diags))
	return &Result{
		Artifacts:   arts,
		Diagnostics: diags,
	}, nil
}

// compilesReadOnlySubagents reports whether target's built-in compiler applies
// SubagentReadOnly, mapping or refusing a read-only subagent itself.
func compilesReadOnlySubagents(target Target) bool {
	switch target {
	case TargetClaude, TargetCursor, TargetFactory, TargetGemini, TargetDevin, TargetWindsurf, TargetOpenCode:
		return true
	default:
		return false
	}
}

// codexNativeLossDiagnostics prevents target-specific Codex sidecars from
// disappearing or being reinterpreted when a native resource leaves Codex, and
// from contradicting the canonical MCP server when compiling to Codex.
func codexNativeLossDiagnostics(resource ir.Resource, target Target) []diag.Diagnostic {
	diagnostic := func(code string, severity diag.Severity, message string, source ir.SourceRef) []diag.Diagnostic {
		return []diag.Diagnostic{{Code: code, Severity: severity, Target: string(target), Resource: resource.Name(), Message: message, Source: diag.SourceRef(source)}}
	}
	if target == TargetCodex {
		if server, ok := resource.(*ir.McpServer); ok && server.Ext.Codex != nil && !codexMCPMatchesCanonical(server, server.Ext.Codex.MCP) {
			return diagnostic(diag.CodeMcpCodexSecurityUnsupported, diag.SeverityError, "A native Codex MCP sidecar does not match the canonical server; server suppressed", server.Source)
		}
		return nil
	}
	switch typed := resource.(type) {
	case *ir.Subagent:
		if typed.Ext.Codex == nil {
			return nil
		}
		if mode := typed.Ext.Codex.SandboxMode; mode != "" && (mode != "read-only" || !compilesReadOnlySubagents(target)) {
			return diagnostic(diag.CodeSubagentSecurityRestrictionUnsupported, diag.SeverityError, "Target cannot preserve the native Codex sandbox restriction; subagent suppressed", typed.Source)
		}
		return nil
	case *ir.Hook:
		if typed.Ext.Codex != nil && (typed.Ext.Codex.CommandWindows != nil || typed.Ext.Codex.AdditionalContextLimit != nil || typed.Ext.Codex.HookAsync != nil && *typed.Ext.Codex.HookAsync) {
			return diagnostic(diag.CodeHookCodexNativeFieldsUnsupported, diag.SeverityError, "Target cannot preserve native Codex hook execution or context fields; hook suppressed", typed.Source)
		}
		nativeCodex := typed.Ext.Codex != nil && typed.Ext.Codex.NativeHook
		if nativeCodex {
			if !hookpolicy.HasEquivalentEvent(typed, target) {
				return diagnostic(diag.CodeHookEventUnmappable, diag.SeverityError, "Target cannot preserve this hook event; hook suppressed", typed.Source)
			}
			if strings.Contains(typed.Command, "${") {
				return diagnostic(diag.CodeHookNativeLiteralUnsupported, diag.SeverityError, "Target would reinterpret a native Codex hook literal; hook suppressed", typed.Source)
			}
		}
		if typed.Ext.Codex != nil && (typed.Ext.Codex.HookAsync != nil || typed.Ext.Codex.HookStatusMessage != nil) {
			return diagnostic(diag.CodeCodexFieldDropped, diag.SeverityWarning, "Target omitted native Codex hook scheduling or display fields while preserving the hook", typed.Source)
		}
	case *ir.McpServer:
		ext := typed.Ext.Codex
		if ext == nil {
			return nil
		}
		placement := ""
		if ext.MCP != nil {
			placement = ext.MCP.ExperimentalEnvironment
		}
		if ext.BearerTokenEnvVar != "" || len(ext.EnvHTTPHeaders) > 0 || ext.MCP != nil && len(ext.MCP.RemoteEnvVars) > 0 || placement != "" && placement != "local" || codexMCPLiteralsContainInterpolation(ext.MCP) || !codexMCPMatchesCanonical(typed, ext.MCP) {
			return diagnostic(diag.CodeMcpSecurityRestrictionUnsupported, diag.SeverityError, "Target cannot preserve native Codex MCP authority or literal semantics; server suppressed", typed.Source)
		}
		if placement == "local" {
			return diagnostic(diag.CodeCodexFieldDropped, diag.SeverityWarning, "Target omitted explicit native Codex local MCP placement while preserving the server", typed.Source)
		}
	}
	return nil
}

func codexMCPLiteralsContainInterpolation(native *extpkg.CodexMCP) bool {
	if native == nil {
		return false
	}
	reinterpreted := func(value string) bool {
		return strings.Contains(value, "${")
	}
	if reinterpreted(native.Command) || reinterpreted(native.CWD) || reinterpreted(native.URL) {
		return true
	}
	for _, value := range native.Args {
		if reinterpreted(value) {
			return true
		}
	}
	for _, values := range []map[string]string{native.Env, native.HTTPHeaders} {
		for _, value := range values {
			if reinterpreted(value) {
				return true
			}
		}
	}
	return false
}

func codexMCPMatchesCanonical(server *ir.McpServer, native *extpkg.CodexMCP) bool {
	if native == nil {
		return true
	}
	cwd := ""
	if value, ok := server.Extra["cwd"]; ok {
		var valid bool
		cwd, valid = value.(string)
		if !valid {
			return false
		}
	}
	env := maps.Clone(native.Env)
	if env == nil && len(native.EnvVars) > 0 {
		env = make(map[string]string, len(native.EnvVars))
	}
	for _, name := range native.EnvVars {
		value := "${" + name + "}"
		if existing, ok := env[name]; ok && existing != value {
			return false
		}
		env[name] = value
	}
	return native.Command == server.Command && slices.Equal(native.Args, server.Args) && native.CWD == cwd && maps.Equal(env, server.Env) && native.URL == server.URL && maps.Equal(native.HTTPHeaders, server.Headers)
}
