package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/bubbletea/v2"
	"charm.land/glamour/v2"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/session"
	ansi "github.com/charmbracelet/x/ansi"

	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
)

// These tests pin down the right-pane rendering contract:
// the detail panel must describe the skill the cursor is actually on in
// the left-pane tree (m.flatItems[m.cursor]), NOT m.filteredRows[m.cursor].
// Those two indices diverge as soon as section headers sit above a skill.
// Further, when the cursor is on a section header, the detail panel must
// not pretend a skill is hovered.

func TestRenderDetailMatchesHoveredSkillAcrossSectionHeaders(t *testing.T) {
	// Two rows live in different top-level scope sections, so the
	// resulting flatItems layout is e.g.
	//   0: section "Global"
	//   1: section "security"   (sub-section)
	//   2: skill  "audit"
	//   3: section "Project"
	//   4: section "infra"      (sub-section)
	//   5: skill  "deploy"
	// Placing the cursor on index 5 (skill "deploy") must render details
	// for "deploy", not filteredRows[5] (which is out of range).
	m := NewModel("/repo", "/home")
	m.rows = []row{
		mkRow("audit", withGlobal, withRegistry("sec.git", "security")),
		mkRow("deploy", withProject, withRegistry("infra.git", "infra")),
	}
	m.filteredRows = m.rows
	m.rebuildFlatItems()

	// Locate the "deploy" skill flatItem.
	idx := -1
	for i, it := range m.flatItems {
		if it.Kind == flatArtifact && it.Row.Artifact.Name == "deploy" {
			idx = i
			break
		}
	}
	if idx < 0 {
		t.Fatalf("could not find deploy skill in flatItems: %+v", m.flatItems)
	}
	m.cursor = idx

	out := renderDetail(m)
	if !contains(out, "deploy") {
		t.Fatalf("renderDetail should describe hovered skill 'deploy', got:\n%s", out)
	}
	// The mismatched row at filteredRows[idx] (out of range or wrong row)
	// must NOT leak through. In particular, 'audit' details should not show
	// when hovering 'deploy'.
	if contains(out, "audit") {
		t.Fatalf("renderDetail for cursor on 'deploy' must not show 'audit':\n%s", out)
	}
}

func TestRenderDetailShowsPlaceholderWhenCursorOnSectionHeader(t *testing.T) {
	m := NewModel("/repo", "/home")
	m.rows = []row{
		mkRow("audit", withGlobal, withRegistry("sec.git", "security")),
	}
	m.filteredRows = m.rows
	m.rebuildFlatItems()

	// Cursor on the top-level "Global" section header.
	m.cursor = 0
	if m.flatItems[m.cursor].Kind != flatSection {
		t.Fatalf("precondition: cursor 0 should be a section header, got %+v", m.flatItems[m.cursor])
	}

	out := renderDetail(m)
	// Must not render skill metadata for the filteredRows[0] accident.
	if contains(out, "audit") {
		t.Fatalf("renderDetail must not show skill details when cursor is on a section header, got:\n%s", out)
	}
}

func TestRenderDetailShowsResourceKindAndName(t *testing.T) {
	m := NewModel("/repo", "/home")
	m.rows = []row{
		mkRow("worker-generic", withGlobal, withKind(ir.KindSubagent), withRegistry("agents.git", "agents")),
	}
	m.filteredRows = m.rows
	m.rebuildFlatItems()
	for i, it := range m.flatItems {
		if it.Kind == flatArtifact {
			m.cursor = i
			break
		}
	}

	out := renderDetail(m)
	for _, want := range []string{"Kind:", "subagent", "Name:", "worker-generic"} {
		if !contains(out, want) {
			t.Fatalf("renderDetail output missing %q:\n%s", want, out)
		}
	}
	if contains(out, "Artifact:") {
		t.Fatalf("renderDetail should not label every resource as Artifact:\n%s", out)
	}
}

