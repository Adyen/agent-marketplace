package tui

import (
	"fmt"
	"sort"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/lipgloss/v2"
	"github.com/Adyen/agent-marketplace/internal/hookreview"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/cellbuf"
)

// helpSection groups a titled set of key bindings for the help overlay.
type helpSection struct {
	title    string
	bindings []key.Binding
}

// helpSections returns the help overlay sections driven from the keyMap,
// providing a single source of truth for the full help display.
func (m Model) helpSections() []helpSection {
	return []helpSection{
		{title: "Navigation", bindings: m.keys.navigationBindings()},
		{title: "Actions", bindings: m.keys.actionBindings()},
		{title: "Toggle Modal", bindings: m.keys.toggleModalBindings()},
		{title: "Harness Modal", bindings: m.keys.harnessModalBindings()},
		{title: "Edit Config Modal", bindings: m.keys.editConfigModalBindings()},
		{title: "Other", bindings: m.keys.otherBindings()},
	}
}

func renderHelp(m Model) string {
	var b strings.Builder

	b.WriteString(styleHelpOverlay.Render(""))
	b.WriteString("\n")

	b.WriteString(titleStyle(m.currentTheme()).Render("agent-marketplace — Keyboard Shortcuts"))
	b.WriteString("\n\n")

	// Each section renders as one FullHelpView group stacked vertically so
	// the retained help viewport can scroll to every binding at any size.
	for _, sec := range m.helpSections() {
		b.WriteString(styleHelpSection.Render(sec.title))
		b.WriteString("\n")
		b.WriteString(m.help.FullHelpView([][]key.Binding{sec.bindings}))
		b.WriteString("\n\n")
	}

	b.WriteString(styleHelpSection.Render("Adapters:"))
	b.WriteString("\n")
	for _, line := range []string{
		"Browse and search Marketplace adapter resources.",
		"Space toggles a resource in user configuration.",
		"Use the CLI to trust or retire an adapter.",
	} {
		b.WriteString(styleDim.Render(line))
		b.WriteString("\n")
	}
	b.WriteString("\n")
	b.WriteString(styleDim.Render("Press esc or ? to close"))

	return b.String()
}

func renderErrors(m Model) string {
	discoveryErrs := m.marketplaceDiscoveryErrors()
	truncatedSearches, _, _ := m.marketplaceSearchTruncationCounts()
	if len(m.errs) == 0 && len(m.warnings) == 0 && len(discoveryErrs) == 0 &&
		truncatedSearches == 0 && len(m.hookChanges) == 0 {
		return styleGlyphSynced.Render("No errors")
	}

	var b strings.Builder
	if len(m.hookChanges) > 0 {
		var review strings.Builder
		_ = hookreview.Write(&review, m.hookChanges, m.homeDir, false) // strings.Builder writes cannot fail.
		b.WriteString(cellbuf.Wrap(sanitizeTerminalData(review.String(), terminalMarkdownBody), max(1, m.width), ""))
		b.WriteString("\n")
	}

	// Diagnostics render inside the bounded scrollable viewport: wrap each
	// message to the overlay width so complete text stays readable through
	// scrolling instead of being hard-cut by the terminal fit.
	writeDiagnostic := func(style lipgloss.Style, prefix, text string) {
		line := prefix + sanitizeTerminalData(text, terminalSingleLine)
		if m.width > 1 {
			line = cellbuf.Wrap(line, m.width, "")
		}
		b.WriteString(style.Render(line))
		b.WriteString("\n")
	}

	writeRecovery := func(style lipgloss.Style, err error, category diagnosticCategory) {
		if hint := diagnosticRemediation(err, category); hint != "" {
			writeDiagnostic(style, "  → ", hint)
		}
	}
	categories := m.diagnosticCategories()
	categoryFor := func(severity diagnosticSeverity, err error) diagnosticCategory {
		key := diagnosticCategoryKey{severity: severity, stableKey: stableDiagnosticKey(err)}
		queue := categories[key]
		if len(queue) == 0 {
			return ""
		}
		categories[key] = queue[1:]
		return queue[0]
	}

	if len(m.errs) > 0 {
		b.WriteString(styleErrorTitle.Render(fmt.Sprintf("Errors (%d)", len(m.errs))))
		b.WriteString("\n\n")
		for _, err := range m.errs {
			writeDiagnostic(textStyle(m.currentTheme()), "• ", diagnosticCause(err))
			writeRecovery(textStyle(m.currentTheme()), err, categoryFor(diagnosticError, err))
		}
	}

	if len(discoveryErrs) > 0 {
		if len(m.errs) > 0 {
			b.WriteString("\n")
		}
		b.WriteString(styleWarningTitle.Render(fmt.Sprintf("Marketplace discovery (%d)", len(discoveryErrs))))
		b.WriteString("\n\n")
		for _, discoveryErr := range discoveryErrs {
			writeDiagnostic(styleWarningMsg, "• ", discoveryErr.Error())
			writeRecovery(styleWarningMsg, discoveryErr, diagnosticCatalog)
		}
	}

	if truncatedSearches > 0 {
		if len(m.errs) > 0 || len(discoveryErrs) > 0 {
			b.WriteString("\n")
		}
		b.WriteString(styleSectionHeader.Render(fmt.Sprintf("Marketplace search truncated (%d)", truncatedSearches)))
		b.WriteString("\n\n")
		for _, outcome := range m.discoveryOutcomes {
			if !marketplaceSearchTruncated(outcome) {
				continue
			}
			writeDiagnostic(
				textStyle(m.currentTheme()),
				"• ",
				fmt.Sprintf("%s: showing %d of %d matches", marketplaceEndpointDisplay(outcome.Endpoint), len(outcome.Items), outcome.Total),
			)
			writeDiagnostic(styleDim, "  → ", "Refine your search query to narrow results.")
		}
	}

	if len(m.warnings) > 0 {
		if len(m.errs) > 0 || len(discoveryErrs) > 0 || truncatedSearches > 0 {
			b.WriteString("\n")
		}
		b.WriteString(styleWarningTitle.Render(fmt.Sprintf("Warnings (%d)", len(m.warnings))))
		b.WriteString("\n\n")
		for _, w := range m.warnings {
			writeDiagnostic(styleWarningMsg, "• ", diagnosticCause(w))
			// Print remediation hint for remediable warnings
			writeRecovery(styleWarningMsg, w, categoryFor(diagnosticWarning, w))
		}
	}

	b.WriteString("\n")
	b.WriteString(styleDim.Render("Press esc to close"))

	return b.String()
}

