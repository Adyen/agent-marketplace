package tui

import (
	"bytes"
	tea "charm.land/bubbletea/v2"
	"fmt"
	"strings"
	"testing"
	"time"
)

type framePacedClock struct{ now time.Time }

func (c *framePacedClock) Now() time.Time { return c.now }

func newFramePacedListModel(t *testing.T, names []string) (*framePacedModel, *framePacedClock) {
	t.Helper()
	m := NewModel(t.TempDir(), t.TempDir())
	m.width, m.height, m.loading, m.pane = 80, 24, false, paneList
	m.driftAssessment = driftReady
	for _, name := range names {
		r := mkRow(name, withGlobal)
		r.Artifact.Description = "selected detail " + name
		m.flatItems = append(m.flatItems, flatItem{Kind: flatArtifact, Row: r, Depth: 1})
	}
	m.clampListOffset()
	clock := &framePacedClock{now: time.Unix(100, 0)}
	model := newFramePacedModel(m)
	model.clock = clock.Now
	return model, clock
}

func updateFramePaced(t *testing.T, model *framePacedModel, msg tea.Msg) (*framePacedModel, tea.Cmd) {
	t.Helper()
	next, cmd := model.Update(msg)
	wrapped, ok := next.(*framePacedModel)
	if !ok {
		t.Fatalf("updated model has type %T, want *framePacedModel", next)
	}
	return wrapped, cmd
}

func innerListModel(t *testing.T, model *framePacedModel) Model {
	t.Helper()
	inner, ok := model.inner.(Model)
	if !ok {
		t.Fatalf("wrapped inner model has type %T, want Model", model.inner)
	}
	return inner
}

// spec: tui-mouse-navigation/final-selection-appears-after-a-wheel-burst
func TestFramePacedListTrailingView(t *testing.T) {
	model, clock := newFramePacedListModel(t, []string{"first-resource", "second-resource"})

	initial := model.View()
	if !strings.Contains(initial.Content, "selected detail first-resource") || strings.Contains(initial.Content, "selected detail second-resource") {
		t.Fatalf("initial frame does not describe the first resource:\n%s", initial.Content)
	}

	var scheduled int
	for i := 0; i < 3; i++ {
		var cmd tea.Cmd
		model, cmd = updateFramePaced(t, model, tea.MouseWheelMsg{Button: tea.MouseWheelDown, X: 2, Y: 3})
		if cmd != nil {
			scheduled++
		}
	}
	inner := innerListModel(t, model)
	if inner.cursor != 1 {
		t.Fatalf("inner cursor = %d after 3 wheel-downs, want 1 (clamped at last entry)", inner.cursor)
	}
	if scheduled != 1 || !model.framePending {
		t.Fatalf("scheduled frame commands = %d, pending = %t; want exactly one pending frame", scheduled, model.framePending)
	}
	if got := model.View(); got.Content != initial.Content {
		t.Fatal("cached frame changed inside one interval")
	}

	clock.now = clock.now.Add(time.Second / 60)
	model, cmd := updateFramePaced(t, model, framePacedTickMsg{generation: model.frameGeneration})
	if cmd != nil {
		t.Fatal("trailing frame tick returned a command")
	}
	if model.framePending {
		t.Fatal("trailing frame tick left a pending frame")
	}
	view := model.View()
	if strings.Contains(view.Content, "selected detail first-resource") || !strings.Contains(view.Content, "selected detail second-resource") {
		t.Fatalf("trailing frame does not show the newest selected resource:\n%s", view.Content)
	}
	if !view.AltScreen || view.MouseMode != tea.MouseModeCellMotion {
		t.Fatalf("trailing frame lost view metadata: alt-screen=%v mouse-mode=%v", view.AltScreen, view.MouseMode)
	}
}