// spec: tui-rendering/undescribed-mcp-server-renders-a-secret-safe-summary-in-detail
func TestRenderDetailUsesSecretSafeMCPFallback(t *testing.T) {
	const (
		urlPassword = "synthetic-url-password"
		querySecret = "synthetic-query-secret"
		headerValue = "synthetic-header-secret"
		oauthSecret = "synthetic-oauth-secret"
		envValue    = "synthetic-env-secret"
		argValue    = "synthetic-argument-secret"
	)
	remote := mkRow("remote-summary", withKind(ir.KindMcpServer))
	remote.Artifact.Resource = ir.NewMcpServerWithOptions(
		"remote-summary", "", nil,
		map[string]string{"TOKEN": envValue}, nil, ir.SourceRef{},
		ir.WithMcpURL("https://user:"+urlPassword+"@example.invalid/mcp?token="+querySecret+"#synthetic-fragment"),
		ir.WithMcpHeaders(map[string]string{"Authorization": headerValue}),
		ir.WithMcpOAuth("synthetic-client", oauthSecret, ""),
	)
	stdio := mkRow("stdio-summary", withKind(ir.KindMcpServer))
	stdio.Artifact.Resource = ir.NewMcpServer(
		"stdio-summary", "/opt/mcp-tools/bin/npx",
		[]string{"-y", "@org/mcp-server", "--token", argValue},
		map[string]string{"TOKEN": envValue}, nil, ir.SourceRef{},
	)
	ambiguous := mkRow("ambiguous-summary", withKind(ir.KindMcpServer))
	ambiguous.Artifact.Resource = ir.NewMcpServer(
		"ambiguous-summary", "/usr/bin/tool --token base64/"+argValue, nil, nil, nil, ir.SourceRef{},
	)
	malformed := mkRow("malformed-summary", withKind(ir.KindMcpServer))
	malformed.Artifact.Resource = ir.NewMcpServerWithOptions(
		"malformed-summary", "", nil, nil, nil, ir.SourceRef{},
		ir.WithMcpURL("https://example.invalid/%zz?token="+querySecret),
	)

	renderers := []struct {
		name string
		view func(row) string
	}{
		{name: "selected resource", view: func(r row) string { return renderDetail(modelWithSelectedRow(t, r)) }},
		{name: "Marketplace metadata", view: func(r row) string { return renderMarketplaceDetailContent(newTheme(true), r) }},
	}
	assertVisible := func(tb *testing.T, name, output, expected string, forbidden ...string) {
		tb.Helper()
		if !strings.Contains(output, expected) {
			tb.Fatalf("%s did not render the expected MCP summary", name)
		}
		for _, value := range forbidden {
			if strings.Contains(output, value) {
				tb.Fatalf("%s rendered a sensitive MCP value", name)
			}
		}
	}
	for _, renderer := range renderers {
		t.Run(renderer.name+"/remote", func(t *testing.T) {
			out := ansi.Strip(renderer.view(remote))
			assertVisible(t, renderer.name, out, "Remote MCP server: https://example.invalid/mcp",
				"https://user:", urlPassword, querySecret, "synthetic-fragment", headerValue, oauthSecret, envValue)
		})
		t.Run(renderer.name+"/stdio", func(t *testing.T) {
			out := ansi.Strip(renderer.view(stdio))
			assertVisible(t, renderer.name, out, "Command: npx", "mcp-tools", "-y", "@org/mcp-server", "--token", argValue, envValue)
		})
		t.Run(renderer.name+"/ambiguous stdio", func(t *testing.T) {
			out := ansi.Strip(renderer.view(ambiguous))
			if strings.Contains(out, "Command:") || strings.Contains(out, argValue) {
				t.Fatalf("%s rendered an ambiguous MCP command", renderer.name)
			}
		})
		t.Run(renderer.name+"/malformed URL", func(t *testing.T) {
			out := ansi.Strip(renderer.view(malformed))
			if strings.Contains(out, "example.invalid") || strings.Contains(out, querySecret) {
				t.Fatalf("%s rendered an invalid MCP URL", renderer.name)
			}
		})
	}
}

