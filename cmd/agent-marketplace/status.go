package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	targetmeta "github.com/Adyen/agent-marketplace/pkg/harness-compilation/target"

	"github.com/Adyen/agent-marketplace/internal/cache"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"github.com/Adyen/agent-marketplace/internal/harness"
	"github.com/Adyen/agent-marketplace/internal/lifecycle"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/internal/materialize"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/internal/session"
	"github.com/Adyen/agent-marketplace/internal/skill"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
)

type statusRow struct {
	Kind     string
	Name     string
	Harness  string
	Target   string
	Registry string
	Ref      string
	Cache    string
	Source   config.Source
	Via      string
}

type pluginRevisionRow struct {
	Plugin    string
	Target    string
	Locked    string
	Installed string
	Blocker   string
}

type orphanedSymlinkRow struct {
	Name   string
	Target string
}

type excludedRow struct {
	Name     string
	Registry string
	Ref      string
}

type localRegistryRow struct {
	URL  string
	Ref  string
	Path string
}

type collisionRow struct {
	Name    string
	Details string
}

type errorRow struct {
	Message string
}

type requirementRow struct {
	Resource    string
	Requirement string
	Reason      string
	Remediation string
}

type statusView struct {
	verbose             bool
	diag                config.ManagedInstallationDiagnostics
	warnings            []error
	statusRows          []statusRow
	placePackages       []pipeline.PlaceStatusRow
	pluginRevisions     []pluginRevisionRow
	locallyExcluded     []excludedRow
	localRegistries     []localRegistryRow
	orphaned            []orphanedSymlinkRow
	collisions          []collisionRow
	requirements        []requirementRow
	errorRows           []errorRow
	dryRunReport        *materialize.Report
	cacheUnknown        bool
	targetHarnesses     []string
	targetSource        config.Source
	machineTargets      []string
	machineTargetSource config.Source
	harnessTargets      []harnessTargetRow
	lockMetadata        []pipeline.LockMetadata
	marketplaceStatuses []marketplace.PinStatus
}

func newStatusCmd() *cobra.Command {
	var verbose, jsonOutput bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show the current sync state for enabled skills",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runStatus(cmd.Context(), cmd.OutOrStdout(), time.Now(), statusOutputOptions{verbose: verbose, json: jsonOutput})
		},
	}
	cmd.Flags().BoolVar(&verbose, "verbose", false, "Print full per-resource adapter evidence")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Print adapter resource evidence as JSON")
	return cmd
}

type statusOutputOptions struct {
	verbose bool
	json    bool
}

var runStatusMaterialize = materialize.Run

