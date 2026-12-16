package tui

import (
	"path/filepath"
	"strings"

	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
	"github.com/charmbracelet/x/ansi"
)

func (m Model) placeRows() []row {
	var rows []row
	for _, target := range m.placeView.Targets {
		target := target
		rows = append(rows, row{
			Artifact:    resolver.ResolvedArtifact{Entry: catalog.Entry{Name: target.TargetID}},
			PlaceTarget: &target,
		})
		packages := make(map[string]int)
		for _, pkg := range m.placeView.Packages {
			if pkg.TargetID != target.TargetID {
				continue
			}
			pkg := pkg
			key := placePackageViewKey(pkg.TargetID, pkg.Kind, pkg.Name)
			packages[key] = len(rows)
			rows = append(rows, row{
				Artifact:     resolver.ResolvedArtifact{Entry: catalog.Entry{Name: pkg.Name}},
				PlacePackage: &pkg,
			})
		}
		for _, collision := range m.placeView.Collisions {
			if collision.TargetID != target.TargetID {
				continue
			}
			key := placePackageViewKey(collision.TargetID, collision.Kind, collision.Name)
			if index, ok := packages[key]; ok {
				rows[index].PlaceCollisions = append(rows[index].PlaceCollisions, collision)
				continue
			}
			pkg := pipeline.PlaceStatusRow{
				TargetID: collision.TargetID, InstallationID: target.InstallationID,
				CanonicalRoot: target.CanonicalRoot, ApprovalStatus: target.ApprovalStatus,
				Kind: collision.Kind, Name: collision.Name, Placement: "not installed",
				ProfileRevision: target.ProfileRevision, Verification: "unknown",
				RuntimeEvidence: "not exercised",
			}
			rows = append(rows, row{
				Artifact:     resolver.ResolvedArtifact{Entry: catalog.Entry{Name: pkg.Name}},
				PlacePackage: &pkg, PlaceCollisions: []pipeline.PlaceCollision{collision},
			})
		}
	}
	for i := range m.adapterResources {
		listing := m.adapterResources[i]
		targetID, _, ok := nameutil.SplitPlaceKind(listing.Kind)
		if !ok || targetID == "" {
			continue
		}
		rows = append(rows, row{
			Artifact:        resolver.ResolvedArtifact{Entry: catalog.Entry{Name: listing.Name}},
			AdapterKind:     listing.Kind,
			AdapterResource: &listing,
			IsAvailable:     !listing.Selected,
			EnabledGlobal:   listing.Selected,
			RegistryName:    listing.Source,
		})
	}
	return rows
}

type placeAdapterGroup struct {
	targetID string
	rows     []row
}

func placeRowTargetID(r row) string {
	if r.PlaceTarget != nil {
		return r.PlaceTarget.TargetID
	}
	if r.PlacePackage != nil {
		return r.PlacePackage.TargetID
	}
	if r.AdapterResource != nil {
		targetID, _, _ := nameutil.SplitPlaceKind(r.AdapterResource.Kind)
		return targetID
	}
	return ""
}

func groupPlaceRowsByAdapter(rows []row) []placeAdapterGroup {
	var groups []placeAdapterGroup
	indexByTarget := make(map[string]int)
	for _, r := range rows {
		targetID := placeRowTargetID(r)
		if targetID == "" {
			continue
		}
		idx, ok := indexByTarget[targetID]
		if !ok {
			idx = len(groups)
			indexByTarget[targetID] = idx
			groups = append(groups, placeAdapterGroup{targetID: targetID})
		}
		groups[idx].rows = append(groups[idx].rows, r)
	}
	return groups
}

func placePackageViewKey(targetID, kind, name string) string {
	return targetID + "\x00" + kind + "\x00" + name
}

func placeRowSearchText(r row) string {
	if r.PlaceTarget != nil {
		target := r.PlaceTarget
		state := "disabled"
		if target.Enabled {
			state = "enabled"
		}
		return strings.Join([]string{"adapter", target.TargetID, target.ApprovalStatus, state}, " ")
	}
	if r.AdapterResource != nil {
		resource := r.AdapterResource
		state := "available"
		if resource.Selected {
			state = "selected"
		}
		return strings.Join([]string{"adapter-resource", resource.Kind, nameutil.FormatPlaceKindDisplay(resource.Kind), resource.Name, resource.Source, state}, " ")
	}
	if r.PlacePackage == nil {
		return ""
	}
	pkg := r.PlacePackage
	parts := []string{
		pkg.TargetID, pkg.Kind, pkg.Name, pkg.Verification,
		strings.Join(pkg.ManualSetup, " "), strings.Join(pkg.UnmetRequires, " "),
		placePackageListStatus(pkg, r.PlaceCollisions),
	}
	if len(pkg.Drift) > 0 {
		parts = append(parts, "drift", "drifted", strings.Join(pkg.Drift, " "))
	}
	return strings.Join(parts, " ")
}

