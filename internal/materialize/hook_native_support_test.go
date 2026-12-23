package materialize

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Adyen/agent-marketplace/internal/cache"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/artifact"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

const nativeSupportScriptBody = "#!/bin/sh\nexec \"$CLAUDE_PROJECT_DIR\"/bin/tool\n"

// nativeSupportSource builds a real on-disk source tree in the given source
// harness layout, catalogs it, and returns the provider-shaped artifact the
// additive tests consume. files maps slash-relative paths to contents; the
// hook definition must be one of them.
func nativeSupportSource(t *testing.T, sourceHarness, defRel string, files map[string]string, selectedName ...string) resolver.ResolvedArtifact {
	t.Helper()
	root := t.TempDir()
	for rel, body := range files {
		additiveSafetyWrite(t, filepath.Join(root, filepath.FromSlash(rel)), body)
	}
	cat, err := catalog.Load(root, sourceHarness)
	if err != nil {
		t.Fatalf("catalog %s: %v", sourceHarness, err)
	}
	if len(selectedName) > 1 {
		t.Fatalf("nativeSupportSource selected names = %v, want at most one", selectedName)
	}
	for i := range cat.Entries {
		if cat.Entries[i].Kind == ir.KindHook && strings.HasSuffix(filepath.ToSlash(cat.Entries[i].Path), defRel) {
			entry := cat.Entries[i]
			if len(selectedName) == 1 {
				entry.Name = selectedName[0]
			}
			return resolver.ResolvedArtifact{Entry: entry, RegistryURL: root, CatalogKey: root}
		}
	}
	t.Fatalf("catalog %s produced no hook for %s: %#v", sourceHarness, defRel, cat.Entries)
	return resolver.ResolvedArtifact{}
}

// nativeSupportClaudeFiles renders a Claude-canonical plugin-layout hooks file
// plus the nested support script the command references. The script body is
// deliberately left referencing $CLAUDE_PROJECT_DIR verbatim so tests prove
// support bytes install unchanged.
func nativeSupportClaudeFiles(command string) map[string]string {
	return map[string]string{
		"hooks/hooks.json":           fmt.Sprintf(`{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":%q}]}]}`, command),
		"hooks/scripts/check.sh":     nativeSupportScriptBody,
		"hooks/scripts/payload.json": `{"check":"value"}`,
	}
}

// nativeSupportResolve runs the real resolver over provider-shaped sources.
func nativeSupportResolve(t *testing.T, target hcc.Target, machine bool, providers []resolver.ResolvedArtifact) []resolver.ResolvedArtifact {
	t.Helper()
	cfg := &config.Config{}
	catalogs := map[string][]catalog.Entry{}
	for _, provider := range providers {
		source := config.RepoCommitted
		if machine {
			source = config.UserPersonal
		}
		cfg.Registries = append(cfg.Registries, config.RegistryEntry{URL: provider.RegistryURL, CatalogKey: provider.CatalogKey, Source: source, Default: true})
		catalogs[provider.CatalogKey] = []catalog.Entry{provider.Entry}
	}
	resolved, errs := resolver.Resolve(cfg, catalogs, nil, resolver.WithTargetHarnesses([]hcc.Target{target}))
	if len(errs) != 0 {
		t.Fatalf("resolve: %v", errs)
	}
	return resolved
}

// nativeSupportLocation describes one target's current hook file and support roots.
type nativeSupportLocation struct {
	target             hcc.Target
	repoFile, userFile string
	container, event   string
	userContainer      string
	repoBase           string
	repoSupportRoot    string
	userSupportRoot    string
	matcher            string
	handlerType        string
	grouped            bool
	hasMatcher         bool
}

func nativeSupportLocations() []nativeSupportLocation {
	return []nativeSupportLocation{
		{target: hcc.TargetClaude, repoFile: ".claude/settings.json", userFile: ".claude/settings.json", container: "hooks", event: "PreToolUse", userContainer: "hooks", repoBase: `"$CLAUDE_PROJECT_DIR"/`, repoSupportRoot: ".claude/hook-support", userSupportRoot: ".claude/hook-support", matcher: "Bash", handlerType: "command", grouped: true, hasMatcher: true},
		{target: hcc.TargetFactory, repoFile: ".factory/hooks.json", userFile: ".factory/settings.local.json", event: "PreToolUse", userContainer: "hooks", repoBase: `"$FACTORY_PROJECT_DIR"/`, repoSupportRoot: ".factory/hook-support", userSupportRoot: ".factory/hook-support", matcher: "Execute", handlerType: "command", grouped: true, hasMatcher: true},
		{target: hcc.TargetCursor, repoFile: ".cursor/hooks.json", userFile: ".cursor/hooks.json", container: "hooks", event: "preToolUse", userContainer: "hooks", repoBase: `"$CURSOR_PROJECT_DIR"/`, repoSupportRoot: ".cursor/hook-support", userSupportRoot: ".cursor/hook-support", matcher: "^Shell$", handlerType: "command", hasMatcher: true},
		{target: hcc.TargetGemini, repoFile: ".gemini/settings.json", userFile: ".gemini/settings.json", container: "hooks", event: "BeforeTool", userContainer: "hooks", repoBase: `"$GEMINI_PROJECT_DIR"/`, repoSupportRoot: ".gemini/hook-support", userSupportRoot: ".gemini/hook-support", matcher: "^run_shell_command$", handlerType: "command", grouped: true, hasMatcher: true},
		{target: hcc.TargetDevin, repoFile: ".devin/hooks.v1.json", userFile: ".config/devin/config.json", event: "PreToolUse", userContainer: "hooks", repoBase: `"$DEVIN_PROJECT_DIR"/`, repoSupportRoot: ".devin/hook-support", userSupportRoot: ".config/devin/hook-support", matcher: "^exec$", handlerType: "command", grouped: true, hasMatcher: true},
		{target: hcc.Target("codex"), repoFile: ".codex/hooks.json", userFile: ".codex/hooks.json", container: "hooks", event: "PreToolUse", userContainer: "hooks", repoBase: `"$(git rev-parse --show-toplevel)"/`, repoSupportRoot: ".codex/hook-support", userSupportRoot: ".codex/hook-support", matcher: "^Bash$", handlerType: "command", grouped: true, hasMatcher: true},
		{target: hcc.TargetWindsurf, repoFile: ".devin/hooks.json", userFile: ".codeium/windsurf/hooks.json", container: "hooks", event: "pre_run_command", userContainer: "hooks", repoSupportRoot: "hook-support", userSupportRoot: ".codeium/windsurf/hook-support"},
	}
}

