package tui

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/Adyen/agent-marketplace/internal/materialize"
	"github.com/Adyen/agent-marketplace/internal/redact"
	"github.com/charmbracelet/x/ansi"
)

const (
	activityLogMaxEntries = 100
	activityLogLineWidth  = 240
	activityLogMaxBytes   = 1024
)

type activityEntry struct {
	at   time.Time
	text string
}

func (m *Model) recordActivity(text string) {
	m.appendActivity(text)
	m.refreshActivityLogViewport()
}

func (m *Model) appendActivity(text string) {
	text = sanitizeTerminalData(redact.URL(text), terminalSingleLine)
	if len(text) > activityLogMaxBytes {
		text = text[:activityLogMaxBytes]
		for !utf8.ValidString(text) {
			text = text[:len(text)-1]
		}
		text = strings.Clone(text)
	}
	text = ansi.Truncate(text, activityLogLineWidth, "…")
	if text == "" {
		return
	}
	entry := activityEntry{at: time.Now(), text: text}
	if len(m.activityLog) == activityLogMaxEntries {
		copy(m.activityLog, m.activityLog[1:])
		m.activityLog[len(m.activityLog)-1] = entry
	} else {
		m.activityLog = append(m.activityLog, entry)
	}
}

func (m *Model) refreshActivityLogViewport() {
	if m.pane == paneActivityLog {
		m.activityViewport.SetContent(strings.Join(m.activityLogLines(), "\n"))
	}
}

func activityErrorCount(err error) int {
	if err == nil {
		return 0
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		total := 0
		for _, child := range joined.Unwrap() {
			total += activityErrorCount(child)
		}
		return total
	}
	if wrapped := errors.Unwrap(err); wrapped != nil {
		return activityErrorCount(wrapped)
	}
	return 1
}

func (m *Model) recordSyncHistory(report *materialize.Report, warnings, errors int, state string) string {
	for _, target := range report.TargetReports() {
		targetName := sanitizeTerminalData(string(target.Target), terminalSingleLine)
		scope := "workspace"
		if target.MachineScope {
			scope = "user"
		}
		targetName += " (" + scope + ")"
		for _, path := range target.Written {
			m.appendActivity(fmt.Sprintf("%s  + %s", targetName, path))
		}
		for _, path := range target.Removed {
			m.appendActivity(fmt.Sprintf("%s  - %s", targetName, path))
		}
	}
	summary := fmt.Sprintf("%s: %d installed, %d removed, %d warnings", state, report.TotalWritten(), report.TotalRemoved(), warnings)
	if errors > 0 {
		errorLabel := "errors"
		if errors == 1 {
			errorLabel = "error"
		}
		summary += fmt.Sprintf(", %d %s", errors, errorLabel)
	}
	m.appendActivity(summary)
	m.refreshActivityLogViewport()
	return summary
}

func (m *Model) openActivityLog() {
	m.pane = paneActivityLog
	m.resizeActivityLogViewport()
	m.activityViewport.GotoTop()
}

func (m *Model) resizeActivityLogViewport() {
	m.activityViewport.SetWidth(modalInnerWidth(*m))
	m.activityViewport.SetHeight(max(1, m.height-modalFrameRows-1))
	m.refreshActivityLogViewport()
}

func (m Model) activityLogLines() []string {
	if len(m.activityLog) == 0 {
		return []string{"No activity yet."}
	}
	var lines []string
	for _, entry := range m.activityLog {
		line := entry.at.Format("15:04") + " " + entry.text
		lines = append(lines, strings.Split(ansi.Wrap(line, max(1, m.activityViewport.Width()), ""), "\n")...)
	}
	return lines
}

func (m Model) renderActivityLogModal() string {
	body := strings.Split(m.activityViewport.View(), "\n")
	return modalFrame(m, m.currentTheme().accent, "Activity / Sync Log", body, []footerHint{
		{"↑/↓", "scroll"}, {"esc/N", "close"},
	})
}

func (m Model) handleActivityLogKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, m.keys.Clear), key.Matches(msg, m.keys.ActivityLog):
		m.pane = paneList
		return m, nil
	case key.Matches(msg, m.keys.Top):
		m.activityViewport.GotoTop()
		return m, nil
	case key.Matches(msg, m.keys.Bottom):
		m.activityViewport.GotoBottom()
		return m, nil
	case m.handleViewportPageKey(msg, &m.activityViewport):
		return m, nil
	}
	var cmd tea.Cmd
	m.activityViewport, cmd = m.activityViewport.Update(msg)
	return m, cmd
}

func renderNotificationStrip(m Model, toasts []queuedToast) string {
	if len(toasts) == 0 {
		return ""
	}
	lines := make([]string, len(toasts))
	for i, toast := range toasts {
		text := sanitizeTerminalData(toast.text, terminalSingleLine)
		if m.width > 0 {
			text = ansi.Truncate(text, max(1, m.width-2), "…")
		}
		lines[i] = styleToast.Render(text)
	}
	return lipgloss.JoinVertical(lipgloss.Left, lines...)
}