func placePackageListStatus(pkg *pipeline.PlaceStatusRow, collisions []pipeline.PlaceCollision) string {
	var status []string
	if len(collisions) > 0 {
		status = append(status, "unowned collision")
	} else if pkg.Verification == "not-configured" {
		status = append(status, "not-configured")
	} else if pkg.Verification == "verification-pending" {
		status = append(status, "verification pending")
	} else if pkg.Verification == "failed" {
		status = append(status, "verification failed")
	} else if pkg.Verification == "passed" {
		status = append(status, "passed")
	}
	if len(pkg.Drift) > 0 {
		status = append(status, "drifted")
	}
	if len(pkg.ManualSetup) > 0 {
		status = append(status, "manual setup pending")
	}
	if len(pkg.UnmetRequires) > 0 {
		status = append(status, "unmet prerequisite")
	}
	return strings.Join(status, " · ")
}

func placeListRowText(r row) string {
	if target := r.PlaceTarget; target != nil {
		enabled := "disabled"
		if target.Enabled {
			enabled = "enabled"
		}
		return "Adapter " + target.TargetID + " · " + enabled + " · " + target.ApprovalStatus
	}
	if pkg := r.PlacePackage; pkg != nil {
		kind := strings.TrimPrefix(pkg.Kind, pkg.TargetID+"/")
		return kind + " " + pkg.Name + " · " + placePackageListStatus(pkg, r.PlaceCollisions)
	}
	if resource := r.AdapterResource; resource != nil {
		state := "available"
		if resource.Selected {
			state = "selected"
		}
		_, kind, _ := nameutil.SplitPlaceKind(resource.Kind)
		return kind + " " + resource.Name + " · " + state + " · " + resource.Source
	}
	return ""
}

func placeRowGlyph(r row) string {
	if r.PlaceTarget != nil {
		if r.PlaceTarget.ApprovalStatus == "trusted" {
			return "●"
		}
		return "!"
	}
	if r.AdapterResource != nil {
		if r.AdapterResource.Selected {
			return "●"
		}
		return "○"
	}
	if r.PlacePackage == nil {
		return " "
	}
	if r.PlacePackage.Verification == "failed" {
		return "✗"
	}
	if len(r.PlaceCollisions) > 0 || len(r.PlacePackage.Drift) > 0 || r.PlacePackage.Verification == "not-configured" {
		return "!"
	}
	if r.PlacePackage.Verification == "passed" {
		return "●"
	}
	return "◐"
}

func renderPlaceDetail(r row) string {
	if resource := r.AdapterResource; resource != nil {
		state := "available"
		if resource.Selected {
			state = "selected"
		}
		return strings.Join([]string{
			"Adapter resource",
			"kind: " + sanitizeTerminalData(nameutil.FormatPlaceKindDisplay(resource.Kind), terminalSingleLine),
			"name: " + sanitizeTerminalData(resource.Name, terminalSingleLine),
			"source: " + sanitizeTerminalData(resource.Source, terminalSingleLine),
			"state: " + state,
			"",
			"space = toggle",
		}, "\n")
	}
	var evidence config.PlacePackageEvidence
	if target := r.PlaceTarget; target != nil {
		evidence = config.PlacePackageEvidence{
			TargetID: target.TargetID, ApprovalStatus: target.ApprovalStatus,
			CanonicalRoot: target.CanonicalRoot, InstallationID: target.InstallationID,
			ProfileRevision: target.ProfileRevision, PackageRevision: "not applicable",
			Placement: "selected adapter", RuntimeEvidence: "not exercised",
		}
	} else if pkg := r.PlacePackage; pkg != nil {
		evidence = config.PlacePackageEvidence{
			TargetID: pkg.TargetID, ApprovalStatus: pkg.ApprovalStatus,
			CanonicalRoot: pkg.CanonicalRoot, InstallationID: pkg.InstallationID,
			ProfileRevision: pkg.ProfileRevision, PackageRevision: pkg.PackageRevision,
			Placement: pkg.Placement, CheckName: pkg.CheckName, CheckScope: pkg.CheckScope,
			Verification: pkg.Verification, Verified: pkg.Verified,
			HostVersion: pkg.HostVersion, HostVersionStatus: pkg.HostVersionStatus,
			ManualSetup: pkg.ManualSetup, UnmetRequires: pkg.UnmetRequires,
			Drift: pkg.Drift, RuntimeEvidence: pkg.RuntimeEvidence,
		}
	}
	lines := config.FormatPlacePackageEvidence(evidence)
	for i := range lines {
		lines[i] = sanitizeTerminalData(lines[i], terminalSingleLine)
	}
	for _, collision := range r.PlaceCollisions {
		lines = append(lines,
			"unowned collision: "+sanitizeTerminalData(filepath.Join(evidence.CanonicalRoot, collision.DestinationPath), terminalSingleLine),
			"remediation: "+sanitizeTerminalData(collision.Guidance, terminalSingleLine),
		)
	}
	return strings.Join(lines, "\n")
}

func fitPlaceDetail(content string, width int) string {
	var lines []string
	for _, line := range strings.Split(content, "\n") {
		lines = append(lines, strings.Split(ansi.Wrap(line, max(1, width), ""), "\n")...)
	}
	return strings.Join(lines, "\n")
}