func TestRenderDetailShowsPluginMemberMCPDescription(t *testing.T) {
	const description = "Searches internal plugin documentation."
	memberServer := ir.NewMcpServerWithOptions(
		"docs-mcp", "npx", []string{"-y", "@org/docs-mcp"}, nil, nil, ir.SourceRef{File: ".mcp.json"},
		ir.WithMcpDescription(description),
	)
	plugin := &ir.Plugin{
		Members: []ir.PluginMember{{Resource: memberServer}},
	}
	parent := mkRow("docs-plugin", withKind(ir.KindPlugin))
	children := pluginMemberRows(parent, plugin)
	if len(children) != 1 {
		t.Fatalf("pluginMemberRows returned %d rows, want 1", len(children))
	}
	if children[0].Artifact.Description != "" {
		t.Fatalf("expected plugin member row Artifact.Description to be empty, got %q", children[0].Artifact.Description)
	}
	for _, tc := range []struct {
		name string
		out  string
	}{
		{name: "selected resource", out: ansi.Strip(renderDetail(modelWithSelectedRow(t, children[0])))},
		{name: "Marketplace metadata", out: ansi.Strip(renderMarketplaceDetailContent(newTheme(true), children[0]))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(tc.out, description) {
				t.Fatalf("%s did not render plugin member MCP description:\n%s", tc.name, tc.out)
			}
			if strings.Contains(tc.out, "Command:") {
				t.Fatalf("%s fell back to Command summary despite authored description:\n%s", tc.name, tc.out)
			}
		})
	}
}

// spec: tui-navigation/expanding-a-collection-shows-its-mcp-servers-and-skills
func TestRenderDetailListsCollectionMembersAndIncludedCollections(t *testing.T) {
	out := ansi.Strip(renderDetail(modelWithSelectedRow(t, collectionTestRow())))
	for _, want := range []string{
		"Contains (3):",
		"mcpserver: genai-psx",
		"skill: code-review",
		"collection: genai-base",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("collection detail missing %q:\n%s", want, out)
		}
	}
}

// spec: tui-rendering/optional-organization-default-and-collection-selected-resource-show-provenance
func TestRenderDetailShowsSelectionLayerProvenance(t *testing.T) {
	cases := []struct {
		name         string
		source       config.Source
		required     bool
		organization bool
		user         bool
		scope        func(*row)
		want         string
	}{
		{name: "optional organization", source: config.Organization, organization: true, scope: withGlobal, want: "organization default (optional)"},
		{name: "required organization", source: config.Organization, required: true, organization: true, scope: withGlobal, want: "organization (required)"},
		{name: "user", source: config.UserPersonal, user: true, scope: withGlobal, want: "user"},
		{name: "project", source: config.RepoCommitted, scope: withProject, want: "project"},
		{name: "local", source: config.RepoPersonal, scope: withLocal, want: "local"},
		{name: "organization and user", source: config.Organization, organization: true, user: true, scope: withGlobal, want: "organization default (optional), user"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := mkRow("provenance", tc.scope)
			r.Artifact.Source = tc.source
			r.Artifact.Required = tc.required
			r.EnabledOrganization = tc.organization
			r.EnabledUser = tc.user
			out := ansi.Strip(renderDetail(modelWithSelectedRow(t, r)))
			if !strings.Contains(out, "Source layer: "+tc.want) {
				t.Fatalf("detail missing source layer %q:\n%s", tc.want, out)
			}
		})
	}

	t.Run("user selection from organization registry", func(t *testing.T) {
		r := mkRow("provenance", withGlobal)
		r.Artifact.Source = config.Organization
		r.EnabledUser = true
		out := ansi.Strip(renderDetail(modelWithSelectedRow(t, r)))
		if !strings.Contains(out, "Source layer: user") || strings.Contains(out, "organization default") {
			t.Fatalf("detail used the source registry instead of the selecting layer:\n%s", out)
		}
	})

	t.Run("user-required marketplace selection keeps organization optional", func(t *testing.T) {
		r := mkRow("provenance", withGlobal)
		r.Artifact.Source = config.Organization
		r.Artifact.Required = true
		r.EnabledOrganization = true
		r.EnabledUser = true
		r.MarketplaceSelections = map[config.Source]session.MarketplaceSelection{
			config.Organization: {Entry: config.MarketplaceEntry{Source: config.Organization}},
			config.UserPersonal: {Entry: config.MarketplaceEntry{Source: config.UserPersonal, Required: true}},
		}
		out := ansi.Strip(renderDetail(modelWithSelectedRow(t, r)))
		if !strings.Contains(out, "Source layer: organization default (optional), user") {
			t.Fatalf("detail attributed user-required policy to the optional organization selection:\n%s", out)
		}
	})
}

func TestRenderDetailShowsGitCollectionProvenanceOnce(t *testing.T) {
	r := mkRow("from-git-collection", withGlobal)
	r.Artifact.Via = "collection:starter@sha256:one > collection:nested@sha256:two > collection:starter@sha256:three"
	out := ansi.Strip(renderDetail(modelWithSelectedRow(t, r)))

	if !strings.Contains(out, "Included via: starter, nested") {
		t.Fatalf("detail missing Git collection provenance:\n%s", out)
	}
	if strings.Count(out, "starter") != 1 {
		t.Fatalf("Git collection parent was not listed exactly once:\n%s", out)
	}
}