func runStatus(ctx context.Context, out io.Writer, now time.Time, opts statusOutputOptions) error {
	if err := lifecycle.PrepareDependencyTransactions(ctx, true); err != nil {
		return err
	}
	repoRoot := config.FindRepoRoot()

	ws, err := pipeline.NewWorkspace(repoRoot, config.FindLocalConfigDir())
	if err != nil {
		return err
	}
	// Use the resolved scope policy for dry-run drift detection. status exists
	// to explain misconfiguration, so an invalid mode or a failed drift probe
	// is reported as an error row rather than suppressing every other
	// diagnostic. File mode returns manifest and containment problems here as
	// hard errors.
	inspection, releaseExactLease := pipeline.Inspect(ctx, pipeline.InspectOptions{
		Resolve: pipeline.ResolveOptions{
			Workspace:          ws,
			CatalogMode:        catalog.LoadModeInspect,
			ReadOnlyExactLocks: true,
			// Marketplace selections resolve into artifacts from the verified
			// local cache, so the desired set matches sync --check without
			// downloading artifacts or writing files.
			MarketplaceArtifactsFromCache: true,
			ReportDeclaredHarnesses:       true,
			EnablePlaceSync:               true,
		},
		DryRun:                         runStatusMaterialize,
		SkipMaterializeOnResolveErrors: true,
	})
	defer releaseExactLease()
	result := inspection.ResolveResult
	dryRunReport := inspection.Report
	placePackages, placeWarnings := pipeline.InspectDeployedPlaceStatus(ctx, result)

	catalogEntries := make(map[string][]catalog.Entry, len(result.CatalogLoad.Catalogs))
	for k, v := range result.CatalogLoad.Catalogs {
		catalogEntries[k] = v.Entries
	}

	cacheFreshness := make(map[string]string)
	if result.LoadedCfg != nil {
		for _, entry := range result.LoadedCfg.Registries {
			catalogKey := entry.CatalogKey
			if entry.IsLocal() {
				cacheFreshness[catalogKey] = "local"
			} else {
				cacheFreshness[catalogKey] = describeCacheFreshness(catalogKey, now)
			}
		}
	}
	if inspection.MaterializeErr != nil {
		slog.Warn("status drift check failed", "error", inspection.MaterializeErr)
	}

	// Build orphaned rows from files that would be removed.
	orphaned := buildOrphanedRows(dryRunReport)

	var locallyExcluded []excludedRow
	var localRegistries []localRegistryRow
	var secondResolveRealErrs []error
	localCfg := result.LocalCfg
	if localCfg != nil {
		if withoutLocalExcludes, changed := statusWithoutLocalExclusions(result.LoadedCfg); changed {
			// Probe the same admitted catalogs and locks, changing only the
			// personal-local source exclusions. Keep includes, dynamic selection,
			// required policy, and every other layer's exclusions intact.
			secondResolveOpts := []resolver.ResolveOption{
				resolver.WithContext(ctx),
				resolver.WithResources(result.CatalogLoad.ResourceCatalogs),
				resolver.WithMalformed(catalog.MalformedByKey(result.CatalogLoad.Catalogs)),
				resolver.WithTargetHarnesses(result.TargetHarnesses),
				resolver.WithMachineTargetHarnesses(result.MachineTargetHarnesses),
			}
			// The second resolve keeps the Marketplace view consistent with the
			// primary one: when the pipeline resolved Marketplace artifacts
			// from cache, the excluded diff must see the same artifacts. The
			// metadata-only inspection remains the fallback for callers that
			// did not opt in.
			if result.MarketplaceArtifactResolver != nil {
				secondResolveOpts = append(secondResolveOpts, resolver.WithMarketplaceResolver(result.MarketplaceArtifactResolver))
			} else if result.MarketplaceInspection != nil {
				secondResolveOpts = append(secondResolveOpts, resolver.WithMarketplaceResolver(*result.MarketplaceInspection))
			}
			withoutLocalExcludes = pipeline.StatusCompiledMarketplaceConfig(withoutLocalExcludes)
			resolvedWithoutExcludes, secondResolveErrs := resolver.Resolve(withoutLocalExcludes, catalogEntries, localCfg, secondResolveOpts...)
			for _, e := range secondResolveErrs {
				if !resolver.IsWarning(e) && !resolver.IsSoftSelectedNotFound(e) && !resolver.IsSoftSelectedMalformed(e) &&
					!pipeline.IsMarketplaceCacheMetadataMissingWarning(e) {
					secondResolveRealErrs = append(secondResolveRealErrs, e)
				}
			}
			locallyExcluded = buildExcludedRows(resolvedWithoutExcludes, result.Resolved)
		}

		if len(localCfg.Registries) > 0 {
			localRegistries = make([]localRegistryRow, 0, len(localCfg.Registries))
			for _, entry := range localCfg.Registries {
				localRegistries = append(localRegistries, localRegistryRow{
					URL:  entry.URL,
					Ref:  entry.Ref,
					Path: entry.Path,
				})
			}
			slices.SortFunc(localRegistries, func(a, b localRegistryRow) int {
				if c := cmp.Compare(a.URL, b.URL); c != 0 {
					return c
				}
				if c := cmp.Compare(a.Ref, b.Ref); c != 0 {
					return c
				}
				return cmp.Compare(a.Path, b.Path)
			})
		}
	}

	statusRows := buildStatusRows(repoRoot, result.Resolved, cacheFreshness, dryRunReport)
	applyExactLockFreshness(statusRows, result.LockMetadata)
	pluginRevisions, err := buildPluginRevisionRows(repoRoot, result.Resolved, result.LockMetadata, dryRunReport)
	if err != nil {
		return fmt.Errorf("read installed plugin revisions: %w", err)
	}
	// A Marketplace pin that failed to resolve is already reported as a hard
	// error naming the pin. Its dependents must not also be told to select a
	// resource that is selected; the resolution failure is the actionable fact.
	pendingMarketplacePins := pipeline.MarketplacePendingPins(result.ResolveErrors)
	requirementRows, resolveErrs := splitRequirementWarnings(
		pipeline.SuppressUnmetMarketplaceRequirements(result.ResolveErrors, pendingMarketplacePins))
	collisionRows := splitResolveErrors(resolveErrs)

	// Convert overlap warnings to collision rows so they appear in the
	// NAME COLLISIONS section, not ERRORS. Hard catalog errors are already
	// captured in result.Errors after pipeline.Resolve filters out overlap
	// warnings, so we do not need to duplicate them here.
	for _, err := range result.CatalogErrors {
		if catalog.IsOverlapWarning(err) {
			collisionRows = append(collisionRows, collisionRow{
				Name:    "overlap",
				Details: err.Error(),
			})
		}
	}

	inspectionErrors := make([]error, 0, len(inspection.Issues))
	for _, issue := range inspection.Issues {
		if issue.Severity != pipeline.IssueError {
			continue
		}
		if issue.Category == pipeline.IssueMaterialization && pipeline.IsPromotedDiagnostic(issue.Err) {
			continue
		}
		inspectionErrors = append(inspectionErrors, issue.Err)
	}
	errorRows := buildErrorRows(inspectionErrors, secondResolveRealErrs)

	targetHarnesses := sortedTargetNames(result.TargetHarnesses)
	machineTargets := sortedTargetNames(result.MachineTargetHarnesses)
	harnessTargets, err := buildHarnessTargetRows(repoRoot, append(slices.Clone(targetHarnesses), machineTargets...))
	if err != nil {
		return fmt.Errorf("resolve harness target roots: %w", err)
	}
	reportTargetHarnesses := targetHarnesses
	reportTargetSource := result.TargetHarnessSource
	reportMachineTargets := machineTargets
	reportMachineSource := result.MachineTargetHarnessSource
	if len(targetHarnesses) == 0 && len(result.DeclaredTargetHarnesses) > 0 {
		reportTargetHarnesses = sortedTargetNames(result.DeclaredTargetHarnesses)
		reportTargetSource = result.DeclaredTargetHarnessSource
		reportMachineTargets = sortedTargetNames(result.DeclaredMachineTargetHarnesses)
		reportMachineSource = result.DeclaredMachineTargetSource
	}

	var statusWarnings []error
	for _, issue := range inspection.Issues {
		if issue.Severity == pipeline.IssueWarning {
			statusWarnings = append(statusWarnings, issue.Err)
		}
	}
	statusWarnings = append(statusWarnings, placeWarnings...)
	for _, pin := range result.MarketplaceStatuses {
		if !pin.RemovedUpstream {
			continue
		}
		statusWarnings = append(statusWarnings, marketplace.RemovedMarketplacePinWarning(
			config.MarketplaceEntry{URL: pin.URL, Alias: pin.Alias, Required: pin.Required},
			config.MarketplaceResourcePin{
				RegistryID: pin.RegistryID, Kind: pin.Kind, Name: pin.Name, InstalledName: pin.InstalledName,
			},
		))
	}

	var writeErr error
	if opts.json {
		writeErr = writeStatusPlaceJSON(out, placePackages)
	} else {
		writeErr = writeStatusSections(out, statusView{
			verbose:             opts.verbose,
			diag:                result.Diagnostics,
			warnings:            statusWarnings,
			statusRows:          statusRows,
			placePackages:       placePackages,
			pluginRevisions:     pluginRevisions,
			locallyExcluded:     locallyExcluded,
			localRegistries:     localRegistries,
			orphaned:            orphaned,
			collisions:          collisionRows,
			requirements:        requirementRows,
			errorRows:           errorRows,
			dryRunReport:        dryRunReport,
			cacheUnknown:        pipeline.HasUnresolvedMarketplaceCacheEvidence(result.ResolveErrors),
			targetHarnesses:     reportTargetHarnesses,
			targetSource:        reportTargetSource,
			machineTargets:      reportMachineTargets,
			machineTargetSource: reportMachineSource,
			harnessTargets:      harnessTargets,
			lockMetadata:        result.LockMetadata,
			marketplaceStatuses: result.MarketplaceStatuses,
		})
	}
	if writeErr != nil {
		return writeErr
	}

	var failureErrs []error
	for _, issue := range inspection.Issues {
		if issue.Severity == pipeline.IssueError {
			failureErrs = append(failureErrs, issue.Err)
		}
	}
	return errors.Join(failureErrs...)
}

