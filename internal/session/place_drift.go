package session

import (
	"slices"

	"github.com/Adyen/agent-marketplace/internal/materialize"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
)

// mergePlaceDrift folds the deployed-adapter check and the read-only adapter
// view into the materialization drift report. A trusted adapter whose place
// plan still has changes counts once as a syncable missing item. Owned-file
// drift, known unowned collisions, and aggregate-only refusals count as
// broken; mixed aggregate refusals keep actionable work syncable, while
// existing file/collision evidence retains the broken verdict. Pending trust
// alone is a warning, not drift. Adapter drift names carry a "place:" scheme
// no harness resource key ("<kind>/<name>") can produce, so they can never
// alias an ordinary materialization row in the TUI drift report.
func mergePlaceDrift(report materialize.DriftReport, check pipeline.PlaceCheckResult, view pipeline.DeployedPlaceView) materialize.DriftReport {
	broken := make(map[string]bool)
	markBroken := func(targetID string) {
		if broken[targetID] {
			return
		}
		broken[targetID] = true
		report.Broken = append(report.Broken, materialize.DriftItem{Name: "place:" + targetID, Reason: materialize.DriftBroken})
	}
	for _, pkg := range view.Packages {
		if len(pkg.Drift) > 0 {
			markBroken(pkg.TargetID)
		}
	}
	for _, collision := range view.Collisions {
		markBroken(collision.TargetID)
	}
	for _, targetID := range check.Actionable {
		if !broken[targetID] {
			report.Missing = append(report.Missing, materialize.DriftItem{Name: "place:" + targetID, Reason: materialize.DriftMissing})
		}
	}
	for _, targetID := range check.AggregateRefused {
		if !slices.Contains(check.Actionable, targetID) {
			markBroken(targetID)
		}
	}
	return report
}