func TestRenderDetailShowsMarketplaceCollectionProvenanceOnceAndSafely(t *testing.T) {
	selectedBy := config.MarketplaceSelectionsFrom([]config.MarketplaceSelection{
		{RegistryID: "collections", Name: "bundle", Revision: "sha256:one"},
		{RegistryID: "collections", Name: "bundle", Revision: "sha256:two"},
		{RegistryID: "collections", Name: "plugins", Revision: "sha256:three"},
		{RegistryID: "collections", Name: "hostile\x1b[2J", Revision: "sha256:four"},
	})
	r := mkRow("from-marketplace-collection", withGlobal)
	r.Artifact.Source = config.Organization
	r.MarketplaceSelections = map[config.Source]session.MarketplaceSelection{
		config.Organization: {Pin: config.MarketplaceResourcePin{SelectedBy: selectedBy}},
		config.UserPersonal: {Pin: config.MarketplaceResourcePin{SelectedBy: selectedBy}},
	}
	out := ansi.Strip(renderDetail(modelWithSelectedRow(t, r)))

	if !strings.Contains(out, "Included via: bundle, plugins, hostile\\x1B[2J") {
		t.Fatalf("detail missing sanitized Marketplace collection provenance:\n%s", out)
	}
	if strings.Count(out, "bundle") != 1 || strings.Contains(out, "\x1b") {
		t.Fatalf("Marketplace parent names must be unique and terminal-safe:\n%s", out)
	}
}

func TestRenderDetailFullShowsPlaceholderWhenCursorOnSectionHeader(t *testing.T) {
	m := NewModel("/repo", "/home")
	m.rows = []row{
		mkRow("audit", withGlobal, withRegistry("sec.git", "security")),
	}
	m.filteredRows = m.rows
	m.rebuildFlatItems()

	m.cursor = 0 // section header

	out := renderDetailFull(m)
	// When the cursor is on a section, the full detail view should not
	// attempt to read a skill file or claim a skill is selected.
	if contains(out, "audit") {
		t.Fatalf("renderDetailFull must not show skill contents for a section header, got:\n%s", out)
	}
}

// --- Glamour rendering tests ---

func TestRenderMarkdownWithStyleProducesStyledOutput(t *testing.T) {
	input := "# Hello\n\nThis is **bold** text."
	out, err := renderMarkdownWithStyle(input, glamour.WithStylePath("dark"))
	if err != nil {
		t.Fatalf("renderMarkdownWithStyle: %v", err)
	}
	stripped := ansi.Strip(out)
	if !contains(stripped, "Hello") {
		t.Fatalf("styled output should contain 'Hello', got:\n%s", stripped)
	}
	if !contains(stripped, "bold") {
		t.Fatalf("styled output should contain 'bold', got:\n%s", stripped)
	}
	// Raw markdown syntax should be gone after rendering
	if contains(stripped, "**") {
		t.Fatalf("styled output should not contain raw '**' markdown, got:\n%s", stripped)
	}
}

func TestRenderMarkdownWithStyleFallsBackOnError(t *testing.T) {
	// Using an invalid style path should error, but the caller
	// (renderDetailFull) falls back to raw content.
	_, err := renderMarkdownWithStyle("# test", glamour.WithStylePath("/nonexistent/style.JSON"))
	if err == nil {
		t.Fatal("expected error from invalid style path")
	}
}

func TestRenderMarkdownAutoStyle(t *testing.T) {
	input := "## Section\n\nSome paragraph text."
	out, err := renderMarkdown(input)
	if err != nil {
		t.Fatalf("renderMarkdown: %v", err)
	}
	stripped := ansi.Strip(out)
	if !contains(stripped, "Section") {
		t.Fatalf("auto-styled output should contain 'Section', got:\n%s", stripped)
	}
}