func splitRequirementWarnings(errs []error) ([]requirementRow, []error) {
	rows := make([]requirementRow, 0)
	other := make([]error, 0, len(errs))
	for _, err := range errs {
		var warning *resolver.UnmetRequirementWarning
		if !errors.As(err, &warning) {
			other = append(other, err)
			continue
		}
		rows = append(rows, requirementRow{
			Resource:    fmt.Sprintf("%s:%s", skill.KindLabel(warning.ResourceKind), warning.ResourceName),
			Requirement: fmt.Sprintf("%s:%s", skill.KindLabel(warning.Requirement.Kind), warning.Requirement.Name),
			Reason:      string(warning.Reason),
			Remediation: warning.Remediation(),
		})
	}
	slices.SortFunc(rows, func(a, b requirementRow) int {
		if result := cmp.Compare(a.Resource, b.Resource); result != 0 {
			return result
		}
		return cmp.Compare(a.Requirement, b.Requirement)
	})
	return rows, other
}

// describeCacheFreshness returns a human-readable string describing
// how fresh the cache directory is.
func describeCacheFreshness(catalogKey string, now time.Time) string {
	// Strip the synthetic ":HASH" suffix for path-specific entries so
	// we stat the real cache directory on disk.
	cachePath := cache.BaseCachePath(catalogKey)
	info, err := os.Stat(cachePath)
	if err != nil || !info.IsDir() {
		return "missing"
	}

	if now.Sub(info.ModTime()) > staleCacheThreshold {
		return "stale"
	}

	return fmt.Sprintf("last fetched: %s", info.ModTime().UTC().Format(time.RFC3339))
}

const staleCacheThreshold = 24 * time.Hour

func applyExactLockFreshness(rows []statusRow, metadata []pipeline.LockMetadata) {
	for i := range rows {
		rowURL, rowErr := lifecycle.CanonicalRegistryURL(rows[i].Registry)
		for _, locked := range metadata {
			lockedURL, lockedErr := lifecycle.CanonicalRegistryURL(locked.URL)
			if rows[i].Source == locked.Source && rows[i].Ref == locked.Ref && rowErr == nil && lockedErr == nil && rowURL == lockedURL {
				rows[i].Cache = "locked: " + locked.Commit
				break
			}
		}
	}
}

func buildStatusRows(repoRoot string, resolved []resolver.ResolvedArtifact, cacheFreshness map[string]string, report *materialize.Report) []statusRow {
	blocked := make(map[materialize.BlockedResource]bool)
	if report != nil {
		for _, resource := range report.BlockedResources {
			blocked[resource] = true
		}
	}
	// A diagnostic without a blocked identity may arise later, during writing
	// or aggregate reconciliation. Attribute it only when exactly one resolved
	// row matches its name and (if provided) harness target. Ambiguous errors
	// remain visible in ERRORS, without accusing unrelated rows.
	fallback := make(map[int]bool)
	if report != nil {
		for _, d := range report.Diags {
			if !d.IsError() || d.Resource == "" {
				continue
			}
			known := false
			for _, identity := range report.BlockedResources {
				if identity.Name == d.Resource && (d.Target == "" || string(identity.Target) == d.Target) {
					known = true
					break
				}
			}
			if known {
				continue
			}
			candidate := -1
			for i, artifact := range resolved {
				if artifact.Name != d.Resource && artifact.InstalledName != d.Resource {
					continue
				}
				if d.Target != "" && !slices.Contains(statusHarnesses(artifact), hcc.Target(d.Target)) {
					continue
				}
				if candidate >= 0 {
					candidate = -1
					break
				}
				candidate = i
			}
			if candidate >= 0 {
				fallback[candidate] = true
			}
		}
	}

	// A resource that lost a shared native path to one of another kind is not
	// installed on that target, so the row must not list the target.
	var displacedTargets map[int][]hcc.Target
	for _, d := range resolver.SharedPathDisplacements(resolved) {
		if displacedTargets == nil {
			displacedTargets = make(map[int][]hcc.Target)
		}
		displacedTargets[d.DisplacedIndex] = append(displacedTargets[d.DisplacedIndex], d.Target)
	}

	rows := make([]statusRow, 0, len(resolved))

	for i, resolvedArtifact := range resolved {
		cacheKey := resolvedArtifact.CatalogKey
		if cacheKey == "" {
			cacheKey = cache.RegistryCachePath(resolvedArtifact.RegistryURL, resolvedArtifact.Ref)
		}

		target := resolvedArtifact.Path
		name := resolvedArtifact.Name
		if resolvedArtifact.IsMarketplace && resolvedArtifact.InstalledName != "" {
			name = resolvedArtifact.InstalledName
		}
		if fallback[i] || slices.ContainsFunc(statusHarnesses(resolvedArtifact), func(target hcc.Target) bool {
			return blocked[materialize.BlockedResource{Kind: resolvedArtifact.Kind, Name: name, Target: target, MachineScope: resolvedArtifact.Source.IsMachineScope()}]
		}) {
			target = "error: not materialized"
		}
		harnesses := resolvedArtifact.Harnesses
		if lost := displacedTargets[i]; len(lost) > 0 {
			harnesses = slices.DeleteFunc(slices.Clone(statusHarnesses(resolvedArtifact)), func(target hcc.Target) bool {
				return slices.Contains(lost, target)
			})
			if len(harnesses) == 0 && target == resolvedArtifact.Path {
				target = "not materialized: shared path"
			}
		}

		rows = append(rows, statusRow{
			Kind:     skill.KindLabel(resolvedArtifact.Kind),
			Name:     resolvedArtifact.Name,
			Harness:  harnessLabel(harnesses),
			Target:   target,
			Registry: resolvedArtifact.RegistryURL,
			Ref:      resolvedArtifact.Ref,
			Cache:    cacheFreshness[cacheKey],
			Source:   resolvedArtifact.Source,
			Via:      requirementVia(resolvedArtifact.Via, resolvedArtifact.RequiredBy),
		})
	}

	slices.SortFunc(rows, func(a, b statusRow) int {
		if kindCmp := cmp.Compare(a.Kind, b.Kind); kindCmp != 0 {
			return kindCmp
		}
		if nameCmp := cmp.Compare(a.Name, b.Name); nameCmp != 0 {
			return nameCmp
		}
		if registryCmp := cmp.Compare(a.Registry, b.Registry); registryCmp != 0 {
			return registryCmp
		}
		return cmp.Compare(a.Ref, b.Ref)
	})

	return rows
}

