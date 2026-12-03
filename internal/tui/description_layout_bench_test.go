package tui

import (
	"fmt"
	"testing"
)

func stackedBenchmarkModel(b *testing.B) Model {
	b.Helper()
	r := mkRow("selected-resource-with-a-long-name", withProject, withRegistry("https://example.com/a/very/long/registry/location.git", "registry-with-a-long-name"))
	r.Artifact.Path = "/a/very/long/cache/location/that/must-wrap/SKILL.md"
	r.Artifact.Description = "long description content that wraps in the detail pane"
	m := modelWithSelectedRow(b, r)
	m.width = 80
	m.height = 24
	m.descriptionLayout = descriptionLayoutStacked
	return m
}

func BenchmarkRenderBaseScreenStacked(b *testing.B) {
	m := stackedBenchmarkModel(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = m.renderBaseScreen()
	}
}

func BenchmarkRenderDetailStacked(b *testing.B) {
	m := stackedBenchmarkModel(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = renderDetail(m)
	}
}

// BenchmarkToggleDescriptionLayoutDiskIO includes the atomic preference-file
// write in a temporary state directory on each toggle.
func BenchmarkToggleDescriptionLayoutDiskIO(b *testing.B) {
	b.Setenv("XDG_STATE_HOME", b.TempDir())
	defer benchDiscardLogs()()
	m := NewModel("/repo", b.TempDir())
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		next, cmd := m.toggleDescriptionLayout()
		if cmd != nil {
			b.Fatal("preference save failed")
		}
		m = next.(Model)
	}
}

// Includes preference disk I/O and rebuilding a populated list's height cache.
func BenchmarkToggleDescriptionLayoutPopulatedDiskIO(b *testing.B) {
	b.Setenv("XDG_STATE_HOME", b.TempDir())
	defer benchDiscardLogs()()
	m := NewModel("/repo", b.TempDir())
	m.width, m.height = 80, 24
	for i := 0; i < 1000; i++ {
		m.rows = append(m.rows, mkRow(fmt.Sprintf("resource-%04d-with-a-long-name", i), withGlobal))
	}
	m.filteredRows = m.rows
	m.recomputeView()
	m.cursor = len(m.flatItems) - 1
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		next, cmd := m.toggleDescriptionLayout()
		if cmd != nil {
			b.Fatal("preference save failed")
		}
		m = next.(Model)
	}
}

// Includes opening, previewing, and accepting grouping plus preference disk I/O.
func BenchmarkConfirmViewSettingsDiskIO(b *testing.B) {
	b.Setenv("XDG_STATE_HOME", b.TempDir())
	defer benchDiscardLogs()()
	m := NewModel("/repo", b.TempDir())
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		next, cmd := changeConfirmedPreference(m, true)
		if cmd != nil {
			b.Fatal("preference save failed")
		}
		m = next
	}
}