// spec: tui-mouse-navigation/non-wheel-updates-supersede-pending-frames
func TestFramePacedListImmediateUpdates(t *testing.T) {
	build := func(t *testing.T) (*framePacedModel, *framePacedClock) {
		return newFramePacedListModel(t, []string{"entry-0", "entry-1", "entry-2", "entry-3", "entry-4"})
	}

	for _, tc := range []struct {
		name string
		msg  func(t *testing.T, model *framePacedModel) tea.Msg
		want func(t *testing.T, model *framePacedModel)
	}{
		{
			name: "key action",
			msg:  func(t *testing.T, model *framePacedModel) tea.Msg { return keyPress('G') },
			want: func(t *testing.T, model *framePacedModel) {
				inner := innerListModel(t, model)
				if inner.cursor != 4 {
					t.Fatalf("G selected %d, want the last entry 4", inner.cursor)
				}
				content := model.View().Content
				if !strings.Contains(content, "selected detail entry-4") {
					t.Fatalf("post-key view does not show the target selection:\n%s", content)
				}
				if strings.Contains(content, "selected detail entry-0") {
					t.Fatalf("post-key view still shows the stale selection:\n%s", content)
				}
			},
		},
		{
			name: "resize",
			msg: func(t *testing.T, model *framePacedModel) tea.Msg {
				return tea.WindowSizeMsg{Width: 120, Height: 30}
			},
			want: func(t *testing.T, model *framePacedModel) {
				inner := innerListModel(t, model)
				if inner.width != 120 || inner.height != 30 {
					t.Fatalf("resize applied width=%d height=%d, want 120x30", inner.width, inner.height)
				}
				if got, fresh := model.View().Content, model.inner.View().Content; got != fresh {
					t.Fatal("view did not refresh to the resized state immediately")
				}
			},
		},
		{
			name: "accepted snapshot",
			msg: func(t *testing.T, model *framePacedModel) tea.Msg {
				inner := innerListModel(t, model)
				generation := inner.beginRequest(requestSnapshot)
				model.inner = inner
				r := mkRow("snapshot-resource", withGlobal)
				r.Artifact.Description = "independent snapshot detail"
				return snapshotLoadedMsg{
					generation:      generation,
					rows:            []row{r},
					driftAssessment: driftReady,
				}
			},
			want: func(t *testing.T, model *framePacedModel) {
				inner := innerListModel(t, model)
				if len(inner.rows) != 1 || inner.rows[0].Artifact.Name != "snapshot-resource" {
					t.Fatalf("accepted snapshot rows = %v, want snapshot-resource", inner.rows)
				}
				if got := model.View().Content; !strings.Contains(got, "independent snapshot detail") {
					t.Fatalf("view did not refresh to the accepted snapshot immediately:\n%s", got)
				}
			},
		},
		{
			name: "pane change",
			msg:  func(t *testing.T, model *framePacedModel) tea.Msg { return keyPress('?') },
			want: func(t *testing.T, model *framePacedModel) {
				inner := innerListModel(t, model)
				if inner.pane != paneHelp {
					t.Fatalf("? opened pane %d, want paneHelp", inner.pane)
				}
				if got, fresh := model.View().Content, model.inner.View().Content; got != fresh {
					t.Fatal("view did not refresh to the help pane immediately")
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model, clock := build(t)
			initial := model.View()
			if !strings.Contains(initial.Content, "selected detail entry-0") {
				t.Fatalf("initial frame does not describe entry-0:\n%s", initial.Content)
			}
			clock.now = clock.now.Add(time.Millisecond)
			model, _ = updateFramePaced(t, model, tea.MouseWheelMsg{Button: tea.MouseWheelDown, X: 2, Y: 3})
			if !model.framePending {
				t.Fatal("fixture did not leave a pending paced frame")
			}
			if got := model.View().Content; !strings.Contains(got, "selected detail entry-0") {
				t.Fatalf("paced frame left the pre-wheel selection early:\n%s", got)
			}
			staleTick := framePacedTickMsg{generation: model.frameGeneration}

			model, _ = updateFramePaced(t, model, tc.msg(t, model))
			if model.framePending {
				t.Fatal("non-wheel update left the stale frame pending")
			}
			tc.want(t, model)

			before := model.View().Content
			model, _ = updateFramePaced(t, model, staleTick)
			if got := model.View().Content; got != before {
				t.Fatal("stale tick reverted or replaced the current view")
			}
		})
	}

	t.Run("non-list inner command stays executable", func(t *testing.T) {
		probe := &framePacedProbeInner{}
		clock := &framePacedClock{now: time.Unix(100, 0)}
		model := newFramePacedModel(probe)
		model.clock = clock.Now
		model.View()

		model, cmd := updateFramePaced(t, model, tea.MouseWheelMsg{Button: tea.MouseWheelDown, X: 2, Y: 3})
		if model.framePending {
			t.Fatal("wheel on a non-list inner model was paced")
		}
		if cmd != nil {
			t.Fatal("probe wheel returned an unexpected command")
		}
		_, cmd = updateFramePaced(t, model, framePacedProbeRunMsg{})
		if cmd == nil {
			t.Fatal("inner command was dropped by the wrapper")
		}
		if msg := cmd(); msg != (framePacedProbeRanMsg{}) {
			t.Fatalf("inner command executed to %v, want the probe result", msg)
		}
		if !probe.ran {
			t.Fatal("inner command was not executable")
		}
	})
}

type framePacedProbeRunMsg struct{}

type framePacedProbeRanMsg struct{}

type framePacedProbeInner struct {
	wheels int
	ran    bool
}

func (m *framePacedProbeInner) Init() tea.Cmd { return nil }

func (m *framePacedProbeInner) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg.(type) {
	case tea.MouseWheelMsg:
		m.wheels++
	case framePacedProbeRunMsg:
		return m, func() tea.Msg {
			m.ran = true
			return framePacedProbeRanMsg{}
		}
	}
	return m, nil
}

func (m *framePacedProbeInner) View() tea.View {
	return tea.NewView(fmt.Sprintf("probe wheels=%d", m.wheels))
}

// spec: tui-rendering/pacing-retains-terminal-and-error-ownership
// spec: tui-rendering/mouse-reporting-agrees-with-wheel-navigation
func TestFramePacedProgramConstruction(t *testing.T) {
	probe := &framePacedQuitProbe{}
	var output bytes.Buffer
	program := newTUIProgram(probe, tea.WithInput(nil), tea.WithOutput(&output))
	final, err := program.Run()
	if err != nil {
		t.Fatalf("program run: %v", err)
	}
	wrapped, ok := final.(*framePacedModel)
	if !ok {
		t.Fatalf("final model has type %T, want *framePacedModel", final)
	}
	if wrapped.inner != probe {
		t.Fatalf("wrapped inner = %p, want the original probe %p", wrapped.inner, probe)
	}
	got := output.String()
	if !strings.Contains(got, "\x1b[?1049h") {
		t.Fatalf("program did not enter the alternate screen: %q", got)
	}
	for _, sequence := range []string{"\x1b[?1002h", "\x1b[?1006h"} {
		if !strings.Contains(got, sequence) {
			t.Fatalf("program did not enable wheel reporting with %q: %q", sequence, got)
		}
	}
	if strings.Contains(got, "\x1b[?1003h") {
		t.Fatalf("program enabled all-motion tracking: %q", got)
	}
}

type framePacedQuitProbe struct{}

func (m *framePacedQuitProbe) Init() tea.Cmd { return tea.Quit }

func (m *framePacedQuitProbe) Update(tea.Msg) (tea.Model, tea.Cmd) {
	return m, nil
}

func (m *framePacedQuitProbe) View() tea.View {
	v := tea.NewView("quit probe")
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	return v
}
