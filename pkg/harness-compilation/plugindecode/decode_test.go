package plugindecode_test

import (
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/plugindecode"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const agentSchemaID = "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json"

func writePackage(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func decode(t *testing.T, files map[string]string, format string) (*ir.Plugin, []*diag.Diagnostic, error) {
	t.Helper()
	return plugindecode.Decode(writePackage(t, files), format)
}

func memberKeys(p *ir.Plugin) []string {
	var keys []string
	for _, m := range p.Members {
		keys = append(keys, m.Key())
	}
	return keys
}

func hasCode(diags []*diag.Diagnostic, code string) bool {
	for _, d := range diags {
		if d != nil && d.Code == code {
			return true
		}
	}
	return false
}

// spec: plugin-portable-format/unsupported-agent-plugins-version-is-refused
func TestDecodeAgentPluginUnsupportedVersionRefused(t *testing.T) {
	plugin, diags, err := decode(t, map[string]string{
		"plugin.json":       `{"$schema": "https://agent-plugins.org/schemas/1.1.0/plugin.schema.json", "name": "demo"}`,
		"skills/s/SKILL.md": "---\nname: s\ndescription: d\n---\nbody\n",
	}, "agent-plugin")
	if err == nil && plugin != nil {
		t.Fatal("an unsupported Agent Plugins version must be refused")
	}
	if plugin != nil {
		t.Fatal("a refused package must not produce a plugin")
	}
	found := err != nil && strings.Contains(err.Error(), "plugin.format.version-unsupported")
	if !found {
		found = hasCode(diags, "plugin.format.version-unsupported")
	}
	if !found {
		t.Fatalf("want plugin.format.version-unsupported, err=%v diags=%v", err, diags)
	}
}

// spec: plugin-portable-format/invalid-required-manifest-field-rejects-the-package
func TestDecodeAgentPluginInvalidRequiredFieldRejects(t *testing.T) {
	plugin, _, err := decode(t, map[string]string{
		"plugin.json":       `{"$schema": "` + agentSchemaID + `"}`,
		"skills/s/SKILL.md": "---\nname: s\ndescription: d\n---\nbody\n",
	}, "agent-plugin")
	if err == nil || plugin != nil {
		t.Fatalf("a manifest without a valid required name must be rejected, plugin=%v err=%v", plugin, err)
	}
	if !strings.Contains(err.Error(), "plugin.format.manifest-invalid") {
		t.Fatalf("want plugin.format.manifest-invalid, got %v", err)
	}
}

// spec: plugin-portable-format/nested-skill-directories-are-not-discovered
func TestDecodeAgentPluginNestedSkillsNotDiscovered(t *testing.T) {
	plugin, _, err := decode(t, map[string]string{
		"plugin.json":             `{"$schema": "` + agentSchemaID + `", "name": "demo"}`,
		"skills/a/SKILL.md":       "---\nname: a\ndescription: d\n---\nbody\n",
		"skills/group/b/SKILL.md": "---\nname: b\ndescription: d\n---\nbody\n",
	}, "agent-plugin")
	if err != nil {
		t.Fatal(err)
	}
	keys := memberKeys(plugin)
	if len(keys) != 1 || keys[0] != "skill/a" {
		t.Fatalf("member keys = %v, want [skill/a]", keys)
	}
}

// spec: plugin-portable-format/invalid-skill-is-skipped-while-siblings-remain
func TestDecodeAgentPluginInvalidSkillSkipped(t *testing.T) {
	plugin, diags, err := decode(t, map[string]string{
		"plugin.json":          `{"$schema": "` + agentSchemaID + `", "name": "demo"}`,
		"skills/good/SKILL.md": "---\nname: good\ndescription: d\n---\nbody\n",
		"skills/bad/SKILL.md":  "---\nname: \"Not A Valid Name!!\"\ndescription: d\n---\nbody\n",
	}, "agent-plugin")
	if err != nil {
		t.Fatal(err)
	}
	keys := memberKeys(plugin)
	if len(keys) != 1 || keys[0] != "skill/good" {
		t.Fatalf("member keys = %v, want [skill/good]", keys)
	}
	if len(plugin.Invalid) == 0 {
		t.Fatal("the invalid skill must be recorded in Invalid")
	}
	if len(diags) == 0 {
		t.Fatal("the invalid skill must be reported with a diagnostic")
	}
}
