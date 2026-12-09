package session

import (
	"github.com/Adyen/agent-marketplace/internal/materialize"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
)

// mergePlaceDrift folds the deployed-adapter check and the read-only adapter
// view into the materialization drift report. A trusted adapter whose place
// plan still has changes counts once as a syncable missing item. Owned-file
// drift and known unowned collisions are refusal evidence, not syncable
// entries, so they count as broken (visible, never syncable); a target with
// both keeps the broken verdict. Pending trust alone is a warning, not
// drift. Adapter drift names carry a "place:" scheme no harness resource key
// ("<kind>/<name>") can produce, so they can never alias an ordinary
// materialization row in the TUI drift report.
func mergePlaceDrift(report materialize.DriftReport, check pipeline.PlaceCheckResult, view pipeline.DeployedPlaceView) materialize.DriftReport {
	broken := make(map[string]bool)
	for _, pkg := range view.Packages {
		if len(pkg.Drift) > 0 && !broken[pkg.TargetID] {
			broken[pkg.TargetID] = true
			report.Broken = append(report.Broken, materialize.DriftItem{Name: "place:" + pkg.TargetID, Reason: materialize.DriftBroken})
		}
	}
	for _, collision := range view.Collisions {
		if !broken[collision.TargetID] {
			broken[collision.TargetID] = true
			report.Broken = append(report.Broken, materialize.DriftItem{Name: "place:" + collision.TargetID, Reason: materialize.DriftBroken})
		}
	}
	for _, targetID := range check.Drift {
		if !broken[targetID] {
			report.Missing = append(report.Missing, materialize.DriftItem{Name: "place:" + targetID, Reason: materialize.DriftMissing})
		}
	}
	return report
}

// placePendingTrustWarnings reports each adapter the read-only place view
// marks pending-trust as a typed warning whose remediation names the exact
// `adapter trust` command, instead of generic doctor advice.
func placePendingTrustWarnings(view pipeline.DeployedPlaceView) []error {
	var warnings []error
	for _, target := range view.Targets {
		if target.ApprovalStatus == "pending-trust" {
			warnings = append(warnings, &pipeline.PlaceApprovalPendingError{TargetID: target.TargetID})
		}
	}
	return warnings
}
