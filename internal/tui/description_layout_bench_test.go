package tui

import "testing"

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
		next, _ := m.toggleDescriptionLayout()
		m = next.(Model)
	}
}
