package harnesscompile

import (
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ingest"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"testing"
)

// assertSkippedResources compares a skip list exactly: same length, same order,
// same kinds, names, and diagnostic codes.
func assertSkippedResources(t *testing.T, got, want []SkippedResource) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("skipped = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i].Kind != want[i].Kind || got[i].Name != want[i].Name {
			t.Errorf("skipped[%d] = %s %q, want %s %q", i, got[i].Kind, got[i].Name, want[i].Kind, want[i].Name)
		}
		if len(got[i].Codes) != len(want[i].Codes) {
			t.Errorf("skipped[%d] codes = %v, want %v", i, got[i].Codes, want[i].Codes)
			continue
		}
		for j := range want[i].Codes {
			if got[i].Codes[j] != want[i].Codes[j] {
				t.Errorf("skipped[%d] code[%d] = %q, want %q", i, j, got[i].Codes[j], want[i].Codes[j])
			}
		}
	}
}

// devinHook is a small IR hook builder for the bundle-level hook tests. Hooks
// are driven from IR rather than a Claude source layout because the layout
// loader derives hook names from the event and would make it impossible to
// express "two differently named hooks with one behavior", which is precisely
// the deduplication case under test.
func devinHook(name, event, matcher, command string, options ...ir.HookOption) *ir.Hook {
	source := ir.SourceRef{File: "hooks/hooks.json", Line: 1}
	if matcher != "" {
		return ir.NewHookWithMatcherOptions(name, event, matcher, command, "command", nil, source, options...)
	}
	return ir.NewHookWithOptions(name, event, command, "command", nil, source, options...)
}

// TestDevinBundleBadHookDoesNotSuppressGoodOnes is the "skip only bad entries"
// contract. Plan, error behavior: "Within valid aggregate JSON, invalid or
// conflicting desired entries are skipped while other valid entries are patched
// atomically."
//
// The four entry-skip hook.devin.* codes are ERRORS since bead
// agent-marketplace-5exj.20, so this case runs straight through the
// per-resource error contract: each bad hook is reported as an error and named
// in Result.Skipped, the aggregate omits exactly those entries, and the skill,
// the subagent, and the one good hook are published untouched.
// spec: hook-resources/a-bad-devin-hook-does-not-suppress-good-ones
func TestDevinBundleBadHookDoesNotSuppressGoodOnes(t *testing.T) {
	result, err := compileBundleFromIR(&ingest.Bundle{
		Resources: []ir.Resource{
			ir.NewSkill("demo", "Demo skill", "Body\n", nil, nil, ir.SourceRef{}),
			ir.NewSubagent("demo-agent", "Demo subagent", "Body\n", "sonnet", nil, "", nil, "", nil, ir.SourceRef{}),
			devinHook("good", "PreToolUse", "Read", "guard.sh"),
			devinHook("unmappable-event", "SubagentStop", "", "never.sh"),
			devinHook("matcher-on-non-tool-event", "SessionStart", "Read", "never.sh"),
			ir.NewHook("bad-type", "PreToolUse", "never.sh", "http", nil, ir.SourceRef{}),
			ir.NewHook("no-payload", "PreToolUse", "", "command", nil, ir.SourceRef{}),
		},
	}, TargetDevin)
	if err != nil {
		t.Fatalf("compileBundleFromIR(devin): %v", err)
	}
	if !diag.HasErrors(result.Diagnostics) {
		t.Fatalf("a skipped hook entry must be reported as an error so sync exits non-zero: %+v", result.Diagnostics)
	}
	assertSkippedResources(t, result.Skipped, []SkippedResource{
		{Kind: KindHook, Name: "unmappable-event", Codes: []string{diag.CodeHookDevinEventUnmappable}},
		{Kind: KindHook, Name: "matcher-on-non-tool-event", Codes: []string{diag.CodeHookMatcherUntranslatable}},
		{Kind: KindHook, Name: "bad-type", Codes: []string{diag.CodeHookDevinUnsupportedType}},
		{Kind: KindHook, Name: "no-payload", Codes: []string{diag.CodeHookDevinPayloadMissing}},
	})

	want := map[string]string{
		"skills/demo/SKILL.md": "---\nname: demo\ndescription: Demo skill\n---\nBody\n",
		"agents/demo-agent.md": "---\nname: demo-agent\ndescription: Demo subagent\nmodel: sonnet\n---\nBody\n",
		"hooks.v1.json": `{
  "PreToolUse": [
    {
      "hooks": [
        {
          "command": "guard.sh",
          "type": "command"
        }
      ],
      "matcher": "^read$"
    }
  ]
}`,
	}
	if len(result.Artifacts) != len(want) {
		t.Fatalf("artifacts = %v, want %d", artifactPaths(result.Artifacts), len(want))
	}
	for _, a := range result.Artifacts {
		expected, ok := want[a.Path]
		if !ok {
			t.Errorf("unexpected artifact path %q", a.Path)
			continue
		}
		if got := string(a.Bytes); got != expected {
			t.Errorf("artifact %q =\n%s\nwant\n%s", a.Path, got, expected)
		}
	}

	wantDiags := map[string]string{
		"unmappable-event":          diag.CodeHookDevinEventUnmappable,
		"matcher-on-non-tool-event": diag.CodeHookMatcherUntranslatable,
		"bad-type":                  diag.CodeHookDevinUnsupportedType,
		"no-payload":                diag.CodeHookDevinPayloadMissing,
	}
	seen := make(map[string]bool, len(wantDiags))
	for _, d := range result.Diagnostics {
		code, expected := wantDiags[d.Resource]
		if !expected {
			continue
		}
		if d.Code != code {
			t.Errorf("resource %q diagnostic code = %q, want %q", d.Resource, d.Code, code)
		}
		if d.Severity != SeverityError {
			t.Errorf("resource %q diagnostic severity = %v, want %v", d.Resource, d.Severity, SeverityError)
		}
		if d.Target != string(TargetDevin) {
			t.Errorf("resource %q diagnostic target = %q, want %q", d.Resource, d.Target, TargetDevin)
		}
		seen[d.Resource] = true
	}
	for resource := range wantDiags {
		if !seen[resource] {
			t.Errorf("missing diagnostic for skipped hook %q: %+v", resource, result.Diagnostics)
		}
	}
}

func artifactPaths(artifacts []Artifact) []string {
	paths := make([]string, 0, len(artifacts))
	for _, a := range artifacts {
		paths = append(paths, a.Path)
	}
	return paths
}