func buildPluginRevisionRows(repoRoot string, resolved []resolver.ResolvedArtifact, locks []pipeline.LockMetadata, report *materialize.Report) ([]pluginRevisionRow, error) {
	states, err := ownership.ReadPluginInstanceStates()
	if err != nil {
		return nil, err
	}
	repoRoot, err = ownership.CanonicalRoot(repoRoot)
	if err != nil {
		return nil, err
	}
	repoScope := "repo:" + ownership.RootKey(repoRoot)
	var rows []pluginRevisionRow
	for _, artifact := range resolved {
		if artifact.Kind != ir.KindPlugin {
			continue
		}
		plugin, _ := artifact.Resource.(*ir.Plugin)
		scope := repoScope
		if artifact.Source.IsMachineScope() {
			scope = "machine"
		}
		locked := "unlocked"
		for _, metadata := range locks {
			if metadata.Matches(artifact.Source, artifact.RegistryURL, artifact.Ref) {
				locked = metadata.Commit
				break
			}
		}
		for _, target := range statusHarnesses(artifact) {
			row := pluginRevisionRow{
				Plugin:    artifact.Name,
				Target:    string(target),
				Locked:    locked,
				Installed: "not installed",
				Blocker:   pluginBlockerForTarget(plugin, artifact.Name, target, report),
			}
			for _, state := range states {
				if state.Name != artifact.Name || state.Target != string(target) || state.Scope != scope {
					continue
				}
				row.Installed = state.SourceRevision
				if row.Installed == "" {
					row.Installed = "unknown"
				}
				break
			}
			rows = append(rows, row)
		}
	}
	slices.SortFunc(rows, func(a, b pluginRevisionRow) int {
		if cmp := strings.Compare(a.Plugin, b.Plugin); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.Target, b.Target)
	})
	return rows, nil
}

func pluginBlockerForTarget(plugin *ir.Plugin, name string, target hcc.Target, report *materialize.Report) string {
	if report == nil {
		return "-"
	}
	memberNames := map[string]bool{}
	if plugin != nil {
		for _, member := range plugin.Members {
			if member.Resource != nil {
				memberNames[name+"-"+member.Resource.Name()] = true
			}
		}
	}
	for _, diagnostic := range report.Diags {
		if !diagnostic.IsError() || diagnostic.Target != string(target) {
			continue
		}
		if diagnostic.Resource == "plugin/"+name || memberNames[diagnostic.Resource] {
			return diagnostic.Code
		}
	}
	return "-"
}

func statusHarnesses(artifact resolver.ResolvedArtifact) []hcc.Target {
	if artifact.Harnesses == nil {
		return []hcc.Target{hcc.TargetClaude}
	}
	return artifact.Harnesses
}

func buildOrphanedRows(report *materialize.Report) []orphanedSymlinkRow {
	if report == nil {
		return nil
	}

	rows := make([]orphanedSymlinkRow, 0)
	for _, tr := range report.TargetReports() {
		for _, removed := range tr.Removed {
			rows = append(rows, orphanedSymlinkRow{
				Name:   artifactName(removed),
				Target: filepath.Join(tr.OutDir, removed),
			})
		}
	}

	slices.SortFunc(rows, func(a, b orphanedSymlinkRow) int {
		return cmp.Compare(a.Name, b.Name)
	})

	return rows
}

func artifactName(path string) string {
	parts := strings.Split(filepath.ToSlash(path), "/")
	if len(parts) >= 3 && parts[0] == "skills" {
		return parts[1]
	}
	return filepath.Base(path)
}

func splitResolveErrors(errs []error) []collisionRow {
	collisions := make([]collisionRow, 0)
	softErrors := make([]error, 0)

	for _, err := range errs {
		// Checked before the generic warning branch: resolver.IsWarning also
		// reports true for an ambiguity, and the generic branch would then
		// render the whole message as the row name instead of the member name.
		if resolver.IsCollectionMemberAmbiguity(err) {
			// A path-less collection member provided by several configured
			// locations of one repository is reported, not fatal.
			collisions = append(collisions, collisionRow{
				Name:    collectionMemberAmbiguityName(err),
				Details: err.Error(),
			})
			continue
		}
		if resolver.IsSoftSelectedNotFound(err) || resolver.IsWarning(err) {
			// Non-required "selected but not found", incompatible organization
			// defaults, and other resolve warnings are displayed in the
			// NAME COLLISIONS section rather than ERRORS.
			softErrors = append(softErrors, err)
			continue
		}
		var nce *resolver.NameCollisionError
		if !errors.As(err, &nce) {
			// Other hard resolve errors are reported through result.Errors.
			continue
		}

		collisions = append(collisions, collisionRow{
			Name:    nce.Name,
			Details: err.Error(),
		})
	}

	slices.SortFunc(collisions, func(a, b collisionRow) int {
		return cmp.Compare(a.Name, b.Name)
	})

	// Merge soft errors into collision rows so they appear in the WARNINGS section.
	for _, err := range softErrors {
		collisions = append(collisions, collisionRow{
			Name:    selectedNotFoundName(err),
			Details: selectedNotFoundDetails(err),
		})
	}

	return collisions
}

