package devin

import (
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ingest"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"reflect"
	"sort"
	"testing"
	"testing/fstest"
)

func file(data string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(data)} }

// spec: hook-resources/undocumented-devin-event-keeps-its-name-with-a-diagnostic
// spec: hook-resources/devin-compaction-events-ingest-without-a-diagnostic
func TestHookIngest(t *testing.T) {
	thirty := 30
	tests := []struct {
		name      string
		src       fstest.MapFS
		wantHooks []wantHook
		wantCodes []string
	}{
		{
			name: "project hooks.v1.json carries the hook object directly",
			src: fstest.MapFS{".devin/hooks.v1.json": file(
				`{"PreToolUse":[{"type":"command","command":"echo pre","matcher":"Read","timeout":30}]}`)},
			wantHooks: []wantHook{{"PreToolUse-command", "PreToolUse", "Read", "command", "echo pre", "", &thirty}},
		},
		{
			name: "user config.json carries hooks under the hooks member",
			src: fstest.MapFS{".devin/config.json": file(
				`{"model":"sonnet","hooks":{"SessionEnd":[{"type":"prompt","prompt":"wrap up"}]}}`)},
			wantHooks: []wantHook{{"SessionEnd-prompt", "SessionEnd", "", "prompt", "", "wrap up", nil}},
		},
		{
			name: "every documented devin event reverses",
			src: fstest.MapFS{".devin/hooks.v1.json": file(
				`{"PermissionRequest":[{"type":"command","command":"a"}],` +
					`"PostCompaction":[{"type":"command","command":"b"}],` +
					`"SessionStart":[{"type":"command","command":"c"}],` +
					`"Stop":[{"type":"command","command":"d"}],` +
					`"UserPromptSubmit":[{"type":"command","command":"e"}]}`)},
			wantHooks: []wantHook{
				{"PermissionRequest-command", "PermissionRequest", "", "command", "a", "", nil},
				{"PostCompaction-command", "PostCompaction", "", "command", "b", "", nil},
				{"SessionStart-command", "SessionStart", "", "command", "c", "", nil},
				{"Stop-command", "Stop", "", "command", "d", "", nil},
				{"UserPromptSubmit-command", "UserPromptSubmit", "", "command", "e", "", nil},
			},
		},
		{
			name: "the claude matcher-group shape is accepted",
			src: fstest.MapFS{".devin/hooks.v1.json": file(
				`{"PostToolUse":[{"matcher":"Edit","hooks":[{"type":"command","command":"echo post"}]}]}`)},
			wantHooks: []wantHook{{"PostToolUse-command", "PostToolUse", "Edit", "command", "echo post", "", nil}},
		},
		{
			name: "an absent type defaults to command",
			src: fstest.MapFS{".devin/hooks.v1.json": file(
				`{"Stop":[{"command":"echo stop"}]}`)},
			wantHooks: []wantHook{{"Stop-command", "Stop", "", "command", "echo stop", "", nil}},
		},
		{
			name: "hooks from both canonical locations get unique names",
			src: fstest.MapFS{
				".devin/hooks.v1.json": file(`{"Stop":[{"type":"command","command":"first"}]}`),
				".devin/config.json":   file(`{"hooks":{"Stop":[{"type":"command","command":"second"}]}}`),
			},
			wantHooks: []wantHook{
				{"Stop-command", "Stop", "", "command", "first", "", nil},
				{"Stop-command-2", "Stop", "", "command", "second", "", nil},
			},
		},
		{
			name: "claude-family metadata members are not mistaken for events",
			src: fstest.MapFS{".devin/hooks.v1.json": file(
				`{"claudeHooksImported":true,"Stop":[{"type":"command","command":"echo stop"}]}`)},
			wantHooks: []wantHook{{"Stop-command", "Stop", "", "command", "echo stop", "", nil}},
		},
		{
			name: "an undocumented event is preserved and reported",
			src: fstest.MapFS{".devin/hooks.v1.json": file(
				`{"NoSuchEvent":[{"type":"command","command":"echo x"}]}`)},
			wantHooks: []wantHook{{"NoSuchEvent-command", "NoSuchEvent", "", "command", "echo x", "", nil}},
			wantCodes: []string{diag.CodeIngestDevinHookEventUnmappable},
		},
		{
			name: "devin compaction events ingest without a diagnostic",
			src: fstest.MapFS{".devin/hooks.v1.json": file(
				`{"PreCompact":[{"type":"command","command":"a","matcher":"auto"}],"PostCompact":[{"type":"command","command":"b"}]}`)},
			wantHooks: []wantHook{
				{"PostCompact-command", "PostCompact", "", "command", "b", "", nil},
				{"PreCompact-command", "PreCompact", "auto", "command", "a", "", nil},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bundle := mustLoad(t, tt.src)
			assertNoErrorDiagnostics(t, bundle)
			var got []wantHook
			for _, resource := range bundle.Resources {
				hook, ok := resource.(*ir.Hook)
				if !ok {
					t.Fatalf("resource type = %T, want *ir.Hook", resource)
				}
				got = append(got, wantHook{hook.Name(), hook.Event, hook.Matcher, hook.Type, hook.Command, hook.Prompt, hook.Timeout})
			}
			if !reflect.DeepEqual(got, tt.wantHooks) {
				t.Fatalf("hooks = %+v, want %+v", got, tt.wantHooks)
			}
			if codes := warningCodes(bundle); !reflect.DeepEqual(codes, tt.wantCodes) {
				t.Errorf("warning codes = %v, want %v", codes, tt.wantCodes)
			}
		})
	}
}

type wantHook struct {
	Name    string
	Event   string
	Matcher string
	Type    string
	Command string
	Prompt  string
	Timeout *int
}

func mustLoad(t *testing.T, src fstest.MapFS) *ingest.Bundle {
	t.Helper()
	bundle, err := LoadBundle(src)
	if err != nil {
		t.Fatalf("LoadBundle: %v", err)
	}
	return bundle
}

// warningCodes returns the codes of every non-info diagnostic except the
// always-present synthesized-manifest note, so a table can state exactly which
// losses a fixture is expected to report.
func warningCodes(bundle *ingest.Bundle) []string {
	var codes []string
	for _, d := range bundle.Diagnostics {
		if d.Severity == diag.SeverityInfo {
			continue
		}
		codes = append(codes, d.Code)
	}
	sort.Strings(codes)
	if len(codes) == 0 {
		return nil
	}
	return codes
}

func assertNoErrorDiagnostics(t *testing.T, bundle *ingest.Bundle) {
	t.Helper()
	for _, d := range bundle.Diagnostics {
		if d.Severity == diag.SeverityError {
			t.Fatalf("unexpected error diagnostic %s: %s", d.Code, d.Message)
		}
	}
}
