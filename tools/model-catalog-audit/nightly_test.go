package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func nightlyWorkflowSteps(t *testing.T, job string) []struct{ Name, Run string } {
	t.Helper()
	body, err := os.ReadFile("../../.github/workflows/harness-images.yml")
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Jobs map[string]struct {
			Steps []struct{ Name, Run string }
		}
	}
	if err := yaml.Unmarshal(body, &workflow); err != nil {
		t.Fatal(err)
	}
	return workflow.Jobs[job].Steps
}

func writeNightlyTree(t *testing.T) string {
	t.Helper()
	catalogs := map[string]string{}
	for _, s := range sources {
		if s.Domain != "" {
			continue
		}
		if catalogs[s.Harness] == "" {
			catalogs[s.Harness] = "schema: 1\nharness: " + s.Harness + "\nsurfaces: {subagent: {model_field: model}}\nevidence:\n  refs:\n"
		}
		catalogs[s.Harness] += "    - " + s.URL + "\n"
	}
	catalogs["claude"] += "models:\n  anthropic/claude-opus-5:\n    model: claude-opus-5\n"
	return writeProposeTree(t, catalogs)
}

// spec: model-catalog-audit/devin-release-corroborates-a-family
// spec: model-catalog-audit/unconfirmed-devin-family
func TestPublicDevinLeads(t *testing.T) {
	const listing = "https://raw.githubusercontent.com/router-for-me/CLIProxyAPI/main/internal/registry/models/devin_models.json"
	const release = "https://devin.ai/blog/gpt-6-3-astra"
	for _, tc := range []struct {
		name              string
		confirmed, usable bool
	}{
		{"confirmed with inventory", true, true},
		{"confirmed without inventory", true, false},
		{"unconfirmed with inventory", false, true},
		{"unconfirmed without inventory", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := writeNightlyTree(t)
			path := catalogPath("devin")
			before := readProposeFile(t, root, path)
			pages := map[string]string{
				listing:                        `{"devin":[{"id":"gpt-6-3-astra","thinking":{"levels":["max"]}},{"id":"../bad"},{"id":"fusion-other"}]}`,
				"https://devin.ai/sitemap.xml": `<urlset><url><loc>` + release + `</loc></url></urlset>`,
				release:                        `<meta name="description" content="GPT-6.3 Astra benchmarks for Devin CLI">`,
			}
			if tc.confirmed {
				pages[release] = "# GPT-6.3 Astra is now available in Devin\n\nGPT-6.3 Astra is now live in Devin Desktop and Devin CLI."
			}
			if tc.usable {
				pages[proposeSourceURL] = "| Claude API ID | `claude-opus-5` |"
			}
			fetch := func(_ context.Context, endpoint string) (fetched, error) {
				if body, ok := pages[endpoint]; ok {
					return fetched{Body: []byte(body), URL: endpoint}, nil
				}
				return fetched{}, errors.New("unavailable")
			}
			var report, body bytes.Buffer
			err := run([]string{"discover", "--root", root}, nil, &report, fetch, time.Now())
			if (err == nil) != tc.usable {
				t.Fatalf("discover error = %v, want success = %t", err, tc.usable)
			}
			if err := run([]string{"propose", "--root", root}, &report, &body, nil, time.Now()); err != nil {
				t.Fatal(err)
			}
			text := body.String()
			if !strings.Contains(text, listing) || !strings.Contains(text, "`gpt-6-3-astra`") || strings.Contains(text, release) != tc.confirmed ||
				strings.Contains(text, "fusion-other") || strings.Contains(text, "../bad") || readProposeFile(t, root, path) != before {
				t.Fatalf("incorrect advisory evidence: %s", text)
			}
		})
	}
}