// collectionMemberAmbiguityName returns the resource name to show in the
// WARNINGS table for an ambiguous path-less collection member.
func collectionMemberAmbiguityName(err error) string {
	var ambiguous *resolver.AmbiguousCollectionMemberWarning
	if errors.As(err, &ambiguous) {
		return ambiguous.Name
	}
	return err.Error()
}

func selectedNotFoundName(err error) string {
	var snf *resolver.SelectedNotFoundError
	if errors.As(err, &snf) {
		return snf.Name
	}
	return err.Error()
}

// selectedNotFoundDetails returns a detail string for a SelectedNotFoundError,
// including the collection provenance when available.
func selectedNotFoundDetails(err error) string {
	var snf *resolver.SelectedNotFoundError
	if !errors.As(err, &snf) {
		return err.Error()
	}
	if snf.Via != "" {
		return fmt.Sprintf("%s (referenced by %s)", snf.Error(), snf.Via)
	}
	return snf.Error()
}

func buildErrorRows(groups ...[]error) []errorRow {
	rows := make([]errorRow, 0)
	for _, group := range groups {
		for _, err := range group {
			if err == nil {
				continue
			}

			rows = append(rows, errorRow{Message: err.Error()})
		}
	}

	slices.SortFunc(rows, func(a, b errorRow) int {
		return cmp.Compare(a.Message, b.Message)
	})

	return rows
}

// statusWithoutLocalExclusions copies the already-loaded resolver input rather
// than loading configuration or acquiring catalogs again. V4 retains exclusions
// both as per-kind selectors (for cross-entry/collection filtering) and in its
// ordered stream (for the source's own selections); remove only those decisions.
func statusWithoutLocalExclusions(cfg *config.Config) (*config.Config, bool) {
	if cfg == nil {
		return nil, false
	}
	probe := *cfg
	probe.Registries = slices.Clone(cfg.Registries)
	changed := false
	for i := range probe.Registries {
		entry := &probe.Registries[i]
		if entry.Source != config.RepoPersonal {
			continue
		}
		changed = changed || entry.ExcludeAll
		entry.ExcludeAll = false
		for _, kind := range config.AllKinds {
			selector := entry.SelectorForKindPtr(kind)
			changed = changed || len(selector.Exclude) > 0 || selector.ExcludeAll
			selector.Exclude = nil
			selector.ExcludeAll = false
		}
		entry.V4Decisions = slices.DeleteFunc(slices.Clone(entry.V4Decisions), func(decision config.V4SelectionDecision) bool {
			if decision.Action == config.V4SelectionExclude {
				changed = true
				return true
			}
			return false
		})
	}
	return &probe, changed
}

func buildExcludedRows(withoutExcludes, withExcludes []resolver.ResolvedArtifact) []excludedRow {
	// A surviving same-named resource in another source or install scope does
	// not satisfy the excluded selection. Ignore the owning config layer within
	// one install scope: a higher-precedence include can satisfy the same source.
	type identity struct {
		resource, registry, path, ref string
		machineScope                  bool
	}
	key := func(artifact resolver.ResolvedArtifact) identity {
		return identity{
			resource:     resolver.ViaMapKey(artifact.Kind, artifact.Name),
			registry:     config.NormalizeGitURL(strings.TrimSpace(artifact.RegistryURL)),
			path:         config.NormalizeRegistryPath(artifact.RegistryPath),
			ref:          artifact.Ref,
			machineScope: artifact.Source.IsMachineScope(),
		}
	}
	included := make(map[identity]struct{}, len(withExcludes))
	for _, s := range withExcludes {
		included[key(s)] = struct{}{}
	}

	var rows []excludedRow
	for _, s := range withoutExcludes {
		if _, ok := included[key(s)]; !ok {
			rows = append(rows, excludedRow{
				Name:     s.Name,
				Registry: s.RegistryURL,
				Ref:      s.Ref,
			})
		}
	}

	slices.SortFunc(rows, func(a, b excludedRow) int {
		if cmp := strings.Compare(a.Name, b.Name); cmp != 0 {
			return cmp
		}
		if cmp := strings.Compare(a.Registry, b.Registry); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.Ref, b.Ref)
	})

	return rows
}

// harnessTargetRow describes one selected harness target: what it can do and
// where it writes.
//
// Partitioned targets use named root summaries so status never invents a
// primary root for a layout that has none.
type harnessTargetRow struct {
	Target       string
	Capabilities string
	RepoRoot     string
	MachineRoot  string
}

func sortedTargetNames(targets []hcc.Target) []string {
	names := make([]string, len(targets))
	for i, t := range targets {
		names[i] = string(t)
	}
	slices.Sort(names)
	return names
}

func displayTargetList(targets []string) string {
	if len(targets) == 0 {
		return "none configured"
	}
	display := make([]string, len(targets))
	for i, target := range targets {
		display[i] = targetDisplayName(target)
	}
	return strings.Join(display, ", ")
}

// buildHarnessTargetRows renders the effective harness list from the
// authoritative target registry. An unknown harness name is shown rather than
// hidden: status exists to explain misconfiguration.
func buildHarnessTargetRows(repoRoot string, harnesses []string) ([]harnessTargetRow, error) {
	if len(harnesses) == 0 {
		return nil, nil
	}
	legacyRoots := harness.MakeInstallRoots()
	seen := make(map[string]bool, len(harnesses))
	rows := make([]harnessTargetRow, 0, len(harnesses))
	for _, name := range harnesses {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		row := harnessTargetRow{Target: name, Capabilities: targetCapabilities(name), RepoRoot: "-", MachineRoot: "-"}
		if definition, ok := targetmeta.Lookup(name); ok {
			row.Target = targetDisplayName(name)
			if definition.PartitionedRoots || len(harness.NativeAggregateInstalls(hcc.Target(name))) > 0 {
				repoSummary, machineSummary, err := harnessRootSummaries(hcc.Target(name), repoRoot)
				if err != nil {
					return nil, err
				}
				row.RepoRoot = repoSummary
				row.MachineRoot = machineSummary
			} else if root, exists := legacyRoots[hcc.Target(name)]; exists {
				row.RepoRoot = root.For(false, repoRoot)
				row.MachineRoot = root.For(true, repoRoot)
			}
		}
		rows = append(rows, row)
	}
	slices.SortFunc(rows, func(a, b harnessTargetRow) int { return cmp.Compare(a.Target, b.Target) })
	return rows, nil
}

