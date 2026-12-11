package materialize

import (
	"encoding/json"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/jsonc"
	targetmeta "github.com/Adyen/agent-marketplace/pkg/harness-compilation/target"
	"path/filepath"
	"testing"
)

type nativeHookJSONLayoutCase struct {
	name            string
	target          hcc.Target
	machineScope    bool
	root            func(repoRoot, home, codexHome string) string
	rel             string
	container       string
	legacyContainer string
	legacySet       bool
	shape           targetmeta.HookShape
	event           string
	otherEvent      string
	matcher         string
	envelope        map[string]any
}

func nativeHookJSONLayoutCases() []nativeHookJSONLayoutCase {
	return []nativeHookJSONLayoutCase{
		{name: "claude_repo", target: hcc.TargetClaude, root: func(repo, _, _ string) string { return filepath.Join(repo, ".claude") }, rel: "settings.json", container: "hooks", shape: targetmeta.HookShapeMatcherGroups, event: "PreToolUse", otherEvent: "PostToolUse", matcher: "Bash"},
		{name: "claude_machine", target: hcc.TargetClaude, machineScope: true, root: func(_, home, _ string) string { return filepath.Join(home, ".claude") }, rel: "settings.json", container: "hooks", shape: targetmeta.HookShapeMatcherGroups, event: "PreToolUse", otherEvent: "PostToolUse", matcher: "Bash"},
		{name: "factory_repo", target: hcc.TargetFactory, root: func(repo, _, _ string) string { return filepath.Join(repo, ".factory") }, rel: "hooks.json", shape: targetmeta.HookShapeMatcherGroups, event: "PreToolUse", otherEvent: "PostToolUse", matcher: "Execute"},
		{name: "factory_machine", target: hcc.TargetFactory, machineScope: true, root: func(_, home, _ string) string { return filepath.Join(home, ".factory") }, rel: "settings.local.json", container: "hooks", legacyContainer: "", legacySet: true, shape: targetmeta.HookShapeMatcherGroups, event: "PreToolUse", otherEvent: "PostToolUse", matcher: "Execute"},
		{name: "cursor_repo", target: hcc.TargetCursor, root: func(repo, _, _ string) string { return filepath.Join(repo, ".cursor") }, rel: "hooks.json", container: "hooks", shape: targetmeta.HookShapeEventHandlers, event: "preToolUse", otherEvent: "postToolUse", matcher: "^Shell$", envelope: map[string]any{"version": 1}},
		{name: "cursor_machine", target: hcc.TargetCursor, machineScope: true, root: func(_, home, _ string) string { return filepath.Join(home, ".cursor") }, rel: "hooks.json", container: "hooks", shape: targetmeta.HookShapeEventHandlers, event: "preToolUse", otherEvent: "postToolUse", matcher: "^Shell$", envelope: map[string]any{"version": 1}},
		{name: "gemini_repo", target: hcc.TargetGemini, root: func(repo, _, _ string) string { return filepath.Join(repo, ".gemini") }, rel: "settings.json", container: "hooks", shape: targetmeta.HookShapeMatcherGroups, event: "BeforeTool", otherEvent: "AfterTool", matcher: "^run_shell_command$"},
		{name: "gemini_machine", target: hcc.TargetGemini, machineScope: true, root: func(_, home, _ string) string { return filepath.Join(home, ".gemini") }, rel: "settings.json", container: "hooks", shape: targetmeta.HookShapeMatcherGroups, event: "BeforeTool", otherEvent: "AfterTool", matcher: "^run_shell_command$"},
		{name: "windsurf_repo", target: hcc.TargetWindsurf, root: func(repo, _, _ string) string { return repo }, rel: ".devin/hooks.json", container: "hooks", shape: targetmeta.HookShapeEventHandlers, event: "pre_run_command", otherEvent: "post_run_command"},
		{name: "windsurf_machine", target: hcc.TargetWindsurf, machineScope: true, root: func(_, home, _ string) string { return filepath.Join(home, ".codeium", "windsurf") }, rel: "hooks.json", container: "hooks", shape: targetmeta.HookShapeEventHandlers, event: "pre_run_command", otherEvent: "post_run_command"},
		{name: "devin_repo", target: hcc.TargetDevin, root: func(repo, _, _ string) string { return filepath.Join(repo, ".devin") }, rel: "hooks.v1.json", shape: targetmeta.HookShapeMatcherGroups, event: "PreToolUse", otherEvent: "PostToolUse", matcher: "^exec$"},
		{name: "devin_machine", target: hcc.TargetDevin, machineScope: true, root: func(_, home, _ string) string { return filepath.Join(home, ".config", "devin") }, rel: "config.json", container: "hooks", shape: targetmeta.HookShapeMatcherGroups, event: "PreToolUse", otherEvent: "PostToolUse", matcher: "^exec$"},
		{name: "codex_repo", target: hcc.TargetCodex, root: func(repo, _, _ string) string { return filepath.Join(repo, ".codex") }, rel: "hooks.json", container: "hooks", shape: targetmeta.HookShapeMatcherGroups, event: "PreToolUse", otherEvent: "PostToolUse", matcher: "^Bash$"},
		{name: "codex_machine", target: hcc.TargetCodex, machineScope: true, root: func(_, _, codexHome string) string { return codexHome }, rel: "hooks.json", container: "hooks", shape: targetmeta.HookShapeMatcherGroups, event: "PreToolUse", otherEvent: "PostToolUse", matcher: "^Bash$"},
	}
}