func nativeSupportCommands(t *testing.T, loc nativeSupportLocation, file string, wantHandlers int) []string {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatalf("decode hook file %s: %v", file, err)
	}
	if loc.container != "" {
		var ok bool
		document, ok = document[loc.container].(map[string]any)
		if !ok {
			t.Fatalf("missing %s object in %s", loc.container, file)
		}
	}
	if len(document) != 1 {
		t.Fatalf("hook events in %s = %v, want only %q", file, document, loc.event)
	}
	rawEvents, ok := document[loc.event].([]any)
	if !ok {
		t.Fatalf("missing event %q in %s", loc.event, file)
	}
	var handlers []any
	if loc.grouped {
		for _, rawGroup := range rawEvents {
			group, ok := rawGroup.(map[string]any)
			if !ok {
				t.Fatalf("event %s group is not an object", loc.event)
			}
			rawMatcher, present := group["matcher"]
			matcher, matcherIsString := rawMatcher.(string)
			if present != loc.hasMatcher || present && !matcherIsString || matcher != loc.matcher {
				t.Fatalf("event %s matcher = %v (present %v), want %q (present %v)", loc.event, rawMatcher, present, loc.matcher, loc.hasMatcher)
			}
			groupHandlers, ok := group["hooks"].([]any)
			if !ok || len(groupHandlers) == 0 {
				t.Fatalf("event %s group has no handlers", loc.event)
			}
			handlers = append(handlers, groupHandlers...)
		}
	} else {
		handlers = rawEvents
	}
	if len(handlers) != wantHandlers {
		t.Fatalf("event %s handler count = %d, want %d", loc.event, len(handlers), wantHandlers)
	}
	commands := make([]string, 0, len(handlers))
	for _, raw := range handlers {
		handler, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("event %s handler is not an object", loc.event)
		}
		handlerType, hasHandlerType := handler["type"]
		if loc.handlerType == "" {
			if hasHandlerType {
				t.Fatalf("event %s handler unexpectedly carries type %v", loc.event, handlerType)
			}
		} else if handlerType != loc.handlerType {
			t.Fatalf("event %s handler type = %v, want %s", loc.event, handlerType, loc.handlerType)
		}
		if !loc.grouped {
			rawMatcher, present := handler["matcher"]
			matcher, matcherIsString := rawMatcher.(string)
			if present != loc.hasMatcher || present && !matcherIsString || matcher != loc.matcher {
				t.Fatalf("event %s matcher = %v (present %v), want %q (present %v)", loc.event, rawMatcher, present, loc.matcher, loc.hasMatcher)
			}
		}
		command, ok := handler["command"].(string)
		if !ok {
			t.Fatalf("event %s handler has no command", loc.event)
		}
		commands = append(commands, command)
	}
	return commands
}

func nativeSupportLocationFor(t *testing.T, target hcc.Target) nativeSupportLocation {
	t.Helper()
	for _, loc := range nativeSupportLocations() {
		if loc.target == target {
			return loc
		}
	}
	t.Fatalf("no native support fixture for target %s", target)
	return nativeSupportLocation{}
}

type nativeSupportState struct {
	mode       os.FileMode
	isDir      bool
	size       int64
	modified   int64
	data       []byte
	linkTarget string
}

func nativeSupportSnapshot(t *testing.T, roots ...string) map[string]nativeSupportState {
	t.Helper()
	states := make(map[string]nativeSupportState)
	for _, root := range roots {
		if _, err := os.Lstat(root); os.IsNotExist(err) {
			states["absent:"+root] = nativeSupportState{}
			continue
		} else if err != nil {
			t.Fatalf("stat snapshot root %s: %v", root, err)
		}
		if err := filepath.Walk(root, func(name string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			state := nativeSupportState{mode: info.Mode(), isDir: info.IsDir(), size: info.Size(), modified: info.ModTime().UnixNano()}
			if info.Mode().IsRegular() {
				state.data, err = os.ReadFile(name)
				if err != nil {
					return err
				}
			} else if info.Mode()&os.ModeSymlink != 0 {
				state.linkTarget, err = os.Readlink(name)
				if err != nil {
					return err
				}
			}
			states[name] = state
			return nil
		}); err != nil {
			t.Fatalf("snapshot %s: %v", root, err)
		}
	}
	return states
}

func nativeSupportStableSnapshot(t *testing.T, roots ...string) map[string]nativeSupportState {
	t.Helper()
	states := nativeSupportSnapshot(t, roots...)
	for name, state := range states {
		if state.isDir {
			state.size = 0
			state.modified = 0
			states[name] = state
		}
	}
	return states
}

func nativeSupportPersistentSnapshot(t *testing.T, repo, home string) map[string]nativeSupportState {
	t.Helper()
	states := nativeSupportSnapshot(t, repo, home)
	locks := filepath.Join(home, "state", "agent-marketplace", "locks")
	for name, state := range states {
		rel, err := filepath.Rel(locks, name)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			state.size = 0
			state.modified = 0
			state.data = nil
			states[name] = state
		}
	}
	return states
}

func assertNativeSupportSnapshot(t *testing.T, before, after map[string]nativeSupportState) {
	t.Helper()
	var missing, added []string
	for name := range before {
		if _, ok := after[name]; !ok {
			missing = append(missing, name)
		}
	}
	for name := range after {
		if _, ok := before[name]; !ok {
			added = append(added, name)
		}
	}
	if len(missing) > 0 || len(added) > 0 {
		t.Fatalf("filesystem entries changed: missing=%v added=%v", missing, added)
	}
	for name, want := range before {
		got := after[name]
		if want.mode != got.mode || want.isDir != got.isDir || want.size != got.size || want.modified != got.modified || want.linkTarget != got.linkTarget || !bytes.Equal(want.data, got.data) {
			t.Fatalf("filesystem entry %s changed: before=%+v after=%+v", name, want, got)
		}
	}
}

func nativeSupportResolvedTarget(t *testing.T, path string) string {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return path
	}
	target, err := os.Readlink(path)
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	return filepath.Clean(target)
}

// codexHomeCanonical returns CODEX_HOME with symlinks resolved, matching the
// canonical root the Codex partition resolver uses for emitted paths.
func codexHomeCanonical(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(os.Getenv("CODEX_HOME"))
	if err != nil {
		t.Fatalf("resolve CODEX_HOME: %v", err)
	}
	return home
}

// nativeSupportInstalledLoc returns the installed support-file location the
// command must reference, plus the command's file reference without any
// leading repository base token.
func (loc nativeSupportLocation) installedRef(t *testing.T, command, repo, home string, machine bool) (string, string) {
	t.Helper()
	if machine {
		base := filepath.Join(home, filepath.FromSlash(loc.userSupportRoot))
		if loc.target == hcc.Target("codex") {
			base = filepath.Join(codexHomeCanonical(t), "hook-support")
		}
		// The machine base is emitted as a POSIX single-quoted literal when
		// it carries shell-unsafe characters; the rest of the command stays
		// unquoted. Strip the quoting to recover the literal path.
		ref := strings.ReplaceAll(command, `'\''`, "\x00")
		ref = strings.ReplaceAll(ref, "'", "")
		ref = strings.ReplaceAll(ref, "\x00", "'")
		if !filepath.IsAbs(ref) {
			t.Fatalf("machine command %q is not an absolute literal path", command)
		}
		if !strings.HasPrefix(ref, base+string(os.PathSeparator)) {
			t.Fatalf("machine command %q is not under %s", command, base)
		}
		return ref, ref
	}
	ref := command
	if loc.repoBase != "" {
		if !strings.HasPrefix(ref, loc.repoBase) {
			t.Fatalf("repo command %q lacks base %q", command, loc.repoBase)
		}
		ref = strings.TrimPrefix(ref, loc.repoBase)
	}
	if strings.HasPrefix(ref, "/") || strings.Contains(filepath.ToSlash(ref), "../") {
		t.Fatalf("repo command %q is not a clean repository-relative path", command)
	}
	abs := filepath.Join(repo, filepath.FromSlash(ref))
	supportRoot := filepath.Join(repo, filepath.FromSlash(loc.repoSupportRoot))
	if !strings.HasPrefix(abs, supportRoot+string(os.PathSeparator)) {
		t.Fatalf("repo command %q is not under %s", command, supportRoot)
	}
	return abs, ref
}

