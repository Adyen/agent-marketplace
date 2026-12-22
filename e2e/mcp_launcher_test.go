package e2e_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const (
	launcherPolicy   = "mcp_launchers: [{origin: 'https://gateway.example', command: /opt/bin/launch}]"
	launcherRegistry = `{"mcpServers":{"demo":{"type":"http","url":"https://gateway.example/demo/mcp","headers":{"X-Two":"${TWO}","x-one":"${ONE}"}}}}`
)

var launcherOutputs = map[string]string{
	"claude":   ".claude.json",
	"factory":  ".factory/mcp.json",
	"cursor":   ".cursor/mcp.json",
	"windsurf": ".codeium/windsurf/mcp_config.json",
	"gemini":   ".gemini/settings.json",
	"devin":    ".config/devin/mcp_config.json",
	"opencode": ".config/opencode/opencode.json",
	"codex":    ".codex/config.toml",
}

func newLauncherEnv(t *testing.T, policy string, harnesses ...string) *Env {
	t.Helper()
	env := newEnv(t)
	env.InitGitRepo()
	registry := env.CreateBareRepo("launcher", map[string]string{".mcp.json": launcherRegistry})
	env.WriteOrgConfig(v4(policy))
	env.WriteGlobalConfig(v4(
		"harnesses: ["+strings.Join(harnesses, ", ")+"]",
		"sources: {team: {git: '"+registry+"', ref: main}}",
		"resources: {team: {include: [mcp/demo]}}",
	))
	return env
}

func launcherEntry(t *testing.T, env *Env, harness, section string) map[string]any {
	t.Helper()
	var document map[string]json.RawMessage
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join(env.home, launcherOutputs[harness]))), &document); err != nil {
		t.Fatalf("%s: %v", harness, err)
	}
	var servers map[string]map[string]any
	if err := json.Unmarshal(document[section], &servers); err != nil {
		t.Fatalf("%s: %v", harness, err)
	}
	if len(servers) != 1 {
		t.Fatalf("%s servers = %v, want only demo", harness, servers)
	}
	return servers["demo"]
}

// spec: mcp-launchers/eligible-server-runs-through-the-launcher-in-every-harness
func TestMcpLauncherEntryInEveryHarness(t *testing.T) {
	env := newLauncherEnv(t, launcherPolicy, "claude", "factory", "cursor", "windsurf", "gemini", "devin", "opencode", "codex")
	env.MustRunAM("sync")

	arguments := []any{"https://gateway.example/demo/mcp", "--header-env", "x-one=ONE", "--header-env", "X-Two=TWO"}
	stdio := func(one, two string, marked bool) map[string]any {
		entry := map[string]any{"command": "/opt/bin/launch", "args": arguments, "env": map[string]any{"ONE": one, "TWO": two}}
		if marked {
			entry["_managed_by"] = "agent-marketplace"
		}
		return entry
	}
	for harness, want := range map[string]map[string]any{
		"claude":   stdio("${ONE}", "${TWO}", true),
		"factory":  stdio("${ONE}", "${TWO}", true),
		"cursor":   stdio("${ONE}", "${TWO}", true),
		"windsurf": stdio("${env:ONE}", "${env:TWO}", true),
		"gemini":   stdio("${ONE}", "${TWO}", false),
		"devin":    stdio("${env:ONE}", "${env:TWO}", false),
	} {
		if got := launcherEntry(t, env, harness, "mcpServers"); !reflect.DeepEqual(got, want) {
			t.Errorf("%s entry = %#v, want %#v", harness, got, want)
		}
	}
	opencode := map[string]any{
		"type": "local", "command": append([]any{"/opt/bin/launch"}, arguments...),
		"environment": map[string]any{"ONE": "{env:ONE}", "TWO": "{env:TWO}"},
	}
	if got := launcherEntry(t, env, "opencode", "mcp"); !reflect.DeepEqual(got, opencode) {
		t.Errorf("opencode entry = %#v, want %#v", got, opencode)
	}
	const codex = "[mcp_servers.\"demo\"]\ncommand = '/opt/bin/launch'\n" +
		"args = ['https://gateway.example/demo/mcp', '--header-env', 'x-one=ONE', '--header-env', 'X-Two=TWO']\nenv_vars = ['ONE', 'TWO']\n"
	if got := readFile(t, filepath.Join(env.home, launcherOutputs["codex"])); strings.TrimSpace(got) != strings.TrimSpace(codex) {
		t.Errorf("codex entry = %q, want %q", got, codex)
	}
}

