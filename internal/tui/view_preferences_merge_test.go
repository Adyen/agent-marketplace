package tui

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func changeConfirmedPreference(m Model, grouping bool) (Model, tea.Cmd) {
	if !grouping {
		next, cmd := m.toggleDescriptionLayout()
		return next.(Model), cmd
	}
	m.openViewSettingsModal()
	next, _ := m.Update(keyNamed("right"))
	next, cmd := next.Update(keyNamed("enter"))
	return next.(Model), cmd
}

// spec: tui-startup/confirmed-preference-saves-handle-unreadable-and-invalid-files
func TestConfirmedPreferenceSavePreservesOtherSetting(t *testing.T) {
	for _, grouping := range []bool{true, false} {
		for _, failure := range []string{"unreadable", "malformed", "unsupported", "invalid", "missing"} {
			name := "layout/" + failure
			if grouping {
				name = "grouping/" + failure
			}
			t.Run(name, func(t *testing.T) {
				m := newViewModel(t, groupingTestRows())
				m.applyViewSettings(viewSettings{GroupBy: axisKind, ThenBy: axisSource})
				m.descriptionLayout = descriptionLayoutStacked
				if err := saveViewPreferences(m.homeDir, m.viewSettings, m.descriptionLayout); err != nil {
					t.Fatal(err)
				}
				p := prefsFile(t)
				original, err := os.ReadFile(p)
				if err != nil {
					t.Fatal(err)
				}
				switch failure {
				case "unreadable":
					if err := os.Chmod(p, 0); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = os.Chmod(p, 0o600) })
					if _, err := readViewPreferencesFile(m.homeDir); !errors.Is(err, os.ErrPermission) {
						t.Fatalf("fixture must be unreadable: %v", err)
					}
				case "missing":
					if err := os.Remove(p); err != nil {
						t.Fatal(err)
					}
				default:
					data := map[string]string{
						"malformed":   "{broken",
						"unsupported": `{"version":99}`,
						"invalid":     `{"version":1,"view":{"groupBy":"invalid"}}`,
					}[failure]
					if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				m, cmd := changeConfirmedPreference(m, grouping)
				wantView := viewSettings{GroupBy: axisKind, ThenBy: axisSource}
				wantLayout := descriptionLayoutSideBySide
				if grouping {
					wantView = viewSettings{GroupBy: axisStatus, ThenBy: axisSource}
					wantLayout = descriptionLayoutStacked
				}
				if m.viewSettings != wantView || m.descriptionLayout != wantLayout {
					t.Fatalf("session change lost: %+v, %s", m.viewSettings, m.descriptionLayout)
				}
				if failure == "unreadable" {
					if cmd == nil {
						t.Error("unreadable file must refuse saving with visible feedback")
					} else if msg, ok := cmd().(toastMsg); !ok || msg.historyText != "View preferences could not be saved" {
						t.Errorf("missing save warning: %#v", msg)
					}
					if info, err := os.Stat(p); err != nil || info.Mode().Perm() != 0 {
						t.Errorf("unreadable file replaced: %v, %v", info, err)
					}
					if err := os.Chmod(p, 0o600); err != nil {
						t.Fatal(err)
					}
					if got, err := os.ReadFile(p); err != nil || !bytes.Equal(got, original) {
						t.Fatalf("unreadable preference bytes changed: %v", err)
					}
					s, layout, warning := loadViewPreferences(m.homeDir)
					if warning != "" || s != (viewSettings{GroupBy: axisKind, ThenBy: axisSource}) || layout != descriptionLayoutStacked {
						t.Fatalf("unreadable preferences overwritten: %+v, %s, %s", s, layout, warning)
					}
					// Once reading recovers, an explicit change can save again.
					m, cmd = changeConfirmedPreference(m, grouping)
					wantView = viewSettings{GroupBy: axisKind, ThenBy: axisSource}
					wantLayout = descriptionLayoutStacked
					if grouping {
						wantView = viewSettings{GroupBy: axisSource, ThenBy: axisNone}
					}
					if m.viewSettings != wantView || m.descriptionLayout != wantLayout {
						t.Fatalf("recovered session = %+v, %s; want %+v, %s", m.viewSettings, m.descriptionLayout, wantView, wantLayout)
					}
				}
				if cmd != nil {
					t.Fatal("readable preferences should save")
				}
				restarted := NewModel("/repo", m.homeDir)
				if restarted.viewSettings != wantView || restarted.descriptionLayout != wantLayout {
					t.Fatalf("restart = %+v, %s; want %+v, %s", restarted.viewSettings, restarted.descriptionLayout, wantView, wantLayout)
				}
				entries, err := os.ReadDir(filepath.Dir(p))
				if err != nil || len(entries) != 1 || entries[0].Name() != "tui.json" {
					t.Fatalf("preference save left residue: %v, %v", entries, err)
				}
			})
		}
	}
}

// spec: tui-startup/confirmed-preference-saves-handle-unreadable-and-invalid-files
func TestMalformedPreferenceRepairDoesNotAcceptGroupingPreview(t *testing.T) {
	m := newViewModel(t, groupingTestRows())
	m.applyViewSettings(viewSettings{GroupBy: axisKind, ThenBy: axisSource})
	if err := saveViewPreferences(m.homeDir, m.viewSettings, m.descriptionLayout); err != nil {
		t.Fatal(err)
	}
	m.openViewSettingsModal()
	next, _ := m.Update(keyNamed("right"))
	m = next.(Model)
	if m.viewSettings.GroupBy != axisStatus {
		t.Fatal("fixture did not preview a different grouping")
	}
	if err := os.WriteFile(prefsFile(t), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	next, cmd := m.toggleDescriptionLayout()
	if cmd != nil {
		t.Fatal("repair failed")
	}
	m = next.(Model)
	restarted := NewModel("/repo", m.homeDir)
	if restarted.viewSettings != (viewSettings{GroupBy: axisKind, ThenBy: axisSource}) || restarted.descriptionLayout != descriptionLayoutStacked {
		t.Fatalf("repair accepted grouping preview: %+v, %s", restarted.viewSettings, restarted.descriptionLayout)
	}
}