// spec: hook-resources/repository-scope-commands-use-the-project-directory-variable
// spec: hook-resources/codex-and-windsurf-repository-commands-use-their-documented-base
// spec: hook-resources/machine-scope-commands-use-absolute-support-paths
// spec: hook-resources/no-plugin-only-variable-or-cache-path-is-emitted
// spec: hook-resources/support-files-reach-devin-codex-and-gemini
func TestNativeHookSupportAllTargetsScopesAndModes(t *testing.T) {
	for _, loc := range nativeSupportLocations() {
		for _, machine := range []bool{false, true} {
			scope := "repo"
			if machine {
				scope = "machine"
			}
			for _, mode := range []config.MaterializationMode{config.MaterializationModeSymlink, config.MaterializationModeFile} {
				t.Run(fmt.Sprintf("%s/%s/%s", loc.target, scope, mode), func(t *testing.T) {
					repo, home := additiveSafetyEnv(t)
					provider := nativeSupportSource(t, "claude", "hooks/hooks.json", nativeSupportClaudeFiles("${CLAUDE_PLUGIN_ROOT}/scripts/check.sh"))
					if err := os.Chmod(filepath.Join(provider.RegistryURL, "hooks", "scripts", "check.sh"), 0o755); err != nil {
						t.Fatal(err)
					}
					resolved := nativeSupportResolve(t, loc.target, machine, []resolver.ResolvedArtifact{provider})
					opts := []RunOption{WithMaterializationModes(config.MaterializationModes{Project: mode, Machine: mode})}
					report, err := Run(context.Background(), repo, resolved, opts...)
					if err != nil {
						t.Fatalf("run: %v", err)
					}
					if hasErrorDiagnostics(report.Diags) {
						t.Fatalf("unexpected error diagnostics: %v", report.Diags)
					}

					base := repo
					file := loc.repoFile
					if machine {
						base = home
						file = loc.userFile
					}
					hookFile := filepath.Join(base, filepath.FromSlash(file))
					shape := loc
					if machine {
						shape.container = loc.userContainer
					}
					commands := nativeSupportCommands(t, shape, hookFile, 1)
					command := commands[0]
					if strings.Contains(command, "PLUGIN_ROOT") || strings.Contains(filepath.ToSlash(command), "agent-marketplace") {
						t.Fatalf("command leaks a plugin-only variable or cache path: %q", command)
					}

					installed, ref := loc.installedRef(t, command, repo, home, machine)
					expectedCommand := loc.repoBase + filepath.ToSlash(ref)
					if machine {
						expectedCommand = filepath.ToSlash(installed)
					}
					if command != expectedCommand {
						t.Fatalf("command = %q, want full installed support path %q", command, expectedCommand)
					}
					supportRoot := filepath.Join(repo, filepath.FromSlash(loc.repoSupportRoot))
					if machine {
						supportRoot = filepath.Join(home, filepath.FromSlash(loc.userSupportRoot))
						if loc.target == hcc.Target("codex") {
							supportRoot = filepath.Join(codexHomeCanonical(t), "hook-support")
						}
					}
					supportRel, relErr := filepath.Rel(supportRoot, installed)
					if relErr != nil {
						t.Fatal(relErr)
					}
					elements := strings.Split(filepath.ToSlash(supportRel), "/")
					installedName := provider.InstalledName
					if installedName == "" {
						installedName = provider.Name
					}
					if len(elements) != 5 || elements[0] == "" || elements[1] != installedName ||
						elements[2] != "hooks" || elements[3] != "scripts" || elements[4] != "check.sh" {
						t.Fatalf("installed command %q does not use the support source and installed name", command)
					}
					data, err := os.ReadFile(installed)
					if err != nil {
						t.Fatalf("support file missing at %s: %v", installed, err)
					}
					if string(data) != nativeSupportScriptBody {
						t.Fatalf("support bytes rewritten: %q", data)
					}
					linkInfo, err := os.Lstat(installed)
					if err != nil {
						t.Fatal(err)
					}
					wantLink := machine && mode == config.MaterializationModeSymlink
					if wantLink && linkInfo.Mode()&os.ModeSymlink == 0 || !wantLink && !linkInfo.Mode().IsRegular() {
						if wantLink {
							t.Fatalf("support path mode = %v, want symlink", linkInfo.Mode())
						}
						t.Fatalf("support path mode = %v, want regular copy", linkInfo.Mode())
					}
					info, err := os.Stat(installed)
					if err != nil {
						t.Fatalf("stat support target: %v", err)
					}
					if info.Mode().Perm() != 0o755 {
						t.Fatalf("support target mode = %v, want 755", info.Mode())
					}
					payload := filepath.Join(filepath.Dir(installed), "payload.json")
					payloadData, err := os.ReadFile(payload)
					if err != nil || string(payloadData) != `{"check":"value"}` {
						t.Fatalf("nested payload.json not installed beside the script at %s: %v", payload, err)
					}
				})
			}
		}
	}
}