func TestRenderDetailFullRendersWithGlamour(t *testing.T) {
	// Create a temp skill directory with SKILL.md
	dir := t.TempDir()
	skillDir := filepath.Join(dir, "myskill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	skillContent := "# My Artifact\n\nA great **skill** for testing.\n"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(skillContent), 0o644); err != nil {
		t.Fatal(err)
	}

	m := NewModel("/repo", "/home")
	m.rows = []row{{
		Artifact:      resolver.ResolvedArtifact{Entry: catalog.Entry{Name: "myskill", Path: skillDir}},
		EnabledGlobal: true,
	}}
	m.rows[0].DetailSource = session.CaptureDetailSource(skillDir)
	m.filteredRows = m.rows
	m.rebuildFlatItems()

	// Find the skill flatItem
	idx := -1
	for i, it := range m.flatItems {
		if it.Kind == flatArtifact && it.Row.Artifact.Name == "myskill" {
			idx = i
			break
		}
	}
	if idx < 0 {
		t.Fatalf("could not find myskill in flatItems")
	}
	m.cursor = idx

	out := renderDetailFull(m)
	stripped := ansi.Strip(out)
	if !contains(stripped, "My Artifact") {
		t.Fatalf("full view should contain heading 'My Artifact', got:\n%s", stripped)
	}
	if !contains(stripped, "skill") {
		t.Fatalf("full view should contain word 'skill', got:\n%s", stripped)
	}
}

func TestRenderDetailFullRendersCapturedNonSkillSource(t *testing.T) {
	dir := t.TempDir()
	commandPath := filepath.Join(dir, "continue.md")
	if err := os.WriteFile(commandPath, []byte("# Continue\n\nResume the work.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	r := row{
		Artifact:     resolver.ResolvedArtifact{Entry: catalog.Entry{Kind: ir.KindCommand, Name: "continue", Path: commandPath}},
		DetailSource: session.CaptureDetailSource(commandPath),
	}
	out := renderDetailFullContent(newTheme(true), r, 80)
	stripped := ansi.Strip(out)
	if !contains(stripped, "Continue") {
		t.Fatalf("full view should contain command source content, got:\n%s", stripped)
	}
}

func TestRenderDetailFullShowsAllSkillBundleFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("# Review\n\nReview the change.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scripts", "check.sh"), []byte("#!/bin/sh\necho checked\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.md"), []byte("# Notes\n\nKeep this nearby.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out := renderDetailFullContent(newTheme(true), row{
		Artifact: resolver.ResolvedArtifact{Entry: catalog.Entry{Kind: ir.KindSkill, Name: "review", Path: filepath.Join(dir, "SKILL.md")}},
	}, 80)
	stripped := ansi.Strip(out)
	for _, want := range []string{"SKILL.md", "Review the change.", "notes.md", "Keep this nearby.", "scripts/check.sh", "echo checked"} {
		if !contains(stripped, want) {
			t.Fatalf("full bundle view missing %q:\n%s", want, stripped)
		}
	}
	if strings.Index(stripped, "SKILL.md") > strings.Index(stripped, "notes.md") || strings.Index(stripped, "notes.md") > strings.Index(stripped, "scripts/check.sh") {
		t.Fatalf("bundle files are not rendered in deterministic order:\n%s", stripped)
	}
}