func renderConfirm(m Model) string {
	t := m.currentTheme()
	m.ensureSyncQuitForm()
	message := sanitizeTerminalData(m.confirmMsg, terminalSingleLine)
	form := ""
	if m.syncQuitForm != nil {
		form = m.syncQuitForm.View()
	}
	body := []string{message}
	body = append(body, boundedConfirmSyncChanges(m, message, form)...)
	if form != "" {
		body = append(body, "", form)
	}
	return modalFrame(m, t.warn, warnBoldStyle(t).Render("Confirm"), body, []footerHint{
		{"y", "sync+quit"}, {"n", "quit"}, {"esc", "cancel"},
	})
}

func boundedConfirmSyncChanges(m Model, message, form string) []string {
	type change struct {
		name   string
		remove bool
	}
	changes := make([]change, 0, m.driftReport.SyncableCount())
	for _, item := range m.driftReport.Missing {
		changes = append(changes, change{name: item.Name})
	}
	for _, item := range m.driftReport.Orphaned {
		changes = append(changes, change{name: item.Name, remove: true})
	}
	sort.Slice(changes, func(i, j int) bool {
		if changes[i].name != changes[j].name {
			return changes[i].name < changes[j].name
		}
		return !changes[i].remove && changes[j].remove
	})
	lines := make([]string, 0, len(changes))
	for _, item := range changes {
		action := "+ install "
		if item.remove {
			action = "- remove "
		}
		name := strings.Replace(item.name, "\x00", "/", 1)
		lines = append(lines, ansi.Truncate(action+sanitizeTerminalData(name, terminalSingleLine), modalInnerWidth(m), "…"))
	}
	if len(lines) == 0 || m.height <= 0 {
		return lines
	}
	inner := modalInnerWidth(m)
	maxBody := max(1, m.height-modalFrameRows)
	fixedRows := 1 +
		len(strings.Split(ansi.Wrap(message, inner, ""), "\n")) +
		1 +
		len(strings.Split(ansi.Wrap(form, inner, ""), "\n"))
	slots := max(0, maxBody-fixedRows)
	if len(lines) <= slots {
		return lines
	}
	if slots == 0 {
		return nil
	}
	visible := slots - 1
	bounded := append([]string(nil), lines[:visible]...)
	return append(bounded, fmt.Sprintf("+ %d more", len(lines)-visible))
}