// spec: hook-resources/repository-support-copies-preserve-machine-and-non-hook-policy
func TestNativeRepositoryHookSupportUsesPortableCopies(t *testing.T) {
	t.Run("repository copies and non-hook symlink", func(t *testing.T) {
		repo, home := additiveSafetyEnv(t)
		filesA := map[string]string{
			"hooks/hooks.json":       `{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"${CLAUDE_PLUGIN_ROOT}/scripts/check.sh"}]}]}`,
			"hooks/scripts/check.sh": "first support script\n",
		}
		filesB := map[string]string{
			"hooks/hooks.json":       `{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"${CLAUDE_PLUGIN_ROOT}/scripts/check.sh"}]}]}`,
			"hooks/scripts/check.sh": "second support script\n",
		}
		providerA := nativeSupportSource(t, "claude", "hooks/hooks.json", filesA)
		providerB := nativeSupportSource(t, "claude", "hooks/hooks.json", filesB)
		if err := os.Chmod(filepath.Join(providerA.RegistryURL, "hooks", "scripts", "check.sh"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Join(providerB.RegistryURL, "hooks", "scripts", "check.sh"), 0o640); err != nil {
			t.Fatal(err)
		}
		resolved := nativeSupportResolve(t, hcc.TargetFactory, false, []resolver.ResolvedArtifact{providerA, providerB})
		skillDir := t.TempDir()
		skillDefinition := filepath.Join(skillDir, "SKILL.md")
		additiveSafetyWrite(t, skillDefinition, "---\nname: portable-control\ndescription: control\n---\n\nbody\n")
		additiveSafetyWrite(t, filepath.Join(skillDir, "helper.sh"), "skill helper\n")
		skill := ir.NewSkill("portable-control", "control", "body", nil, nil, ir.SourceRef{File: skillDefinition, Line: 1})
		resolved = append(resolved, resolver.ResolvedArtifact{
			Entry:     catalog.Entry{Name: "portable-control", Path: skillDir, Resource: skill},
			Source:    config.RepoCommitted,
			Harnesses: []hcc.Target{hcc.TargetFactory},
		})
		sourcesBefore := nativeSupportSnapshot(t, providerA.RegistryURL, providerB.RegistryURL)
		modes := config.MaterializationModes{Project: config.MaterializationModeSymlink, Machine: config.MaterializationModeSymlink}
		report, err := Run(context.Background(), repo, resolved, WithMaterializationModes(modes))
		if err != nil {
			t.Fatalf("repository symlink-mode Run: %v", err)
		}
		if hasErrorDiagnostics(report.Diags) {
			t.Fatalf("repository hook support diagnostics: %v", report.Diags)
		}

		loc := nativeSupportLocationFor(t, hcc.TargetFactory)
		hookFile := filepath.Join(repo, filepath.FromSlash(loc.repoFile))
		commands := nativeSupportCommands(t, loc, hookFile, 2)
		wantModes := map[string]os.FileMode{
			"first support script\n":  0o755,
			"second support script\n": 0o640,
		}
		seen := make(map[string]bool, len(wantModes))
		for _, command := range commands {
			installed, _ := loc.installedRef(t, command, repo, home, false)
			info, err := os.Lstat(installed)
			if err != nil {
				t.Fatalf("Lstat repository support %s: %v", installed, err)
			}
			data, err := os.ReadFile(installed)
			if err != nil {
				t.Fatalf("read repository support %s: %v", installed, err)
			}
			wantMode, ok := wantModes[string(data)]
			if !ok {
				t.Errorf("unexpected support bytes at %s: %q", installed, data)
				continue
			}
			seen[string(data)] = true
			if !info.Mode().IsRegular() {
				t.Errorf("repository support path %s mode = %v, want regular copy", installed, info.Mode())
			} else if info.Mode().Perm() != wantMode {
				t.Errorf("repository support path %s mode = %o, want %o", installed, info.Mode().Perm(), wantMode)
			}
			resolvedInfo, err := os.Stat(installed)
			if err != nil || resolvedInfo.Mode().Perm() != wantMode {
				t.Errorf("repository support target mode = %v, %v, want %o", resolvedInfo, err, wantMode)
			}
		}
		if len(seen) != len(wantModes) {
			t.Errorf("installed support contents = %v, want both registry scripts", seen)
		}
		skillOutput := filepath.Join(repo, ".factory", "skills", "portable-control")
		if info, err := os.Lstat(skillOutput); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Errorf("non-hook skill output mode = %v, %v, want symlink", info, err)
		}
		supportWork := []skillTarget{{skill: resolved[0], target: hcc.TargetFactory}, {skill: resolved[1], target: hcc.TargetFactory}}
		supportPlans, conflicts := prepareHookSupport(supportWork)
		if len(conflicts) != 0 || supportPlans[0].err != nil || supportPlans[1].err != nil {
			t.Fatalf("captured support plans = %+v / %v", supportPlans, conflicts)
		}
		var supportArtifacts []artifact.Artifact
		for i := range supportWork {
			supportArtifacts = append(supportArtifacts, supportPlans[i].artifacts...)
		}
		for _, plan := range materializePlans(hcc.TargetFactory, filepath.Join(repo, ".factory"), supportArtifacts, nil, false) {
			cacheDir := cachedPlanDirectoryForOutput(outputKey{target: hcc.TargetFactory}, filepath.Join(repo, ".factory"), plan, nil)
			for _, a := range plan.artifacts {
				cachePath := filepath.Join(cacheDir, filepath.FromSlash(a.Path))
				if _, err := os.Lstat(cachePath); !os.IsNotExist(err) {
					t.Fatalf("repository hook support cache entry %s exists after copy mode: %v", cachePath, err)
				}
			}
		}
		assertNativeSupportSnapshot(t, sourcesBefore, nativeSupportSnapshot(t, providerA.RegistryURL, providerB.RegistryURL))
	})

	t.Run("machine hook support remains symlinked", func(t *testing.T) {
		repo, home := additiveSafetyEnv(t)
		provider := nativeSupportSource(t, "claude", "hooks/hooks.json", nativeSupportClaudeFiles("${CLAUDE_PLUGIN_ROOT}/scripts/check.sh"))
		if err := os.Chmod(filepath.Join(provider.RegistryURL, "hooks", "scripts", "check.sh"), 0o755); err != nil {
			t.Fatal(err)
		}
		sourcesBefore := nativeSupportSnapshot(t, provider.RegistryURL)
		resolved := nativeSupportResolve(t, hcc.TargetFactory, true, []resolver.ResolvedArtifact{provider})
		modes := config.MaterializationModes{Project: config.MaterializationModeSymlink, Machine: config.MaterializationModeSymlink}
		report, err := Run(context.Background(), repo, resolved, WithMaterializationModes(modes))
		if err != nil {
			t.Fatalf("machine symlink-mode Run: %v", err)
		}
		if hasErrorDiagnostics(report.Diags) {
			t.Fatalf("machine hook support diagnostics: %v", report.Diags)
		}
		loc := nativeSupportLocationFor(t, hcc.TargetFactory)
		loc.container = loc.userContainer
		hookFile := filepath.Join(home, filepath.FromSlash(loc.userFile))
		commands := nativeSupportCommands(t, loc, hookFile, 1)
		installed, _ := loc.installedRef(t, commands[0], repo, home, true)
		info, err := os.Lstat(installed)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Errorf("machine hook support mode = %v, %v, want symlink", info, err)
		}
		if got, err := os.ReadFile(installed); err != nil || string(got) != nativeSupportScriptBody {
			t.Errorf("machine hook support bytes = %q, %v", got, err)
		}
		if targetInfo, err := os.Stat(installed); err != nil || targetInfo.Mode().Perm() != 0o755 {
			t.Errorf("machine hook support target mode = %v, %v, want 755", targetInfo, err)
		}
		assertNativeSupportSnapshot(t, sourcesBefore, nativeSupportSnapshot(t, provider.RegistryURL))
	})
}

