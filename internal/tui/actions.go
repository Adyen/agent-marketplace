package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/Adyen/agent-marketplace/internal/materialize"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	"github.com/Adyen/agent-marketplace/internal/session"
)

type reloadMsg snapshotLoadedMsg
type refreshLoadedMsg struct {
	snapshotLoadedMsg
}

type toastMsg struct {
	text        string
	historyText string
	duration    time.Duration
}

// toastExpiredMsg is sent by a timer to clear an expired toast.
type toastExpiredMsg struct{}

// toastExpiryCmd returns a tea.Cmd that fires a toastExpiredMsg after d.
func toastExpiryCmd(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg {
		return toastExpiredMsg{}
	})
}

// toastStackMax bounds the visible toast stack so transient notices can
// never grow unbounded or bury required controls.
const toastStackMax = 3

type queuedToast struct {
	text string
	exp  time.Time
}

// pushToast adds a toast to the visible stack and mirrors the newest one.
func (m *Model) pushToast(text string, duration time.Duration) {
	m.pushToastWithHistory(text, text, duration)
}

func (m *Model) pushToastWithHistory(text, historyText string, duration time.Duration) {
	notificationRows := m.screenLayout().notificationRows
	exp := time.Now().Add(duration)
	m.toast = text
	m.toastExp = exp
	m.toastQueue = append(m.toastQueue, queuedToast{text: text, exp: exp})
	if historyText != "" {
		m.recordActivity(historyText)
	}
	if len(m.toastQueue) > toastStackMax {
		m.toastQueue = append([]queuedToast(nil), m.toastQueue[len(m.toastQueue)-toastStackMax:]...)
	}
	m.updateNotificationGeometry(notificationRows)
}

// enqueueToast pushes a notice and schedules its expiry tick.
func (m *Model) enqueueToast(text, historyText string, duration time.Duration) tea.Cmd {
	m.pushToastWithHistory(text, historyText, duration)
	return toastExpiryCmd(duration)
}

// visibleToasts returns the live notification stack, oldest first. A toast
// set outside pushToast (legacy direct write) still renders as a single entry.
func (m Model) visibleToasts() []queuedToast {
	if len(m.toastQueue) > 0 {
		return m.toastQueue
	}
	if m.toast != "" && !m.toastExp.IsZero() {
		return []queuedToast{{text: m.toast, exp: m.toastExp}}
	}
	return nil
}

// expireToast drops expired entries, mirrors the newest survivor, and re-arms
// a tick for the next expiry.
func (m *Model) expireToast() tea.Cmd {
	notificationRows := m.screenLayout().notificationRows
	now := time.Now()
	kept := m.toastQueue[:0]
	for _, t := range m.toastQueue {
		if now.Before(t.exp) {
			kept = append(kept, t)
		}
	}
	m.toastQueue = kept
	if !m.toastExp.IsZero() && !now.Before(m.toastExp) {
		m.toast = ""
		m.toastExp = time.Time{}
	}
	if len(m.toastQueue) == 0 {
		m.updateNotificationGeometry(notificationRows)
		return m.showPendingPrerequisiteToasts()
	}
	newest := m.toastQueue[len(m.toastQueue)-1]
	m.toast = newest.text
	m.toastExp = newest.exp
	m.updateNotificationGeometry(notificationRows)
	expiryCmd := toastExpiryCmd(time.Until(m.toastQueue[0].exp))
	pendingCmd := m.showPendingPrerequisiteToasts()
	if pendingCmd == nil {
		return expiryCmd
	}
	return tea.Batch(expiryCmd, pendingCmd)
}

func (m *Model) showPendingPrerequisiteToasts() tea.Cmd {
	if len(m.pendingPrerequisiteToasts) == 0 || len(m.visibleToasts()) >= toastStackMax {
		return nil
	}
	for len(m.pendingPrerequisiteToasts) > 0 && len(m.visibleToasts()) < toastStackMax {
		note := m.pendingPrerequisiteToasts[0]
		m.pendingPrerequisiteToasts[0] = ""
		m.pendingPrerequisiteToasts = m.pendingPrerequisiteToasts[1:]
		m.pushToast(note, 5*time.Second)
	}
	return toastExpiryCmd(5 * time.Second)
}

func (m *Model) updateNotificationGeometry(previousRows int) {
	if m.screenLayout().notificationRows != previousRows {
		m.pendingClick = pendingClick{}
		m.clampListOffset()
	}
}

func invalidConfigToastCmd() tea.Cmd {
	return func() tea.Msg {
		return toastMsg{text: "configuration is invalid; press E to edit config", duration: 3 * time.Second}
	}
}