// spec: mcp-launchers/lifecycle-commands-agree-on-projected-entries
// spec: mcp-launchers/changing-launcher-policy-leaves-locks-unchanged
func TestMcpLauncherLifecycle(t *testing.T) {
	harnesses := []string{"claude", "factory", "devin", "codex"}
	env := newLauncherEnv(t, "", harnesses...)
	manual := filepath.Join(env.home, launcherOutputs["factory"])
	if err := os.MkdirAll(filepath.Dir(manual), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manual, []byte(`{"mcpServers":{"manual":{"command":"manual-tool"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	outputs := func() map[string]string {
		files := make(map[string]string, len(harnesses))
		for _, harness := range harnesses {
			files[harness] = readFile(t, filepath.Join(env.home, launcherOutputs[harness]))
		}
		return files
	}
	env.MustRunAM("sync")
	lock, remote := readFile(t, filepath.Join(env.home, ".agents", "lock.yaml")), outputs()
	assertLock := func() {
		t.Helper()
		if got := readFile(t, filepath.Join(env.home, ".agents", "lock.yaml")); got != lock {
			t.Fatalf("launcher policy changed the lock:\n%s\nwant:\n%s", got, lock)
		}
	}

	assertReported := func(inSync bool) {
		t.Helper()
		if check := env.RunAM("sync", "--check"); (check.ExitCode == 0) != inSync {
			t.Fatalf("sync --check exit = %d, want in sync = %t:\n%s", check.ExitCode, inSync, check.Combined)
		}
		if status := env.MustRunAM("status").Combined; strings.Contains(status, "DRIFT\nIn sync\n") != inSync ||
			strings.Contains(status, "DRIFT\n4 file(s) to write\n") == inSync {
			t.Fatalf("status does not report in sync = %t:\n%s", inSync, status)
		}
		if list := env.MustRunAM("list").Combined; strings.Contains(list, "4 resources out of sync") == inSync {
			t.Fatalf("list does not report in sync = %t:\n%s", inSync, list)
		}
	}

	env.WriteOrgConfig(v4(launcherPolicy))
	assertReported(false)
	env.MustRunAM("sync")
	assertLock()
	launched := outputs()
	for harness, body := range launched {
		if !strings.Contains(body, "/opt/bin/launch") {
			t.Errorf("%s was not projected:\n%s", harness, body)
		}
	}
	env.MustRunAM("sync")
	env.MustRunAM("sync", "--locked")
	assertReported(true)
	if got := outputs(); !reflect.DeepEqual(got, launched) {
		t.Fatalf("repeated sync changed output: %v", got)
	}

	env.WriteOrgConfig(v4())
	env.MustRunAM("sync")
	assertLock()
	if got := outputs(); !reflect.DeepEqual(got, remote) {
		t.Fatalf("removing the policy did not restore the remote entries: %v", got)
	}

	env.WriteOrgConfig(v4(launcherPolicy))
	env.MustRunAM("sync")
	configuration := readFile(t, filepath.Join(env.home, ".agents", "config.yaml"))
	env.MustRunAM("remove", "demo", "--kind", "mcp", "--scope", "user")
	assertGone := func(command string) {
		t.Helper()
		for harness, body := range outputs() {
			if strings.Contains(body, "demo") {
				t.Errorf("%s left the projected %s entry:\n%s", command, harness, body)
			}
		}
		if got := readFile(t, manual); !strings.Contains(got, "manual-tool") {
			t.Errorf("%s removed the unmanaged entry:\n%s", command, got)
		}
	}
	assertGone("remove")

	env.WriteGlobalConfig(configuration)
	env.MustRunAM("sync")
	env.MustRunAM("deinit", "--scope", "user")
	assertGone("deinit")
}

// spec: mcp-launchers/repair-uses-the-projected-entry
func TestMcpLauncherRepair(t *testing.T) {
	env := newLauncherEnv(t, launcherPolicy, "codex")
	env.MustRunAM("lock")
	aggregate := filepath.Join(env.home, launcherOutputs["codex"])
	if err := os.MkdirAll(filepath.Dir(aggregate), 0o755); err != nil {
		t.Fatal(err)
	}
	const different = "[mcp_servers.demo]\ncommand = 'handwritten'\n"
	const exact = "# handwritten\n[mcp_servers.demo]\ncommand = '/opt/bin/launch'\n" +
		"args = ['https://gateway.example/demo/mcp', '--header-env', 'x-one=ONE', '--header-env', 'X-Two=TWO']\nenv_vars = ['ONE', 'TWO']\n"
	for _, body := range []string{different, exact} {
		if err := os.WriteFile(aggregate, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		repair := env.RunAM("doctor", "--repair", "--yes")
		if adopted := strings.Contains(repair.Combined, "adopted 1"); adopted != (body == exact) {
			t.Fatalf("adopted = %t for this entry (exit %d):\n%s\n%s", adopted, repair.ExitCode, body, repair.Combined)
		}
		if got := readFile(t, aggregate); got != body {
			t.Fatalf("unattended repair changed the aggregate:\n%s", got)
		}
	}
	env.MustRunAM("sync")
	if err := os.WriteFile(aggregate, []byte(strings.ReplaceAll(exact, "/opt/bin/launch", "edited")), 0o600); err != nil {
		t.Fatal(err)
	}
	if check := env.RunAM("sync", "--check"); check.ExitCode != 1 {
		t.Fatalf("edited owned entry was not reported as drift (exit %d):\n%s", check.ExitCode, check.Combined)
	}
}

// spec: mcp-launchers/plugin-members-stay-remote
func TestMcpLauncherLeavesPluginMembersRemote(t *testing.T) {
	for _, delivery := range []string{"decompose", "native"} {
		t.Run(delivery, func(t *testing.T) {
			env := newEnv(t)
			env.InitGitRepo()
			env.WriteGlobalConfig(v4("harnesses: [claude]"))
			env.WriteFile("/workspace/vendor/kit/.claude-plugin/plugin.json", `{"name":"kit"}`)
			env.WriteFile("/workspace/vendor/kit/.mcp.json", launcherRegistry)
			env.WriteRepoConfig(v4(
				"sources: {vendor: {directory: ./vendor/kit, format: claude-plugin}}",
				"resources: {vendor: [{kind: plugin, name: kit, delivery: "+delivery+"}]}",
			))
			env.WriteFile("/workspace/catalogs/claude.yaml", nativePluginCatalog("claude"))
			catalog := nativeCatalogEnv(env.mustResolvePath("/workspace/catalogs/claude.yaml"))
			output := filepath.Join(env.workspace, ".mcp.json")
			if delivery == "native" {
				output = filepath.Join(env.home, ".local", "state", "agent-marketplace")
			}
			snapshot := func() string {
				t.Helper()
				if result := env.RunAMWithEnv(catalog, "sync"); result.ExitCode != 0 {
					t.Fatalf("sync failed (exit %d):\n%s", result.ExitCode, result.Combined)
				}
				var contents strings.Builder
				err := filepath.WalkDir(output, func(path string, entry os.DirEntry, err error) error {
					if err == nil && entry.Type().IsRegular() && entry.Name() == ".mcp.json" {
						contents.WriteString(path + "\n" + readFile(t, path))
					}
					return err
				})
				if err != nil {
					t.Fatal(err)
				}
				return contents.String()
			}
			before := snapshot()
			if !strings.Contains(before, "https://gateway.example/demo/mcp") {
				t.Fatalf("fixture did not deliver the plugin server: %q", before)
			}
			env.WriteOrgConfig(v4(launcherPolicy))
			if after := snapshot(); after != before {
				t.Fatalf("launcher policy changed plugin output:\n%s\nwant:\n%s", after, before)
			}
			if check := env.RunAMWithEnv(catalog, "sync", "--check"); check.ExitCode != 0 {
				t.Fatalf("plugin output drifted (exit %d):\n%s", check.ExitCode, check.Combined)
			}
		})
	}
}