func harnessRootSummaries(target hcc.Target, repoRoot string) (string, string, error) {
	summaries := make([]string, 0, 2)
	for _, machine := range []bool{false, true} {
		destinations, err := harness.ResolveDestinations(target, machine, repoRoot)
		if err != nil {
			if !errors.Is(err, fsboundary.ErrUnsafePath) && !errors.Is(err, fsboundary.ErrUnsafeFile) {
				return "", "", err
			}
			summaries = append(summaries, fmt.Sprintf("unresolvable: %v", err))
		} else {
			summaries = append(summaries, destinationSummary(destinations))
		}
	}
	return summaries[0], summaries[1], nil
}

func destinationSummary(destinations []harness.Destination) string {
	if len(destinations) == 1 && destinations[0].ID == "default" {
		return destinations[0].Root
	}
	parts := make([]string, 0, len(destinations))
	for _, destination := range destinations {
		root := destination.Root
		if destination.AggregateFile != "" {
			root = filepath.Join(root, destination.AggregateFile)
		}
		parts = append(parts, destination.ID+"="+root)
	}
	return strings.Join(parts, ", ")
}

func harnessTargetRowsToCells(rows []harnessTargetRow) [][]string {
	cells := make([][]string, 0, len(rows))
	for _, row := range rows {
		cells = append(cells, []string{row.Target, row.Capabilities, row.RepoRoot, row.MachineRoot})
	}
	return cells
}