func TestDetailBundleSkipsSymlinkedFiles(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("must not be shown"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("# Safe\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "secret.txt")); err != nil {
		t.Fatal(err)
	}

	out := renderDetailFullContent(newTheme(true), row{
		Artifact: resolver.ResolvedArtifact{Entry: catalog.Entry{Kind: ir.KindSkill, Name: "safe", Path: dir}},
	}, 80)
	if contains(ansi.Strip(out), "must not be shown") {
		t.Fatalf("bundle view followed a symlink outside the resource:\n%s", ansi.Strip(out))
	}
}

// --- Viewport scroll tests ---

func TestDetailViewportScrollsDownWithJ(t *testing.T) {
	m := NewModel("/repo", "/home")
	m.rows = []row{
		mkRow("audit", withGlobal, withRegistry("sec.git", "security")),
	}
	m.filteredRows = m.rows
	m.rebuildFlatItems()

	// Find the skill flatItem and enter detail pane.
	idx := -1
	for i, it := range m.flatItems {
		if it.Kind == flatArtifact {
			idx = i
			break
		}
	}
	if idx < 0 {
		t.Fatal("no skill flatItem found")
	}
	m.cursor = idx
	m.enterDetailPane()

	// Set content that exceeds the viewport height so scrolling is possible.
	longContent := strings.Repeat("line of content\n", 200)
	m.detailViewport.SetContent(longContent)

	// Scroll position should start at top.
	if m.detailViewport.AtTop() != true {
		t.Fatalf("viewport should start at top after entering detail pane")
	}

	// Simulate pressing "j" (down) — the viewport should handle it.
	updatedModel, _ := m.Update(tea.KeyPressMsg{Code: 'j', Text: string('j')})
	m2 := updatedModel.(Model)

	// After scrolling down, we should no longer be at the top.
	if m2.detailViewport.AtTop() {
		t.Fatalf("viewport should not be at top after pressing j")
	}
}

func TestDetailViewportScrollsUpWithK(t *testing.T) {
	m := NewModel("/repo", "/home")
	m.rows = []row{
		mkRow("audit", withGlobal, withRegistry("sec.git", "security")),
	}
	m.filteredRows = m.rows
	m.rebuildFlatItems()

	idx := -1
	for i, it := range m.flatItems {
		if it.Kind == flatArtifact {
			idx = i
			break
		}
	}
	if idx < 0 {
		t.Fatal("no skill flatItem found")
	}
	m.cursor = idx
	m.enterDetailPane()

	longContent := strings.Repeat("line of content\n", 200)
	m.detailViewport.SetContent(longContent)

	// Scroll down several times, chaining model updates.
	model := tea.Model(&m)
	for i := 0; i < 5; i++ {
		updatedModel, _ := model.Update(tea.KeyPressMsg{Code: 'j', Text: string('j')})
		model = updatedModel
	}

	// Now scroll up.
	updatedModel, _ := model.Update(tea.KeyPressMsg{Code: 'k', Text: string('k')})
	m2 := updatedModel.(Model)

	// We scrolled down 5 and up 1, so we should not be at the top.
	if m2.detailViewport.AtTop() {
		t.Fatalf("viewport should not be at top after scrolling down 5 and up 1")
	}
}

func TestDetailViewportPageDownAndEnd(t *testing.T) {
	m := NewModel("/repo", "/home")
	m.rows = []row{
		mkRow("audit", withGlobal, withRegistry("sec.git", "security")),
	}
	m.filteredRows = m.rows
	m.rebuildFlatItems()

	idx := -1
	for i, it := range m.flatItems {
		if it.Kind == flatArtifact {
			idx = i
			break
		}
	}
	if idx < 0 {
		t.Fatal("no skill flatItem found")
	}
	m.cursor = idx
	m.enterDetailPane()

	longContent := strings.Repeat("line of content\n", 200)
	m.detailViewport.SetContent(longContent)

	// pgdown should advance the scroll position.
	prevY := m.detailViewport.YOffset()
	updatedModel, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	m2 := updatedModel.(Model)
	if m2.detailViewport.YOffset() <= prevY {
		t.Fatalf("pgdown should advance scroll position: was %d, now %d", prevY, m2.detailViewport.YOffset())
	}

	// "G" (vim-style end) should jump to the bottom.
	updatedModel2, _ := m2.Update(tea.KeyPressMsg{Code: 'G', Text: string('G')})
	m3 := updatedModel2.(Model)
	if !m3.detailViewport.AtBottom() {
		t.Fatalf("G should scroll to bottom of content")
	}
}

func TestDetailViewportHomeJumpsToTop(t *testing.T) {
	m := NewModel("/repo", "/home")
	m.rows = []row{
		mkRow("audit", withGlobal, withRegistry("sec.git", "security")),
	}
	m.filteredRows = m.rows
	m.rebuildFlatItems()

	idx := -1
	for i, it := range m.flatItems {
		if it.Kind == flatArtifact {
			idx = i
			break
		}
	}
	if idx < 0 {
		t.Fatal("no skill flatItem found")
	}
	m.cursor = idx
	m.enterDetailPane()

	longContent := strings.Repeat("line of content\n", 200)
	m.detailViewport.SetContent(longContent)

	// Scroll to the bottom first.
	m.detailViewport.GotoBottom()

	// "g" (home) should jump to the top.
	updatedModel, _ := m.Update(tea.KeyPressMsg{Code: 'g', Text: string('g')})
	m2 := updatedModel.(Model)
	if !m2.detailViewport.AtTop() {
		t.Fatalf("g should scroll to top of content")
	}
}

func TestDetailViewportEscReturnsToList(t *testing.T) {
	m := NewModel("/repo", "/home")
	m.rows = []row{
		mkRow("audit", withGlobal, withRegistry("sec.git", "security")),
	}
	m.filteredRows = m.rows
	m.rebuildFlatItems()

	idx := -1
	for i, it := range m.flatItems {
		if it.Kind == flatArtifact {
			idx = i
			break
		}
	}
	if idx < 0 {
		t.Fatal("no skill flatItem found")
	}
	m.cursor = idx
	m.enterDetailPane()

	if m.pane != paneDetail {
		t.Fatalf("expected paneDetail after entering detail pane, got %v", m.pane)
	}

	// Esc should return to list pane.
	updatedModel, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m2 := updatedModel.(Model)
	if m2.pane != paneList {
		t.Fatalf("esc should return to list pane, got %v", m2.pane)
	}
}

func TestDetailViewportResizesOnWindowResize(t *testing.T) {
	m := NewModel("/repo", "/home")
	m.rows = []row{
		mkRow("audit", withGlobal, withRegistry("sec.git", "security")),
	}
	m.filteredRows = m.rows
	m.rebuildFlatItems()

	idx := -1
	for i, it := range m.flatItems {
		if it.Kind == flatArtifact {
			idx = i
			break
		}
	}
	if idx < 0 {
		t.Fatal("no skill flatItem found")
	}
	m.cursor = idx
	m.enterDetailPane()

	// Resize the window.
	updatedModel, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m2 := updatedModel.(Model)

	if m2.detailViewport.Width() != 120 {
		t.Fatalf("viewport width should be 120 after resize, got %d", m2.detailViewport.Width())
	}
	if m2.detailViewport.Height() != 39 {
		t.Fatalf("viewport height should reserve the footer row: got %d, want 39", m2.detailViewport.Height())
	}
}

func TestRenderDetailShowsHarnessesForEnabledSkill(t *testing.T) {
	m := NewModel("/repo", "/home")
	m.rows = []row{mkRow("audit", withProject, withHarnesses("codex"), withRegistry("sec.git", "security"))}
	m.filteredRows = m.rows
	m.rebuildFlatItems()
	for i, it := range m.flatItems {
		if it.Kind == flatArtifact {
			m.cursor = i
			break
		}
	}

	out := renderDetail(m)
	for _, want := range []string{"Targets:", "Codex"} {
		if !contains(out, want) {
			t.Fatalf("detail missing %q:\n%s", want, out)
		}
	}
}

func TestRenderDetailShowsWouldTargetForAvailableSkill(t *testing.T) {
	m := NewModel("/repo", "/home")
	m.rows = []row{mkRow("audit", withAvailable, withHarnesses("factory"), withRegistry("sec.git", "security"))}
	m.filteredRows = m.rows
	m.rebuildFlatItems()
	for i, it := range m.flatItems {
		if it.Kind == flatArtifact {
			m.cursor = i
			break
		}
	}

	out := renderDetail(m)
	for _, want := range []string{"Would target:", "Factory Droid"} {
		if !contains(out, want) {
			t.Fatalf("detail missing %q:\n%s", want, out)
		}
	}
}

func TestDetailCaptureBudgetBoundsManyMaximumEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "maximum.md")
	if err := os.WriteFile(path, []byte(strings.Repeat("x", maxDetailSourceBytes+1)), 0o644); err != nil {
		t.Fatal(err)
	}
	var budget session.DetailCaptureBudget
	var snapshots []*session.DetailSourceSnapshot
	for i := 0; i < session.MaxDetailCaptureEntries+16; i++ {
		snapshots = append(snapshots, budget.Capture(path))
	}
	if budget.Bytes > session.MaxDetailCaptureBytes || budget.Entries > session.MaxDetailCaptureEntries {
		t.Fatalf("aggregate capture exceeded budget: bytes=%d entries=%d", budget.Bytes, budget.Entries)
	}
	var truncated, omitted int
	for _, snapshot := range snapshots {
		if snapshot.TruncationMarker != "" {
			truncated++
		}
		if snapshot.Omitted {
			omitted++
			if got := renderDetailFullContent(newTheme(true), row{DetailSource: snapshot}, 80); got != detailCaptureOmittedMarker {
				t.Fatalf("omitted detail marker = %q, want %q", got, detailCaptureOmittedMarker)
			}
		}
	}
	if truncated == 0 || omitted == 0 {
		t.Fatalf("budget must visibly mark both truncated and omitted details: truncated=%d omitted=%d", truncated, omitted)
	}

	var entryBudget session.DetailCaptureBudget
	small := filepath.Join(t.TempDir(), "small.md")
	if err := os.WriteFile(small, []byte("small"), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < session.MaxDetailCaptureEntries; i++ {
		if snapshot := entryBudget.Capture(small); snapshot.Omitted {
			t.Fatalf("entry %d omitted before entry budget", i)
		}
	}
	if snapshot := entryBudget.Capture(small); !snapshot.Omitted {
		t.Fatal("entry beyond entry budget was captured")
	}
}