// spec: model-catalog-audit/cursor-unavailable-alongside-usable-inventories
// spec: model-catalog-audit/no-usable-inventory
// spec: model-catalog-audit/no-actionable-additions
func TestNightlyPublicDiscovery(t *testing.T) {
	for _, tc := range []struct {
		name, claudePage, candidate string
	}{
		{"partial coverage", "| Claude API ID | `claude-sonnet-5-500` |", "claude-sonnet-5-500"},
		{"no usable inventory", "", ""},
		{"existing ID only", "| Claude API ID | `claude-opus-5` |", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := writeNightlyTree(t)
			const cursor = "https://cursor.com/docs/models-and-pricing.md"
			fetch := func(_ context.Context, endpoint string) (fetched, error) {
				switch endpoint {
				case proposeSourceURL:
					return fetched{Body: []byte(tc.claudePage), URL: endpoint}, nil
				case cursor:
					return fetched{Body: []byte(cursorDocsFixture), URL: endpoint}, nil
				default:
					return fetched{}, errors.New("offline fixture: source unavailable")
				}
			}
			now := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
			var out bytes.Buffer
			err := run([]string{"discover", "--root", root}, strings.NewReader(""), &out, fetch, now)
			if (err != nil) != (tc.claudePage == "") {
				t.Fatalf("discover error = %v for Claude evidence %q\n%s", err, tc.claudePage, out.String())
			}
			var r report
			if err := json.Unmarshal(out.Bytes(), &r); err != nil {
				t.Fatalf("discovery should produce diagnostic evidence even on outage: %v", err)
			}
			if r.Failed != (tc.claudePage == "") {
				t.Fatalf("failure reported for usable inventory or absent for outage: %t", r.Failed)
			}
			var cursorUnknown, candidate bool
			for _, s := range r.Sources {
				if s.Name == "cursor-models" {
					cursorUnknown = s.Status == "unknown" && len(s.Observed.Models) == 0 && hasFinding(s, "source.inventory-unparsed")
				}
				for _, f := range s.Findings {
					candidate = candidate || s.Harness == "claude" && f.Code == "catalog.model-missing" && f.Model == tc.candidate
				}
			}
			if !cursorUnknown || candidate != (tc.candidate != "") {
				t.Fatalf("Cursor unknown = %t, candidate %q found = %t", cursorUnknown, tc.candidate, candidate)
			}
			if tc.claudePage == "" {
				return
			}
			before := readProposeFile(t, root, catalogPath("claude"))
			if err := run([]string{"propose", "--root", root}, &out, &bytes.Buffer{}, nil, now); err != nil {
				t.Fatal(err)
			}
			after := readProposeFile(t, root, catalogPath("claude"))
			if tc.candidate != "" && !strings.Contains(after, "model: "+tc.candidate) {
				t.Fatalf("proposal omitted %s:\n%s", tc.candidate, after)
			}
			if tc.candidate == "" && after != before || !strings.Contains(after, "model: claude-opus-5") {
				t.Fatalf("proposal edited existing models:\n%s", after)
			}
		})
	}
}

// spec: model-catalog-audit/repeated-documentation-drift
func TestNightlyDocumentationTracking(t *testing.T) {
	var script string
	for _, step := range nightlyWorkflowSteps(t, "model-documentation-monitor") {
		if step.Name == "Track documentation drift" {
			script = step.Run
		}
	}
	if script == "" {
		t.Fatal("no independent documentation tracking step is wired")
	}
	temp := t.TempDir()
	const gh = `#!/bin/sh
set -eu
case "$1 $2" in
  'api --paginate') if [ -f "$RUNNER_TEMP/created" ]; then
    printf '%s\n' '[[{"number":9,"title":"Review upstream model documentation drift","user":{"id":41898282}}]]'
    else printf '%s\n' '[[]]'; fi ;;
  'issue create') [ ! -f "$RUNNER_TEMP/created" ]; touch "$RUNNER_TEMP/created" ;;
  'issue edit') [ "$3" = 9 ]; touch "$RUNNER_TEMP/updated" ;;
  *) exit 1 ;;
esac
while [ "$#" -gt 0 ]; do
  if [ "$1" = --body-file ]; then cp "$2" "$RUNNER_TEMP/issue-body"; break; fi
  shift
done
`
	if err := os.WriteFile(filepath.Join(temp, "gh"), []byte(gh), 0o755); err != nil {
		t.Fatal(err)
	}
	root := writeNightlyTree(t)
	before := readProposeFile(t, root, baselinesPath)
	for night, text := range []string{"Responds quickly", "Supports additional domains"} {
		var out bytes.Buffer
		err := run([]string{"documentation", "--root", root}, strings.NewReader(""), &out, func(_ context.Context, endpoint string) (fetched, error) {
			if endpoint == "https://cursor.com/docs/models-and-pricing.md" {
				page := cursorDocsFixture + "\n| Composer 3 | Cursor | $0 | " + text + " |"
				return fetched{Body: []byte(page), URL: endpoint}, nil
			}
			return fetched{}, errors.New("offline fixture: page unavailable")
		}, time.Date(2026, 12, 17+night, 0, 0, 0, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "cursor-models") || !strings.Contains(out.String(), "source.evidence-changed") || !strings.Contains(out.String(), "source.fetch-failed") {
			t.Fatalf("documentation drift and outage must be reported:\n%s", &out)
		}
		if err := os.WriteFile(filepath.Join(temp, "documentation.md"), out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), "bash", "-c", script)
		cmd.Env = append(os.Environ(), "PATH="+temp+string(os.PathListSeparator)+os.Getenv("PATH"),
			"RUNNER_TEMP="+temp, "GITHUB_REPOSITORY=Adyen/agent-marketplace",
			"GITHUB_STEP_SUMMARY="+filepath.Join(temp, "summary"))
		if log, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("track documentation: %v\n%s", err, log)
		}
		if got := readProposeFile(t, temp, "issue-body"); got != out.String() {
			t.Fatalf("issue body did not preserve the night's evidence:\n%s", got)
		}
	}
	readProposeFile(t, temp, "updated")
	if readProposeFile(t, root, baselinesPath) != before {
		t.Fatal("monitor rewrote reviewed baselines")
	}
}
