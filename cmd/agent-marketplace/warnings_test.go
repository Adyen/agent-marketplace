package main

import (
	"bytes"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"reflect"
	"strings"
	"testing"
)

type testResourceWarning struct {
	resource string
	message  string
	dedupKey string
}

type testRemediableResourceWarning struct {
	testResourceWarning
	remediation string
}

func (w testRemediableResourceWarning) Remediation() string { return w.remediation }

func (w testResourceWarning) Error() string {
	if w.message != "" {
		return w.message
	}
	return "resource was dropped"
}

func (w testResourceWarning) Resource() string { return w.resource }

func (w testResourceWarning) DedupKey() string {
	if w.dedupKey != "" {
		return w.dedupKey
	}
	return "drop\x00" + w.resource
}

func hasEmptyRemediationLine(output string) bool {
	for _, line := range strings.Split(output, "\n") {
		if strings.TrimSpace(line) == "→" {
			return true
		}
	}
	return false
}

// spec: command-error-output/issues-without-remediation-print-no-empty-remediation-line
func TestWriteSyncIssuesSkipsEmptyRemediation(t *testing.T) {
	issue := testRemediableResourceWarning{
		testResourceWarning: testResourceWarning{resource: "resource-a", message: "empty remediation"},
	}
	group := groupWarnings([]error{issue})[0]
	for _, write := range []func(*bytes.Buffer) error{
		func(out *bytes.Buffer) error { return writeGroupedWarnings(out, []error{issue}, false) },
		func(out *bytes.Buffer) error { return writeSyncIssues(out, []error{issue}, false, "warning:") },
		func(out *bytes.Buffer) error { return writeSyncIssue(out, group, false, "warning:", "", true) },
	} {
		var out bytes.Buffer
		if err := write(&out); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "empty remediation") || hasEmptyRemediationLine(out.String()) {
			t.Fatalf("single issue was missing or printed an empty remediation line: %q", out.String())
		}
	}
}

// spec: resource-prerequisites/remediation-with-hints
func TestWriteGroupedWarningsIncludesRequirementRemediation(t *testing.T) {
	warning := &resolver.UnmetRequirementWarning{
		ResourceKind: ir.KindSkill,
		ResourceName: "smoke-test-kb",
		Requirement: catalog.Requirement{
			Kind:     ir.KindMcpServer,
			Name:     "genai-atlassian",
			Registry: "git@example.com:agents/registry.git",
			Path:     "integrations",
		},
	}

	var out bytes.Buffer
	if err := writeGroupedWarnings(&out, []error{warning}, false); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !strings.Contains(got, `agent-marketplace install genai-atlassian --kind mcp --from git@example.com:agents/registry.git --path integrations`) {
		t.Fatalf("requirement remediation missing:\n%s", got)
	}
	warning.Requirement.Name = "audit$(inert-value)"
	out.Reset()
	if err := writeGroupedWarnings(&out, []error{warning}, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `agent-marketplace install 'audit$(inert-value)' --kind mcp`) {
		t.Fatalf("human-readable prerequisite sink lost literal quoting: %s", out.String())
	}
}

// spec: resource-prerequisites/rows-are-sorted
func TestSplitRequirementWarningsSortsRows(t *testing.T) {
	newWarning := func(resourceKind ir.ResourceKind, resourceName string, reqKind ir.ResourceKind, reqName string) error {
		return &resolver.UnmetRequirementWarning{
			ResourceKind: resourceKind,
			ResourceName: resourceName,
			Requirement:  catalog.Requirement{Kind: reqKind, Name: reqName},
		}
	}
	errs := []error{
		newWarning(ir.KindSkill, "zulu", ir.KindMcpServer, "second-mcp"),
		newWarning(ir.KindSkill, "alpha", ir.KindMcpServer, "docs"),
		newWarning(ir.KindSkill, "zulu", ir.KindSkill, "first-skill"),
	}

	rows, other := splitRequirementWarnings(errs)
	if len(other) != 0 {
		t.Fatalf("splitRequirementWarnings() non-requirement errors = %v, want none", other)
	}
	got := make([][2]string, 0, len(rows))
	for _, row := range rows {
		got = append(got, [2]string{row.Resource, row.Requirement})
	}
	want := [][2]string{
		{"skill:alpha", "mcp:docs"},
		{"skill:zulu", "mcp:second-mcp"},
		{"skill:zulu", "skill:first-skill"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("splitRequirementWarnings() rows = %v, want %v", got, want)
	}
}