func TestRenderDetailShowsPathForMalformedSkill(t *testing.T) {
	m := NewModel("/repo", "/home")
	m.rows = []row{
		mkRow("broken-skill", withMalformed("parse yaml: bad frontmatter")),
	}
	m.filteredRows = m.rows
	m.rebuildFlatItems()
	for i, it := range m.flatItems {
		if it.Kind == flatArtifact {
			m.cursor = i
			break
		}
	}

	out := renderDetail(m)

	// The error message must be shown.
	if !contains(out, "Error:") {
		t.Fatalf("malformed skill detail should contain Error: label:\n%s", out)
	}
	if !contains(out, "parse yaml: bad frontmatter") {
		t.Fatalf("malformed skill detail should contain error message:\n%s", out)
	}
	// The file path must also be shown (this is the fix — previously
	// the Source line was skipped for malformed skills).
	if !contains(out, "Source:") {
		t.Fatalf("malformed skill detail should contain Source: label:\n%s", out)
	}
	if !contains(out, "/cache/broken-skill") {
		t.Fatalf("malformed skill detail should contain the skill path:\n%s", out)
	}
}

// spec: tui-rendering/summary-pane-abbreviates-sha-256-digests-and-deduplicates-identical-revision
func TestRenderDetailAbbreviatesAndDeduplicatesMarketplaceDigest(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	r := marketplaceDiscoveryRow("skill", "review", mpapi.AvailabilityAvailable)
	r.MarketplaceDiscovery.Item.Revision = digest
	r.MarketplaceDiscovery.Item.ContentDigest = digest
	before := r.MarketplaceDiscovery.Item

	m := modelWithSelectedRow(t, r)
	m.width = 100
	out := ansi.Strip(renderDetail(m))

	if strings.Contains(out, "Revision:") {
		t.Fatalf("identical revision should be omitted from the summary:\n%s", out)
	}
	if got := strings.Count(out, "sha256:aaaaaaaaaaaa…"); got != 1 {
		t.Fatalf("summary digest count = %d, want one abbreviated digest:\n%s", got, out)
	}
	if strings.Contains(out, digest) {
		t.Fatalf("summary contains the complete digest:\n%s", out)
	}
	after := m.rows[0].MarketplaceDiscovery.Item
	if after.Revision != before.Revision || after.ContentDigest != before.ContentDigest {
		t.Fatalf("summary rendering changed Marketplace data: before=%+v after=%+v", before, after)
	}
}