func writeStatusSections(out io.Writer, view statusView) error {
	diag := view.diag
	warnings := view.warnings
	statusRows := view.statusRows
	pluginRevisions := view.pluginRevisions
	locallyExcluded := view.locallyExcluded
	localRegistries := view.localRegistries
	orphaned := view.orphaned
	collisions := view.collisions
	requirements := view.requirements
	errorRows := slices.Clone(view.errorRows)
	dryRunReport := view.dryRunReport
	if dryRunReport != nil {
		for _, diagnostic := range dryRunReport.Diags {
			if diagnostic.IsError() {
				errorRows = append(errorRows, errorRow{Message: pipeline.PromoteDiagnostic(diagnostic).Error()})
			}
		}
		slices.SortFunc(errorRows, func(a, b errorRow) int { return cmp.Compare(a.Message, b.Message) })
	}
	targetHarnesses := view.targetHarnesses
	targetSource := view.targetSource
	harnessTargets := view.harnessTargets
	lockMetadata := view.lockMetadata
	marketplaceStatuses := view.marketplaceStatuses
	placePackages := view.placePackages

	if diag.Managed() {
		if _, err := fmt.Fprintln(out, "MANAGED INSTALLATION"); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(out, "true"); err != nil {
			return err
		}
		if _, err := fmt.Fprintf(out, "path: %s\n", diag.Path); err != nil {
			return err
		}
		if _, err := fmt.Fprintf(out, "validation: %s\n", diag.Validation); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(out); err != nil {
			return err
		}
	}

	targetRows := [][]string{{displayTargetList(targetHarnesses), targetSource.String()}}
	// Output selected by user and organization layers can use a different set
	// than the repository's; show both only when they differ.
	if view.machineTargetSource != config.SourceUnset && !slices.Equal(view.machineTargets, targetHarnesses) {
		targetRows = [][]string{
			{displayTargetList(targetHarnesses), targetSource.String() + " (repository selections)"},
			{displayTargetList(view.machineTargets), view.machineTargetSource.String() + " (user and organization selections)"},
		}
	}
	if err := writeStatusTable(out, "TARGET HARNESS SET", []string{"TARGET HARNESSES", "SOURCE"}, targetRows); err != nil {
		return err
	}
	if len(targetHarnesses) == 0 {
		if _, err := fmt.Fprintln(out, "  -> add harnesses to ~/.agents/config.yaml"); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(out); err != nil {
			return err
		}
	}

	if len(lockMetadata) > 0 {
		if err := writeStatusTable(out, "EXACT REGISTRY LOCKS", []string{"SOURCE", "REGISTRY", "REF", "COMMIT", "SNAPSHOT"}, lockMetadataRowsToCells(lockMetadata)); err != nil {
			return err
		}
	}

	if err := writeStatusTable(out, "SYNCED RESOURCES", []string{"KIND", "NAME", "HARNESS", "SOURCE", "VIA", "TARGET", "REGISTRY", "REF", "CACHE"}, statusRowsToCells(statusRows)); err != nil {
		return err
	}

	if len(placePackages) > 0 {
		if err := writeStatusTable(out, "ADAPTER RESOURCES",
			[]string{"ADAPTER", "RESOURCE", "INSTALLATION", "VERIFICATION", "DRIFT"},
			placeStatusRowsToCells(placePackages)); err != nil {
			return err
		}
	}
	if len(placePackages) > 0 && view.verbose {
		for _, row := range placePackages {
			evidence := config.PlacePackageEvidence{
				TargetID: row.TargetID, ApprovalStatus: row.ApprovalStatus, CanonicalRoot: row.CanonicalRoot,
				InstallationID: row.InstallationID, ProfileRevision: row.ProfileRevision,
				PackageRevision: row.PackageRevision, Placement: row.Placement, CheckName: row.CheckName,
				CheckScope: row.CheckScope, Verification: row.Verification, Verified: row.Verified,
				HostVersion: row.HostVersion, HostVersionStatus: row.HostVersionStatus,
				ManualSetup: row.ManualSetup, UnmetRequires: row.UnmetRequires, Drift: row.Drift,
				RuntimeEvidence: row.RuntimeEvidence,
			}
			for _, line := range config.FormatPlacePackageEvidence(evidence) {
				if _, err := fmt.Fprintf(out, "  %s/%s: %s\n", nameutil.FormatPlaceKindDisplay(row.Kind), row.Name, session.TerminalSafeLine(line)); err != nil {
					return err
				}
			}
		}
	}
	if len(placePackages) > 0 {
		if _, err := fmt.Fprintln(out); err != nil {
			return err
		}
	}

	if len(pluginRevisions) > 0 {
		if err := writeStatusTable(out, "PLUGIN REVISIONS", []string{"PLUGIN", "TARGET", "LOCKED REVISION", "INSTALLED REVISION", "BLOCKING DIAGNOSTIC"}, pluginRevisionRowsToCells(pluginRevisions)); err != nil {
			return err
		}
	}

	if len(marketplaceStatuses) > 0 {
		if err := writeStatusTable(out, "MARKETPLACE PINS", marketplaceStatusHeaders(), marketplaceStatusRowsToCells(marketplaceStatuses)); err != nil {
			return err
		}
	}

	if len(harnessTargets) > 0 {
		if err := writeStatusTable(out, "HARNESS TARGETS", []string{"TARGET", "CAPABILITIES", "REPO ROOT", "MACHINE ROOT"}, harnessTargetRowsToCells(harnessTargets)); err != nil {
			return err
		}
	}

	if len(locallyExcluded) > 0 {
		if err := writeStatusTable(out, "LOCALLY EXCLUDED", []string{"NAME", "REGISTRY", "REF"}, excludedRowsToCells(locallyExcluded)); err != nil {
			return err
		}
	}

	if len(localRegistries) > 0 {
		if err := writeStatusTable(out, "LOCAL REGISTRIES", []string{"URL", "REF", "PATH"}, localRegistryRowsToCells(localRegistries)); err != nil {
			return err
		}
	}

	if len(orphaned) > 0 {
		if err := writeStatusTable(out, "ORPHANED FILES", []string{"NAME", "TARGET"}, orphanedRowsToCells(orphaned)); err != nil {
			return err
		}
	}

	if len(collisions) > 0 {
		if err := writeStatusTable(out, "NAME COLLISIONS", []string{"NAME", "DETAILS"}, collisionRowsToCells(collisions)); err != nil {
			return err
		}
	}

	if len(requirements) > 0 {
		if err := writeStatusTable(out, "UNMET REQUIREMENTS", []string{"RESOURCE", "REQUIRES", "REASON", "FIX"}, requirementRowsToCells(requirements)); err != nil {
			return err
		}
	}

	if len(warnings) > 0 {
		if err := writeStatusWarnings(out, warnings); err != nil {
			return err
		}
	}

	// DRIFT section
	if _, err := fmt.Fprintln(out, "DRIFT"); err != nil {
		return err
	}
	adapterDrift := 0
	for _, row := range placePackages {
		adapterDrift += len(row.Drift)
	}
	adapterDriftPart := ""
	if adapterDrift > 0 {
		adapterDriftPart = fmt.Sprintf("%d adapter file(s) drifted", adapterDrift)
	}
	if dryRunReport == nil {
		unknown := "Unknown (exact registry view incomplete)"
		if view.cacheUnknown {
			unknown = "Unknown (Marketplace cache evidence missing; run 'agent-marketplace sync')"
		}
		if adapterDriftPart != "" {
			unknown += "; " + adapterDriftPart
		}
		if _, err := fmt.Fprintln(out, unknown); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(out); err != nil {
			return err
		}
	} else {
		if dryRunReport.InSync() && adapterDrift == 0 {
			if _, err := fmt.Fprintln(out, "In sync"); err != nil {
				return err
			}
		} else {
			parts := []string{}
			if dryRunReport.TotalWritten() > 0 {
				parts = append(parts, fmt.Sprintf("%d file(s) to write", dryRunReport.TotalWritten()))
			}
			if dryRunReport.TotalRemoved() > 0 {
				parts = append(parts, fmt.Sprintf("%d file(s) to remove", dryRunReport.TotalRemoved()))
			}
			if adapterDriftPart != "" {
				parts = append(parts, adapterDriftPart)
			}
			if _, err := fmt.Fprintln(out, strings.Join(parts, ", ")); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintln(out); err != nil {
			return err
		}
	}

	if len(errorRows) > 0 {
		if err := writeStatusTable(out, "ERRORS", []string{"ERROR"}, errorRowsToCells(errorRows)); err != nil {
			return err
		}
	}

	return nil
}

// writeStatusPlaceJSON prints the full adapter resource evidence behind
// `status --json` so automation can read what --verbose prints as text.
func writeStatusPlaceJSON(out io.Writer, rows []pipeline.PlaceStatusRow) error {
	type adapterResource struct {
		Adapter           string   `json:"adapter"`
		Kind              string   `json:"kind"`
		Name              string   `json:"name"`
		ApprovalStatus    string   `json:"approval_status"`
		CanonicalRoot     string   `json:"canonical_root"`
		InstallationID    string   `json:"installation_id"`
		ProfileRevision   string   `json:"adapter_revision"`
		PackageRevision   string   `json:"resource_revision"`
		Placement         string   `json:"placement"`
		CheckName         string   `json:"check_name,omitempty"`
		CheckScope        string   `json:"check_scope,omitempty"`
		Verification      string   `json:"verification"`
		Verified          bool     `json:"verified"`
		HostVersion       string   `json:"host_version,omitempty"`
		HostVersionStatus string   `json:"host_version_status,omitempty"`
		ManualSetup       []string `json:"manual_setup,omitempty"`
		UnmetRequires     []string `json:"unmet_requires,omitempty"`
		Drift             []string `json:"drift"`
		RuntimeEvidence   string   `json:"runtime_evidence"`
	}
	resources := make([]adapterResource, 0, len(rows))
	for _, row := range rows {
		drift := row.Drift
		if drift == nil {
			drift = []string{}
		}
		resources = append(resources, adapterResource{
			Adapter: row.TargetID, Kind: row.Kind, Name: row.Name,
			ApprovalStatus: row.ApprovalStatus, CanonicalRoot: row.CanonicalRoot,
			InstallationID: row.InstallationID, ProfileRevision: row.ProfileRevision,
			PackageRevision: row.PackageRevision, Placement: row.Placement,
			CheckName: row.CheckName, CheckScope: row.CheckScope,
			Verification: row.Verification, Verified: row.Verified,
			HostVersion: row.HostVersion, HostVersionStatus: row.HostVersionStatus,
			ManualSetup: row.ManualSetup, UnmetRequires: row.UnmetRequires,
			Drift: drift, RuntimeEvidence: row.RuntimeEvidence,
		})
	}
	payload, err := json.MarshalIndent(struct {
		AdapterResources []adapterResource `json:"adapter_resources"`
	}{AdapterResources: resources}, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, string(payload))
	return err
}

func placeStatusRowsToCells(rows []pipeline.PlaceStatusRow) [][]string {
	cells := make([][]string, 0, len(rows))
	for _, row := range rows {
		verification := row.Verification
		if row.HostVersion != "" || row.HostVersionStatus != "" {
			details := row.HostVersion
			if details != "" && row.HostVersionStatus != "" {
				details += ", "
			}
			details += row.HostVersionStatus
			verification += " (" + details + ")"
		}
		drift := "in-sync"
		if len(row.Drift) > 0 {
			drift = strings.Join(row.Drift, ", ")
		}
		cells = append(cells, []string{
			row.TargetID, nameutil.FormatPlaceKindDisplay(row.Kind) + "/" + row.Name, row.InstallationID, verification, drift,
		})
	}
	return cells
}

func writeStatusWarnings(out io.Writer, warnings []error) error {
	type dedupKeyer interface{ DedupKey() string }
	seen := make(map[string]struct{})

	if _, err := fmt.Fprintln(out, "WARNINGS"); err != nil {
		return err
	}
	for _, w := range warnings {
		key := w.Error()
		var dk dedupKeyer
		if errors.As(w, &dk) {
			key = dk.DedupKey()
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}

		if _, err := fmt.Fprintf(out, "warning: %s\n", terminalSafeText(w.Error())); err != nil {
			return err
		}
		var r resolver.Remediable
		if errors.As(w, &r) {
			if _, err := fmt.Fprintf(out, "  -> %s\n", terminalSafeText(r.Remediation())); err != nil {
				return err
			}
		}
	}
	_, err := fmt.Fprintln(out)
	return err
}

func writeStatusTable(out io.Writer, title string, header []string, rows [][]string) error {
	if _, err := fmt.Fprintln(out, title); err != nil {
		return err
	}

	writer := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	if _, err := fmt.Fprintln(writer, strings.Join(header, "\t")); err != nil {
		return err
	}

	for _, row := range rows {
		cells := make([]string, len(row))
		for i, cell := range row {
			cells[i] = terminalSafeText(cell)
		}
		if _, err := fmt.Fprintln(writer, strings.Join(cells, "\t")); err != nil {
			return err
		}
	}

	if err := writer.Flush(); err != nil {
		return err
	}

	_, err := fmt.Fprintln(out)
	return err
}

func lockMetadataRowsToCells(rows []pipeline.LockMetadata) [][]string {
	cells := make([][]string, 0, len(rows))
	for _, row := range rows {
		snapshot := "missing"
		if row.SnapshotAvailable {
			snapshot = "available"
		}
		cells = append(cells, []string{row.Source.String(), row.URL, row.Ref, row.Commit, snapshot})
	}
	return cells
}

func statusRowsToCells(rows []statusRow) [][]string {
	cells := make([][]string, 0, len(rows))
	for _, row := range rows {
		via := row.Via
		if via == "" {
			via = "-"
		}
		cells = append(cells, []string{row.Kind, row.Name, row.Harness, row.Source.String(), via, row.Target, row.Registry, row.Ref, row.Cache})
	}

	return cells
}

func pluginRevisionRowsToCells(rows []pluginRevisionRow) [][]string {
	cells := make([][]string, 0, len(rows))
	for _, row := range rows {
		cells = append(cells, []string{row.Plugin, row.Target, row.Locked, row.Installed, row.Blocker})
	}
	return cells
}

func harnessLabel(targets []hcc.Target) string {
	if targets == nil {
		return string(hcc.TargetClaude)
	}
	if len(targets) == 0 {
		return "-"
	}
	labels := make([]string, 0, len(targets))
	for _, target := range targets {
		labels = append(labels, targetDisplayName(string(target)))
	}
	slices.Sort(labels)
	return strings.Join(labels, ",")
}

func targetDisplayName(name string) string {
	if name != string(targetmeta.TargetCodex) {
		return name
	}
	definition, ok := targetmeta.Lookup(name)
	if !ok {
		return name
	}
	return definition.Label
}

func orphanedRowsToCells(rows []orphanedSymlinkRow) [][]string {
	cells := make([][]string, 0, len(rows))
	for _, row := range rows {
		cells = append(cells, []string{row.Name, row.Target})
	}

	return cells
}

func collisionRowsToCells(rows []collisionRow) [][]string {
	cells := make([][]string, 0, len(rows))
	for _, row := range rows {
		cells = append(cells, []string{row.Name, row.Details})
	}

	return cells
}

func requirementRowsToCells(rows []requirementRow) [][]string {
	cells := make([][]string, 0, len(rows))
	for _, row := range rows {
		cells = append(cells, []string{row.Resource, row.Requirement, row.Reason, row.Remediation})
	}
	return cells
}

func errorRowsToCells(rows []errorRow) [][]string {
	cells := make([][]string, 0, len(rows))
	for _, row := range rows {
		cells = append(cells, []string{row.Message})
	}

	return cells
}

func excludedRowsToCells(rows []excludedRow) [][]string {
	cells := make([][]string, 0, len(rows))
	for _, row := range rows {
		cells = append(cells, []string{row.Name, row.Registry, row.Ref})
	}

	return cells
}

func localRegistryRowsToCells(rows []localRegistryRow) [][]string {
	cells := make([][]string, 0, len(rows))
	for _, row := range rows {
		path := row.Path
		if path == "" {
			path = "-"
		}
		cells = append(cells, []string{row.URL, row.Ref, path})
	}

	return cells
}