type configWrittenMsg struct {
	report     *materialize.Report
	warnings   []error
	operation  operationID
	followUp   bool
	skillName  string
	enabled    bool
	selectNext bool
	err        error
}

type syncDoneMsg struct {
	err      error
	warnings []error
	report   *materialize.Report
}

type updateDoneMsg struct {
	generation requestGeneration
	snapshot   snapshotLoadedMsg
	stage      string
	err        error
	warnings   []error
	report     *materialize.Report
}

// detailContentMsg carries the glamour-rendered resource content for the
// full-screen detail view. Produced by loadDetailContent (async tea.Cmd)
// and consumed in Update to populate the viewport.
type detailContentMsg struct {
	generation requestGeneration
	content    string
	width      int
	keepScroll bool
	path       string
}

type snapshotStreamClosedMsg struct{}

// ReadSkillMarkdown reads the SKILL.md content for a given resolved skill path.
func ReadSkillMarkdown(path string) (string, error) {
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("read resource source: %w", err)
		}
		return string(data), nil
	}
	mdPath := filepath.Join(path, "SKILL.md")
	data, err := os.ReadFile(mdPath)
	if err != nil {
		return "", fmt.Errorf("read SKILL.md: %w", err)
	}
	return string(data), nil
}

// loadDetailContent reads and glamour-renders a skill's SKILL.md in a
// background goroutine so the TUI can transition to the detail pane
// immediately without blocking on file I/O or markdown rendering.
func loadDetailContent(t theme, r row, generation requestGeneration, width int, keepScroll bool) tea.Cmd {
	return func() tea.Msg {
		return detailContentMsg{
			generation: generation,
			content:    renderDetailFullContent(t, r, width),
			width:      width,
			keepScroll: keepScroll,
		}
	}
}

// updateDoneFromCore converts a core update result into the TUI message.
func updateDoneFromCore(result session.UpdateResult) updateDoneMsg {
	return updateDoneMsg{
		generation: result.Generation,
		snapshot:   snapshotMsgFromCore(result.Snapshot, nil),
		stage:      result.Stage,
		err:        result.Err,
		warnings:   result.Warnings,
		report:     result.Report,
	}
}

// runSyncCmd runs the authoritative sync pipeline as a tea.Cmd.
// It is a package-level var so tests can override it with a no-op to
// avoid real I/O when inspecting command composition in assertions.
var runSyncCmd = func(ctx context.Context, workspace pipeline.Workspace) tea.Cmd {
	return func() tea.Msg {
		result, err := session.RunSync(ctx, workspace)
		if err != nil {
			return syncDoneMsg{err: err}
		}
		return syncDoneMsg{err: errors.Join(result.Errors...), warnings: result.Warnings, report: result.Report}
	}
}

func runDependencySyncCmd(ctx context.Context, workspace pipeline.Workspace, sync DependencyLifecycleFunc) tea.Cmd {
	return func() tea.Msg {
		synced, syncErr := session.RunDependencySync(ctx, workspace, sync)
		return syncDoneMsg{err: syncErr, warnings: synced.Warnings, report: synced.Report}
	}
}

func runDependencyUpdateCmd(ctx context.Context, workspace pipeline.Workspace, homeDir string, generation requestGeneration, update DependencyLifecycleFunc) tea.Cmd {
	return func() tea.Msg {
		return updateDoneFromCore(session.RunDependencyUpdateWithLoader(ctx, workspace, homeDir, generation, update, sessionSnapshotLoader))
	}
}

func (m Model) dependencySyncCmd() tea.Cmd {
	ctx := m.observedContext(ctxOrBackground(m.ctx))
	if m.dependencyLifecycle.Sync != nil {
		return runDependencySyncCmd(ctx, m.workspace, m.dependencyLifecycle.Sync)
	}
	return runSyncCmd(ctx, m.workspace)
}

func (m Model) dependencyUpdateCmd(generation requestGeneration) tea.Cmd {
	ctx := m.observedContext(ctxOrBackground(m.ctx))
	if m.dependencyLifecycle.Update != nil {
		return runDependencyUpdateCmd(ctx, m.workspace, m.homeDir, generation, m.dependencyLifecycle.Update)
	}
	return runUpdateCmdForWorkspace(ctx, m.workspace, m.homeDir, generation)
}

func runUpdateCmdForWorkspace(ctx context.Context, workspace pipeline.Workspace, homeDir string, generation requestGeneration) tea.Cmd {
	return func() tea.Msg {
		return updateDoneFromCore(session.RunUpdateWithLoader(ctx, workspace, homeDir, generation, sessionSnapshotLoader))
	}
}