// spec: tui-rendering/distinct-non-digest-revision-stays-visible
func TestRenderDetailPreservesHumanRevisionAndMalformedDigest(t *testing.T) {
	tests := []struct {
		name     string
		revision string
		digest   string
		display  string
	}{
		{
			name:     "human-readable revision",
			revision: "v1.2.0",
			digest:   "sha256:" + strings.Repeat("b", 64),
			display:  "sha256:bbbbbbbbbbbb…",
		},
		{
			name:     "malformed digest",
			revision: "release/2026.11",
			digest:   "sha256:" + strings.Repeat("c", 13),
			display:  "sha256:" + strings.Repeat("c", 13),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := marketplaceDiscoveryRow("skill", "review", mpapi.AvailabilityAvailable)
			r.MarketplaceDiscovery.Item.Revision = tc.revision
			r.MarketplaceDiscovery.Item.ContentDigest = tc.digest

			m := modelWithSelectedRow(t, r)
			m.width = 100
			out := ansi.Strip(renderDetail(m))

			if !strings.Contains(out, "Revision:") || !strings.Contains(out, tc.revision) {
				t.Fatalf("summary omitted distinct revision %q:\n%s", tc.revision, out)
			}
			if !strings.Contains(out, tc.display) {
				t.Fatalf("summary digest display missing %q:\n%s", tc.display, out)
			}
		})
	}
}
