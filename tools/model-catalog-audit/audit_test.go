package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

const testCatalog = `schema: 1
harness: factory
evidence:
  checked: "2026-09-21"
  refs: [https://docs.factory.ai/models.md, https://docs.factory.ai/harness/subagents.md, unavailable, malformed, valid]
surfaces: {subagent: {model_field: model}}
models:
  anthropic/old:
    model: old
  anthropic/current:
    model: current
    aliases: [current-alias]
    reasoning:
      high: {effort: high}
families:
  anthropic/opus: {pin: anthropic/old}
`

// spec: model-catalog-audit/inventory-page-without-a-model-list
// spec: model-catalog-audit/inventory-page-with-a-model-list
func TestAuditContinuesAfterUnavailableAndMalformedSources(t *testing.T) {
	files := fstest.MapFS{catalogPath("factory"): &fstest.MapFile{Data: []byte(testCatalog)}}
	sources := []source{
		{Name: "unavailable", Harness: "factory", URL: "unavailable", Kind: "factory"},
		{Name: "malformed", Harness: "factory", URL: "malformed", Kind: "factory"},
		{Name: "valid", Harness: "factory", URL: "valid", Kind: "factory"},
	}
	result := audit(context.Background(), files, sources, nil, func(_ context.Context, url string) (fetched, error) {
		if url == "unavailable" {
			return fetched{}, errors.New("transport failed with private proxy detail")
		}
		body := "<html>Sign in</html>"
		if url == "valid" {
			body = "| Model | Model ID | Multiplier | Reasoning |\n| --- | --- | --- | --- |\n| Current | `current` | 1 | `high` |\n| Old | `old` | 1 | `low` |"
		}
		return fetched{Body: []byte(body), URL: url}, nil
	}, time.Now(), nil)
	if !result.Failed || len(result.Sources) != 3 || result.Sources[0].Status != "unknown" || result.Sources[1].Status != "unknown" || result.Sources[2].Status != "no-drift" {
		t.Fatalf("partial audit = %#v", result)
	}
	if result.Sources[0].Findings[0].Code != "source.fetch-failed" || result.Sources[1].Findings[0].Code != "source.inventory-unparsed" {
		t.Fatal("source failures must be distinguishable from drift")
	}
	if len(result.Sources[2].Observed.Models) == 0 {
		t.Fatal("parseable inventory must retain observed models")
	}
	if slices.ContainsFunc(result.Sources[2].Findings, func(f finding) bool { return f.Code == "source.inventory-unparsed" }) {
		t.Fatal("parseable inventory was reported as unparsed")
	}
	if strings.Contains(result.Sources[0].Findings[0].Message, "private") {
		t.Fatal("transport details leaked")
	}
}
