package tui

import (
	"charm.land/lipgloss/v2"
)

// compositeModal places the rendered modal centered over the base screen
// using Lip Gloss layer composition. Lines of the modal that would fall
// outside the base bounds are clipped by the compositor.
func compositeModal(base, modal string, width, height int) string {
	if modal == "" {
		return base
	}
	col := max(0, (width-lipgloss.Width(modal))/2)
	row := max(0, (height-lipgloss.Height(modal))/2)
	canvas := lipgloss.NewCanvas(max(1, width), max(1, height))
	return canvas.Compose(lipgloss.NewCompositor(
		lipgloss.NewLayer(base),
		lipgloss.NewLayer(modal).X(col).Y(row).Z(1),
	)).Render()
}