// spec: hook-resources/deselected-hook-is-removed-from-the-merged-file
// spec: hook-resources/repeat-sync-is-byte-identical
// spec: hook-resources/same-named-scripts-from-two-registries-do-not-conflict
// spec: hook-resources/deselected-hooks-remove-their-support-directory
func TestNativeHookSupportNamespacesDeselectAndIdempotent(t *testing.T) {
	for _, machine := range []bool{false, true} {
		scope := "repo"
		if machine {
			scope = "machine"
		}
		for _, mode := range []config.MaterializationMode{config.MaterializationModeSymlink, config.MaterializationModeFile} {
			t.Run(fmt.Sprintf("%s/%s", scope, mode), func(t *testing.T) {
				repo, home := additiveSafetyEnv(t)
				filesA := map[string]string{
					"hooks/hooks.json": `{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"${CLAUDE_PLUGIN_ROOT}/hooks/check.sh"}]}]}`,
					"hooks/check.sh":   "echo first-script\n",
				}
				filesB := map[string]string{
					"hooks/hooks.json": `{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"${CLAUDE_PLUGIN_ROOT}/hooks/check.sh"}]}]}`,
					"hooks/check.sh":   "echo second-script\n",
				}
				providerA := nativeSupportSource(t, "claude", "hooks/hooks.json", filesA)
				providerB := nativeSupportSource(t, "claude", "hooks/hooks.json", filesB)
				if err := os.Chmod(filepath.Join(providerA.RegistryURL, "hooks", "check.sh"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(filepath.Join(providerB.RegistryURL, "hooks", "check.sh"), 0o644); err != nil {
					t.Fatal(err)
				}
				resolved := nativeSupportResolve(t, hcc.TargetFactory, machine, []resolver.ResolvedArtifact{providerA, providerB})
				if len(resolved) != 2 {
					t.Fatalf("expected two resolved hooks, got %d", len(resolved))
				}
				otherRoot := filepath.Join(home, ".factory")
				if machine {
					otherRoot = filepath.Join(repo, ".factory")
				}
				otherScopeBefore := nativeSupportSnapshot(t, otherRoot)
				opts := []RunOption{WithMaterializationModes(config.MaterializationModes{Project: mode, Machine: mode})}
				report, err := Run(context.Background(), repo, resolved, opts...)
				if err != nil {
					t.Fatalf("run: %v", err)
				}
				if hasErrorDiagnostics(report.Diags) {
					t.Fatalf("same-named support files from two registries conflicted: %v", report.Diags)
				}
				assertNativeSupportSnapshot(t, otherScopeBefore, nativeSupportSnapshot(t, otherRoot))

				loc := nativeSupportLocationFor(t, hcc.TargetFactory)
				supportBase := repo
				hookFile := loc.repoFile
				supportRel := loc.repoSupportRoot
				if machine {
					supportBase = home
					hookFile = loc.userFile
					supportRel = loc.userSupportRoot
				}
				supportRoot := filepath.Join(supportBase, filepath.FromSlash(supportRel))
				matches, err := filepath.Glob(filepath.Join(supportRoot, "*", "*", "hooks", "check.sh"))
				if err != nil || len(matches) != 2 {
					t.Fatalf("expected two per-hook scripts under %s, got %v (%v)", supportRoot, matches, err)
				}
				var installedA, installedB string
				for _, installed := range matches {
					data, err := os.ReadFile(installed)
					if err != nil {
						t.Fatal(err)
					}
					linkInfo, err := os.Lstat(installed)
					if err != nil {
						t.Fatalf("stat support path %s: %v", installed, err)
					}
					wantLink := machine && mode == config.MaterializationModeSymlink
					if wantLink && linkInfo.Mode()&os.ModeSymlink == 0 || !wantLink && !linkInfo.Mode().IsRegular() {
						if wantLink {
							t.Fatalf("support path %s mode = %v, want symlink", installed, linkInfo.Mode())
						}
						t.Fatalf("support path %s mode = %v, want regular copy", installed, linkInfo.Mode())
					}
					info, err := os.Stat(installed)
					if err != nil {
						t.Fatalf("stat support target %s: %v", installed, err)
					}
					switch string(data) {
					case "echo first-script\n":
						if info.Mode().Perm() != 0o755 {
							t.Fatalf("first support target mode = %o, want 755", info.Mode().Perm())
						}
						installedA = installed
					case "echo second-script\n":
						if info.Mode().Perm() != 0o644 {
							t.Fatalf("second support target mode = %o, want 644", info.Mode().Perm())
						}
						installedB = installed
					default:
						t.Fatalf("unexpected support bytes at %s: %q", installed, data)
					}
				}
				if installedA == "" || installedB == "" || installedA == installedB {
					t.Fatalf("per-source install dirs not distinct: %q %q", installedA, installedB)
				}

				shape := loc
				if machine {
					shape.container = loc.userContainer
				}
				commands := nativeSupportCommands(t, shape, filepath.Join(supportBase, filepath.FromSlash(hookFile)), 2)
				referenced := make(map[string]bool, len(commands))
				for _, command := range commands {
					var path string
					if machine {
						path, _ = loc.installedRef(t, command, repo, home, true)
						if command != filepath.ToSlash(path) {
							t.Fatalf("machine command = %q, want full support path %q", command, filepath.ToSlash(path))
						}
					} else {
						if !strings.HasPrefix(command, loc.repoBase) {
							t.Fatalf("repository command %q lacks base %q", command, loc.repoBase)
						}
						rel := strings.TrimPrefix(command, loc.repoBase)
						path = filepath.Join(repo, filepath.FromSlash(rel))
						if command != loc.repoBase+filepath.ToSlash(filepath.Clean(rel)) {
							t.Fatalf("repository command is not a clean full path: %q", command)
						}
					}
					if path != installedA && path != installedB {
						t.Fatalf("command %q does not reference one of the two installed scripts", command)
					}
					referenced[path] = true
				}
				if !referenced[installedA] || !referenced[installedB] {
					t.Fatalf("commands %v do not reference both installed scripts %s and %s", commands, installedA, installedB)
				}

				sentinel := filepath.Join(supportRoot, "handwritten.json")
				additiveSafetyWrite(t, sentinel, `{"_managed_by":"agent-marketplace","sentinel":"keep me"}`+"\n")
				repeatRoots := []string{
					filepath.Join(supportBase, filepath.FromSlash(hookFile)),
					supportRoot,
					sentinel,
					nativeSupportResolvedTarget(t, installedA),
					nativeSupportResolvedTarget(t, installedB),
				}
				beforeRepeat := nativeSupportStableSnapshot(t, repeatRoots...)
				if _, err := Run(context.Background(), repo, resolved, opts...); err != nil {
					t.Fatal(err)
				}
				assertNativeSupportSnapshot(t, beforeRepeat, nativeSupportStableSnapshot(t, repeatRoots...))
				assertNativeSupportSnapshot(t, otherScopeBefore, nativeSupportSnapshot(t, otherRoot))

				installedATarget := nativeSupportResolvedTarget(t, installedA)
				beforeDeselect := nativeSupportSnapshot(t, installedA, installedATarget, sentinel)
				resolvedOnlyA := nativeSupportResolve(t, hcc.TargetFactory, machine, []resolver.ResolvedArtifact{providerA})
				if _, err := Run(context.Background(), repo, resolvedOnlyA, opts...); err != nil {
					t.Fatal(err)
				}
				remaining := nativeSupportCommands(t, shape, filepath.Join(supportBase, filepath.FromSlash(hookFile)), 1)
				wantCommand := loc.repoBase
				if machine {
					wantCommand = filepath.ToSlash(installedA)
				} else {
					rel, err := filepath.Rel(repo, installedA)
					if err != nil {
						t.Fatal(err)
					}
					wantCommand += filepath.ToSlash(rel)
				}
				if remaining[0] != wantCommand {
					t.Fatalf("remaining hook command = %q, want %q", remaining[0], wantCommand)
				}
				assertNativeSupportSnapshot(t, beforeDeselect, nativeSupportSnapshot(t, installedA, installedATarget, sentinel))
				if _, err := os.Lstat(installedB); !os.IsNotExist(err) {
					t.Fatalf("deselected hook support file still present at %s: %v", installedB, err)
				}
				if _, err := os.Stat(filepath.Dir(installedB)); !os.IsNotExist(err) {
					t.Fatalf("deselected hook support directory still present: %v", err)
				}
			})
		}
	}
}

func nativeHookSupportCollisionInputs(t *testing.T) (string, resolver.ResolvedArtifact, resolver.ResolvedArtifact, hookSupportPlan, string) {
	t.Helper()
	repo, _ := additiveSafetyEnv(t)
	provider := nativeSupportSource(t, "claude", "hooks/hooks.json", map[string]string{
		"hooks/hooks.json":       `{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"${CLAUDE_PLUGIN_ROOT}/scripts/check.sh"}]}]}`,
		"hooks/scripts/check.sh": "#!/bin/sh\necho source support\n",
	}, "affected")
	if err := os.Chmod(filepath.Join(provider.RegistryURL, "hooks", "scripts", "check.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	factoryHook := nativeSupportResolve(t, hcc.TargetFactory, false, []resolver.ResolvedArtifact{provider})[0]
	supportPlan, supportPath := nativeHookActivationSupportPath(t, factoryHook, hcc.TargetFactory, false, filepath.Join(repo, ".factory"))
	sibling, _ := namedHookFixture(t, config.RepoCommitted, hcc.TargetClaude, "sibling")
	return repo, factoryHook, sibling, supportPlan, supportPath
}

type nativeHookSupportPublicationFixture struct {
	repo           string
	factoryRoot    string
	nativePath     string
	statePath      string
	legacyPath     string
	oldSupportPath string
	manifestPath   string
	supportPath    string
	hook           resolver.ResolvedArtifact
	supportPlan    hookSupportPlan
	mode           config.MaterializationMode
}

func newNativeHookSupportPublicationFixture(t *testing.T, mode config.MaterializationMode) nativeHookSupportPublicationFixture {
	t.Helper()
	repo, hook, _, supportPlan, supportPath := nativeHookSupportCollisionInputs(t)
	factoryRoot := filepath.Join(repo, ".factory")
	nativePath := filepath.Join(factoryRoot, "hooks.json")
	legacyPath := filepath.Join(factoryRoot, "hooks", "hooks.json")
	oldSupportPath := filepath.Join(factoryRoot, "hooks", "scripts", "old.sh")
	oldCachePath := filepath.Join(cache.CacheDir(), "native-hook-manifest-fixture", "old.sh")
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	legacy, _ := nativeHookLegacyDocument(hcc.TargetFactory, "", "PreToolUse", "Execute", "${CLAUDE_PLUGIN_ROOT}/scripts/old.sh", false, false)
	if err := os.WriteFile(legacyPath, legacy, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(legacyPath, 0o640); err != nil {
		t.Fatal(err)
	}
	oldSupportBytes := []byte("old legacy support bytes\n")
	var oldSupportDigest string
	if mode == config.MaterializationModeSymlink {
		if err := os.MkdirAll(filepath.Dir(oldCachePath), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(oldCachePath, oldSupportBytes, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(oldCachePath, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(oldSupportPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(oldCachePath, oldSupportPath); err != nil {
			t.Fatal(err)
		}
		info, err := os.Lstat(oldSupportPath)
		if err != nil {
			t.Fatal(err)
		}
		linkTarget, err := os.Readlink(oldSupportPath)
		if err != nil {
			t.Fatal(err)
		}
		oldSupportDigest = nativeHookSymlinkSnapshotDigest(info.Mode(), linkTarget)
	} else {
		if err := os.MkdirAll(filepath.Dir(oldSupportPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(oldSupportPath, oldSupportBytes, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(oldSupportPath, 0o755); err != nil {
			t.Fatal(err)
		}
		info, err := os.Lstat(oldSupportPath)
		if err != nil {
			t.Fatal(err)
		}
		oldSupportDigest = portableBytesDigestWith(oldSupportBytes, info.Mode(), exactPortableModes)
	}
	manifest, err := loadPortableState(repo, false)
	if err != nil {
		t.Fatal(err)
	}
	manifest.add(hcc.TargetFactory, "hooks/scripts/old.sh", oldSupportDigest)
	if err := manifest.save(false); err != nil {
		t.Fatal(err)
	}
	store, err := ownership.Open(factoryRoot)
	if err != nil {
		t.Fatal(err)
	}
	return nativeHookSupportPublicationFixture{
		repo: repo, factoryRoot: factoryRoot, nativePath: nativePath, statePath: store.StateFile(),
		legacyPath: legacyPath, oldSupportPath: oldSupportPath,
		manifestPath: manifest.path, supportPath: supportPath, hook: hook, supportPlan: supportPlan, mode: mode,
	}
}

func seedNativeRepositorySupportLink(t *testing.T, mode config.MaterializationMode) (nativeHookSupportPublicationFixture, string) {
	t.Helper()
	fixture := newNativeHookSupportPublicationFixture(t, mode)
	report, err := Run(context.Background(), fixture.repo, []resolver.ResolvedArtifact{fixture.hook}, WithMaterializationModes(config.MaterializationModes{Project: mode, Machine: mode}))
	if err != nil || hasErrorDiagnostics(report.Diags) {
		t.Fatalf("seed source-owned native hook: %v / %v", err, report)
	}
	store, err := ownership.Open(fixture.factoryRoot)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := store.Proof("hooks.json")
	if err != nil || proof.OwnedCount() != 1 || len(proof.OwnedIDs()) != 1 {
		t.Fatalf("seed native source proof = %v / %+v", err, proof.OwnedIDs())
	}
	entry, ok := proof.Entry(proof.OwnedIDs()[0])
	if !ok || entry.Resource != fixture.hook.Name || entry.SourceDigest != fixture.supportPlan.sourceDigest {
		t.Fatalf("seed native source proof entry = %+v", entry)
	}
	manifestState, err := loadPortableState(fixture.repo, false)
	if err != nil {
		t.Fatal(err)
	}
	manifestRel, err := filepath.Rel(fixture.factoryRoot, fixture.supportPath)
	if err != nil {
		t.Fatal(err)
	}
	manifestKey := filepath.ToSlash(manifestRel)
	manifestState.remove(hcc.TargetFactory, manifestKey)
	if _, ok := manifestState.entry(hcc.TargetFactory, manifestKey); ok {
		t.Fatalf("repository symlink fixture still has portable copy ownership for %q", manifestKey)
	}
	if err := manifestState.save(false); err != nil {
		t.Fatal(err)
	}
	plans := materializePlans(hcc.TargetFactory, fixture.factoryRoot, fixture.supportPlan.artifacts, nil, false)
	var supportPlan *materializePlan
	var supportArtifact artifact.Artifact
	for i := range plans {
		for _, candidate := range plans[i].artifacts {
			if filepath.ToSlash(path.Join(plans[i].reportPrefix, candidate.Path)) == fixture.supportPlan.artifacts[0].Path {
				supportPlan = &plans[i]
				supportArtifact = candidate
				break
			}
		}
	}
	if supportPlan == nil {
		t.Fatal("captured support artifact has no Factory output plan")
	}
	cacheDir := cachedPlanDirectoryForOutput(outputKey{target: hcc.TargetFactory}, fixture.factoryRoot, *supportPlan, nil)
	if _, err := materializeArtifactLinkCache(cacheDir, supportPlan.artifacts, false, false); err != nil {
		t.Fatal(err)
	}
	cachePath := filepath.Join(cacheDir, filepath.FromSlash(supportArtifact.Path))
	outputPath := filepath.Join(supportPlan.outDir, filepath.FromSlash(supportArtifact.Path))
	if filepath.Clean(outputPath) != filepath.Clean(fixture.supportPath) {
		t.Fatalf("Factory support output = %q, want %q", outputPath, fixture.supportPath)
	}
	cacheBytes, cacheMode, _ := fileSnapshot(t, cachePath)
	if !bytes.Equal(cacheBytes, fixture.supportPlan.artifacts[0].Bytes) || cacheMode.Perm() != portableArtifactMode(fixture.supportPlan.artifacts[0].Mode) {
		t.Fatalf("generated cache file differs from captured support: mode=%o", cacheMode.Perm())
	}
	if err := os.Remove(fixture.supportPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(cachePath, fixture.supportPath); err != nil {
		t.Fatal(err)
	}
	return fixture, cachePath
}

func snapshotNativeRepositorySupportLink(t *testing.T, fixture nativeHookSupportPublicationFixture, extraRoots ...string) map[string]nativeSupportState {
	t.Helper()
	roots := []string{fixture.repo, filepath.Dir(fixture.statePath), cache.CacheDir()}
	roots = append(roots, extraRoots...)
	if target, err := os.Readlink(fixture.supportPath); err == nil {
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(fixture.supportPath), target)
		}
		roots = append(roots, target)
	} else if !os.IsNotExist(err) && !errors.Is(err, syscall.EINVAL) {
		t.Fatal(err)
	}
	return nativeSupportSnapshot(t, roots...)
}

func nativeSupportFileInfo(t *testing.T, path string) os.FileInfo {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func assertNativeSupportSameFile(t *testing.T, path string, before os.FileInfo) {
	t.Helper()
	after, err := os.Lstat(path)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("filesystem identity changed for %s: before=%v after=%v err=%v", path, before, after, err)
	}
}

func assertNativeRepositorySupportLinkSnapshot(t *testing.T, fixture nativeHookSupportPublicationFixture, before map[string]nativeSupportState, extraRoots ...string) {
	t.Helper()
	roots := []string{fixture.repo, filepath.Dir(fixture.statePath), cache.CacheDir()}
	roots = append(roots, extraRoots...)
	if link, ok := before[filepath.Clean(fixture.supportPath)]; ok && link.linkTarget != "" {
		target := link.linkTarget
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(fixture.supportPath), target)
		}
		roots = append(roots, filepath.Clean(target))
	}
	assertNativeSupportSnapshot(t, before, nativeSupportSnapshot(t, roots...))
}

func requireNativeHookSupportConflict(t *testing.T, report *Report) {
	t.Helper()
	for _, diagnostic := range report.Diags {
		if diagnostic.Code == diag.CodeMaterializeHookSupportConflict && diagnostic.Severity == diag.SeverityError && diagnostic.Target == string(hcc.TargetFactory) {
			return
		}
	}
	t.Fatalf("missing Factory %s refusal: %+v", diag.CodeMaterializeHookSupportConflict, report.Diags)
}

func reportHasHookSupportWrite(report *Report) bool {
	if report == nil {
		return false
	}
	for _, targetReport := range report.PerTarget {
		for _, path := range targetReport.Written {
			if strings.Contains(filepath.ToSlash(path), "hook-support/") {
				return true
			}
		}
	}
	for _, targetReport := range report.PerRoot {
		for _, path := range targetReport.Written {
			if strings.Contains(filepath.ToSlash(path), "hook-support/") {
				return true
			}
		}
	}
	return false
}

// spec: hook-resources/repository-support-conversion-check-writes-nothing
func TestNativeRepositoryHookSupportConversionCheckWritesNothing(t *testing.T) {
	fixture, cachePath := seedNativeRepositorySupportLink(t, config.MaterializationModeSymlink)
	before := snapshotNativeRepositorySupportLink(t, fixture)
	supportInfo := nativeSupportFileInfo(t, fixture.supportPath)
	nativeInfo := nativeSupportFileInfo(t, fixture.nativePath)
	ownerInfo := nativeSupportFileInfo(t, fixture.statePath)
	cacheInfo := nativeSupportFileInfo(t, cachePath)
	report, err := Run(context.Background(), fixture.repo, []resolver.ResolvedArtifact{fixture.hook}, WithMaterializationModes(config.MaterializationModes{Project: config.MaterializationModeSymlink, Machine: config.MaterializationModeSymlink}), WithDryRun())
	if err != nil || hasErrorDiagnostics(report.Diags) {
		t.Fatalf("conversion dry run: %v / %v", err, report)
	}
	if !reportHasHookSupportWrite(report) {
		t.Fatalf("conversion dry run did not report a pending support copy: %+v", report.PerTarget)
	}
	assertNativeRepositorySupportLinkSnapshot(t, fixture, before)
	assertNativeSupportSameFile(t, fixture.supportPath, supportInfo)
	assertNativeSupportSameFile(t, fixture.nativePath, nativeInfo)
	assertNativeSupportSameFile(t, fixture.statePath, ownerInfo)
	assertNativeSupportSameFile(t, cachePath, cacheInfo)
}

// spec: hook-resources/proven-repository-support-links-convert-with-recovery
func TestNativeRepositoryHookSupportConversionPreservesNativeGenerationSwap(t *testing.T) {
	fixture, _ := seedNativeRepositorySupportLink(t, config.MaterializationModeSymlink)
	_, nativeMode, _ := fileSnapshot(t, fixture.nativePath)
	foreignNative := []byte(`{"SessionStart":[]}` + "\n")
	var externalState map[string]nativeSupportState
	var callbackCalled bool
	fault := func(stage, destination string) error {
		if stage != "before-native-commit" || filepath.Clean(destination) != filepath.Clean(fixture.supportPath) {
			return nil
		}
		callbackCalled = true
		info, err := os.Lstat(destination)
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("repository support was not copied before native revalidation")
		}
		if err := os.WriteFile(fixture.nativePath, foreignNative, nativeMode.Perm()); err != nil {
			return err
		}
		if err := os.Chmod(fixture.nativePath, nativeMode.Perm()); err != nil {
			return err
		}
		externalState = nativeSupportSnapshot(t, fixture.repo, filepath.Dir(fixture.statePath), cache.CacheDir())
		return nil
	}
	report, err := Run(context.Background(), fixture.repo, []resolver.ResolvedArtifact{fixture.hook}, WithMaterializationModes(config.MaterializationModes{Project: config.MaterializationModeSymlink, Machine: config.MaterializationModeSymlink}), withNativeHookSupportWriteFault(fault))
	if err != nil || report == nil || !hasErrorDiagnostics(report.Diags) {
		t.Fatalf("native-generation conversion refusal: %v / %v", err, report)
	}
	if !callbackCalled || !diag.HasCode(report.Diags, diag.CodeOwnershipGenerationConflict) {
		t.Fatalf("native generation swap was not refused: called=%v diagnostics=%+v", callbackCalled, report.Diags)
	}
	nativeAfter, err := os.ReadFile(fixture.nativePath)
	if err != nil || !bytes.Equal(nativeAfter, foreignNative) {
		t.Fatalf("foreign Native generation changed after refusal: %q / %v", nativeAfter, err)
	}
	assertNativeSupportSnapshot(t, externalState, nativeSupportSnapshot(t, fixture.repo, filepath.Dir(fixture.statePath), cache.CacheDir()))
	copyBytes, copyMode, _ := fileSnapshot(t, fixture.supportPath)
	if !bytes.Equal(copyBytes, fixture.supportPlan.artifacts[0].Bytes) || copyMode.Perm() != portableArtifactMode(fixture.supportPlan.artifacts[0].Mode) {
		t.Fatalf("support copy after native-generation refusal = %q / %o", copyBytes, copyMode.Perm())
	}
	manifest, err := loadPortableState(fixture.repo, false)
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(fixture.factoryRoot, fixture.supportPath)
	if err != nil {
		t.Fatal(err)
	}
	entry, ok := manifest.entry(hcc.TargetFactory, filepath.ToSlash(rel))
	if !ok || entry.Digest != portableArtifactDigest(fixture.supportPlan.artifacts[0]) {
		t.Fatalf("support-first copy manifest entry = %+v, found=%v", entry, ok)
	}
}

// spec: hook-resources/unproven-or-unsafe-repository-support-links-are-preserved
func TestNativeRepositoryHookSupportSourceGenerationChangeRefusesOldLink(t *testing.T) {
	fixture, _ := seedNativeRepositorySupportLink(t, config.MaterializationModeSymlink)
	sourcePath := filepath.Join(fixture.hook.RegistryURL, "hooks", "scripts", "check.sh")
	changedSource := []byte("#!/bin/sh\necho source generation changed\n")
	if err := os.WriteFile(sourcePath, changedSource, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sourcePath, 0o755); err != nil {
		t.Fatal(err)
	}
	before := nativeSupportSnapshot(t, fixture.repo, filepath.Dir(fixture.statePath), cache.CacheDir(), fixture.hook.RegistryURL)
	report, err := Run(context.Background(), fixture.repo, []resolver.ResolvedArtifact{fixture.hook}, WithMaterializationModes(config.MaterializationModes{Project: config.MaterializationModeSymlink, Machine: config.MaterializationModeSymlink}))
	if err != nil || report == nil || !hasErrorDiagnostics(report.Diags) {
		t.Fatalf("source-generation conversion refusal: %v / %v", err, report)
	}
	requireNativeHookSupportConflict(t, report)
	assertNativeSupportSnapshot(t, before, nativeSupportSnapshot(t, fixture.repo, filepath.Dir(fixture.statePath), cache.CacheDir(), fixture.hook.RegistryURL))
	blocked := false
	for _, resource := range report.BlockedResources {
		blocked = blocked || resource.Target == hcc.TargetFactory && resource.Name == fixture.hook.Name
	}
	if !blocked {
		t.Fatalf("source-generation-changed hook was not blocked: %+v", report.BlockedResources)
	}
}

// spec: materialization/machine-scope-hook-command-uses-the-absolute-machine-root
func TestNativeHookRepoRootAliasPreservesMachineFactorySupport(t *testing.T) {
	_, home := additiveSafetyEnv(t)
	provider := nativeSupportSource(t, "claude", "hooks/hooks.json", nativeSupportClaudeFiles("${CLAUDE_PLUGIN_ROOT}/scripts/check.sh"), "user-factory-hook")
	selection := nativeSupportResolve(t, hcc.TargetFactory, true, []resolver.ResolvedArtifact{provider})
	if len(selection) != 1 || selection[0].Source != config.UserPersonal {
		t.Fatalf("user Factory selection = %+v", selection)
	}
	modes := config.MaterializationModes{Project: config.MaterializationModeSymlink, Machine: config.MaterializationModeSymlink}
	report, err := Run(context.Background(), home, selection, WithMaterializationModes(modes))
	if err != nil || hasErrorDiagnostics(report.Diags) {
		t.Fatalf("first machine sync: %v / %v", err, report)
	}
	factoryRoot := filepath.Join(home, ".factory")
	nativePath := filepath.Join(factoryRoot, "settings.local.json")
	loc := nativeSupportLocationFor(t, hcc.TargetFactory)
	loc.container = loc.userContainer
	commands := nativeSupportCommands(t, loc, nativePath, 1)
	if len(commands) != 1 || !strings.Contains(commands[0], "check.sh") {
		t.Fatalf("machine Native hook commands = %v, want the source-backed support script", commands)
	}
	supportPlan, supportPath := nativeHookActivationSupportPath(t, selection[0], hcc.TargetFactory, true, factoryRoot)
	if len(supportPlan.artifacts) == 0 {
		t.Fatal("source-backed user Factory hook produced no support artifacts")
	}
	if _, err := os.Lstat(supportPath); err != nil {
		t.Fatalf("machine support output is missing: %v", err)
	}
	snapshotRoots := []string{factoryRoot}
	for _, support := range supportPlan.artifacts {
		outputPath := filepath.Join(factoryRoot, filepath.FromSlash(support.Path))
		info, err := os.Lstat(outputPath)
		if err != nil {
			t.Fatalf("machine support artifact %s: %v", support.Path, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(outputPath)
			if err != nil {
				t.Fatalf("machine support link %s: %v", support.Path, err)
			}
			snapshotRoots = append(snapshotRoots, target)
		}
	}
	before := nativeSupportSnapshot(t, snapshotRoots...)
	store, err := ownership.Open(factoryRoot)
	if err != nil {
		t.Fatal(err)
	}
	stateBefore, stateMode, stateMtime := fileSnapshot(t, store.StateFile())

	_, autoOutputs, _, _, _ := buildWorkItems(selection, home, nil)
	repoKey := outputKey{target: hcc.TargetFactory, machineScope: false}
	machineKey := outputKey{target: hcc.TargetFactory, machineScope: true}
	if autoOutputs[repoKey] || !autoOutputs[machineKey] {
		t.Fatalf("automatic Native output keys = repo %v / machine %v, want repo absent and machine present", autoOutputs[repoKey], autoOutputs[machineKey])
	}
	repoSelection := nativeSupportResolve(t, hcc.TargetFactory, false, []resolver.ResolvedArtifact{provider})
	_, explicitOutputs, _, _, _ := buildWorkItems(repoSelection, home, nil)
	if !explicitOutputs[repoKey] {
		t.Fatal("explicit repo selection was dropped for its machine-root alias")
	}

	report, err = Run(context.Background(), home, selection, WithMaterializationModes(modes), WithDryRun())
	if err != nil || hasErrorDiagnostics(report.Diags) {
		t.Fatalf("second machine dry run: %v / %v", err, report)
	}
	assertNoMaterializeChanges(t, report)
	assertNativeSupportSnapshot(t, before, nativeSupportSnapshot(t, snapshotRoots...))
	assertFileUnchanged(t, store.StateFile(), stateBefore, stateMode, stateMtime)
	assertPathAbsent(t, filepath.Join(factoryRoot, "hooks", "hooks.json"))
}