func nativeHookJSONCaseByName(t *testing.T, name string) nativeHookJSONLayoutCase {
	t.Helper()
	for _, tc := range nativeHookJSONLayoutCases() {
		if tc.name == name {
			return tc
		}
	}
	t.Fatalf("unknown native hook layout test case %q", name)
	return nativeHookJSONLayoutCase{}
}

func nativeHookJSONCaseFor(t *testing.T, target hcc.Target, machineScope bool) nativeHookJSONLayoutCase {
	t.Helper()
	for _, tc := range nativeHookJSONLayoutCases() {
		if tc.target == target && tc.machineScope == machineScope {
			return tc
		}
	}
	t.Fatalf("unknown native hook layout target %q", target)
	return nativeHookJSONLayoutCase{}
}

func nativeHookJSONTestEnvironment(t *testing.T) (repoRoot, home, codexHome string) {
	t.Helper()
	repoRoot, home = additiveSafetyEnv(t)
	codexHome = filepath.Join(t.TempDir(), "custom-codex-home")
	t.Setenv("CODEX_HOME", codexHome)
	return repoRoot, home, codexHome
}

func nativeHookJSONJSONString(value string) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func nativeHookJSONMatcherProperty(matcher string) string {
	if matcher == "" {
		return ""
	}
	return `"matcher":` + nativeHookJSONJSONString(matcher)
}

func nativeHookJSONGroup(command, matcher, custom string) string {
	fields := ""
	if matcher != "" {
		fields = nativeHookJSONMatcherProperty(matcher) + ","
	}
	fields += `"hooks":[{"type":"command","command":` + nativeHookJSONJSONString(command) + `}]`
	if custom != "" {
		fields += `,"custom":` + nativeHookJSONJSONString(custom)
	}
	return "{" + fields + "}"
}

func nativeHookJSONCommands(t *testing.T, data []byte, rel, container, eventName string, shape targetmeta.HookShape) []string {
	t.Helper()
	doc, err := jsonc.Parse(rel, data)
	if err != nil {
		t.Fatal("native hook JSON did not parse")
	}
	entries := doc.Root()
	if container != "" {
		var ok bool
		entries, ok = entries.Member(container)
		if !ok || entries.Kind() != jsonc.KindObject {
			t.Fatal("native hook container is missing")
		}
	}
	event, ok := entries.Member(eventName)
	if !ok || event.Kind() != jsonc.KindArray {
		t.Fatal("declared native hook event is missing or not an array")
	}
	var commands []string
	for i := 0; i < event.Len(); i++ {
		item, _ := event.Element(i)
		var handlers []*jsonc.Node
		switch shape {
		case targetmeta.HookShapeMatcherGroups:
			groupHandlers, present := item.Member("hooks")
			if !present || groupHandlers.Kind() != jsonc.KindArray {
				t.Fatal("matcher group has no hooks array")
			}
			for j := 0; j < groupHandlers.Len(); j++ {
				handler, _ := groupHandlers.Element(j)
				handlers = append(handlers, handler)
			}
		case targetmeta.HookShapeEventHandlers:
			handlers = append(handlers, item)
		default:
			t.Fatal("unexpected native hook test shape")
		}
		for _, handler := range handlers {
			commandNode, present := handler.Member("command")
			if !present {
				t.Fatal("native hook handler has no command")
			}
			var command string
			if err := json.Unmarshal(commandNode.Raw(), &command); err != nil {
				t.Fatal("native hook command is not a JSON string")
			}
			commands = append(commands, command)
		}
	}
	return commands
}

func nativeHookJSONReport() *Report {
	return &Report{PerTarget: make(map[hcc.Target]TargetReport)}
}

func seedNativeHookJSONLock(t *testing.T, root string) {
	t.Helper()
	store, err := ownership.Open(root)
	if err != nil {
		t.Fatal("open ownership store for lock baseline")
	}
	release, err := store.Lock()
	if err != nil {
		t.Fatal("create ownership lock baseline")
	}
	release()
}
