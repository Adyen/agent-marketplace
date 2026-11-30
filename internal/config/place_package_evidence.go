package config

import (
	"fmt"
	"strings"
)

type PlacePackageEvidence struct {
	TargetID, ApprovalStatus, CanonicalRoot, InstallationID string
	ProfileRevision, PackageRevision                        string
	Placement, CheckName, CheckScope, Verification          string
	Verified                                                bool
	HostVersion, HostVersionStatus                          string
	ManualSetup, UnmetRequires, Drift                       []string
	RuntimeEvidence                                         string
}

func FormatPlacePackageEvidence(e PlacePackageEvidence) []string {
	lines := []string{
		"target: " + e.TargetID,
		"approval: " + e.ApprovalStatus,
		"canonical root: " + e.CanonicalRoot,
		"installation: " + e.InstallationID,
		"profile revision: " + e.ProfileRevision,
		"package revision: " + e.PackageRevision,
		"placement: " + e.Placement,
	}
	if e.CheckName == "" {
		lines = append(lines, "verification: not-configured (unverified)")
	} else {
		lines = append(lines, fmt.Sprintf("check: %s (%s), %s", e.CheckName, e.CheckScope, e.Verification))
		if !e.Verified {
			lines[len(lines)-1] += " (unverified)"
		}
	}
	version := e.HostVersionStatus
	if e.HostVersion != "" {
		version = strings.TrimSpace(e.HostVersion + " " + version)
	}
	if version == "" {
		version = "unknown"
	}
	lines = append(lines, "host version: "+version)
	if len(e.ManualSetup) == 0 {
		lines = append(lines, "manual setup: none declared")
	} else {
		lines = append(lines, "pending manual setup: "+strings.Join(e.ManualSetup, "; "))
	}
	if len(e.UnmetRequires) == 0 {
		lines = append(lines, "unmet requires: none")
	} else {
		lines = append(lines, "unmet requires: "+strings.Join(e.UnmetRequires, ", "))
		lines = append(lines, "remediation: install the required package with agent-marketplace")
	}
	if len(e.Drift) == 0 {
		lines = append(lines, "file drift: none")
	} else {
		lines = append(lines, "file drift: "+strings.Join(e.Drift, ", "))
	}
	runtime := e.RuntimeEvidence
	if runtime == "" {
		runtime = "not exercised"
	}
	lines = append(lines, "runtime evidence: "+runtime)
	return lines
}
