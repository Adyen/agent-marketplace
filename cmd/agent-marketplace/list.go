package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/lifecycle"
	"github.com/Adyen/agent-marketplace/internal/materialize"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	"github.com/Adyen/agent-marketplace/internal/skill"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
)

type listRow struct {
	Registry string
	Kind     string
	Name     string
	Tags     string
	Status   string
	Relation string
}

type loadedCatalog = catalog.LoadedCatalog

func newListCmd() *cobra.Command {
	var kindFilter string
	var fromURL string
	var fromRef string
	var fromPath string

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List resources available from configured registries",
		Args: func(cmd *cobra.Command, args []string) error {
			fromURL = strings.TrimSpace(fromURL)
			fromRef = strings.TrimSpace(fromRef)
			fromPath = strings.TrimSpace(fromPath)
			if len(args) > 0 {
				return fmt.Errorf("list does not accept positional arguments")
			}
			if fromRef != "" && fromURL == "" {
				return fmt.Errorf("--ref requires --from")
			}
			if fromPath != "" && fromURL == "" {
				return fmt.Errorf("--path requires --from")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			errOut := cmd.ErrOrStderr()
			if fromURL != "" {
				return runListFrom(cmd.Context(), cmd.OutOrStdout(), errOut, fromURL, fromRef, fromPath, kindFilter)
			}
			return runList(cmd.Context(), cmd.OutOrStdout(), errOut, kindFilter)
		},
	}

	cmd.Flags().StringVar(&kindFilter, "kind", "", "Filter resources by kind: skill, command, subagent, hook, mcp, collection, or plugin")
	cmd.Flags().StringVar(&fromURL, "from", "", "List resources from an ad-hoc registry URL (git URL or GitLab/GitHub web URL)")
	cmd.Flags().StringVar(&fromRef, "ref", "", "Git ref (branch/tag/sha) for --from registry; requires --from")
	cmd.Flags().StringVar(&fromPath, "path", "", "Subdirectory within the --from registry; requires --from")

	return cmd
}

var runListMaterialize = materialize.Run

func runList(ctx context.Context, out io.Writer, errOut io.Writer, kindFilter string) error {
	kind, hasKind, err := parseOptionalKind(kindFilter)
	if err != nil {
		return err
	}
	if err := lifecycle.PrepareDependencyTransactions(ctx, true); err != nil {
		return err
	}

	repoRoot := config.FindRepoRoot()
	ws, err := pipeline.NewWorkspace(repoRoot, config.FindLocalConfigDir())
	if err != nil {
		return err
	}
	result, releaseExactLease := pipeline.ResolveWithExactLockLease(ctx, pipeline.ResolveOptions{
		Workspace:                     ws,
		CatalogMode:                   catalog.LoadModeInspect,
		ReadOnlyExactLocks:            true,
		MarketplaceArtifactsFromCache: true,
		EnablePlaceSync:               true,
	})
	defer releaseExactLease()

	if len(result.TargetHarnesses) == 0 {
		if _, err := fmt.Fprintf(errOut, "No target harness set configured; add `harnesses` to your project or user config.\n"); err != nil {
			return err
		}
	}

	for _, w := range result.Warnings {
		if _, werr := fmt.Fprintf(errOut, "warning: %s\n", terminalSafeText(fmt.Sprint(w))); werr != nil {
			return werr
		}
		var r resolver.Remediable
		if errors.As(w, &r) {
			if _, werr := fmt.Fprintf(errOut, "  -> %s\n", terminalSafeText(r.Remediation())); werr != nil {
				return werr
			}
		}
	}

	for _, err := range result.ResolveErrors {
		if resolver.IsWarning(err) || resolver.IsSoftSelectedNotFound(err) || resolver.IsSoftSelectedMalformed(err) {
			if _, werr := fmt.Fprintf(errOut, "warning: %s\n", terminalSafeText(err.Error())); werr != nil {
				return werr
			}
			if r := warningRemediation(err); r != nil {
				if _, werr := fmt.Fprintf(errOut, "  → %s\n", terminalSafeText(r.Remediation())); werr != nil {
					return werr
				}
			}
		}
	}
	for _, err := range result.CatalogErrors {
		if catalog.IsOverlapWarning(err) {
			if _, werr := fmt.Fprintf(errOut, "warning: %s\n", terminalSafeText(err.Error())); werr != nil {
				return werr
			}
		}
	}

	marketplaceCacheUnknown := pipeline.HasUnresolvedMarketplaceCacheEvidence(result.ResolveErrors)
	if result.LoadedCfg == nil && len(result.Errors) > 0 {
		return errors.Join(result.Errors...)
	}

	rows := buildListRows(result.LoadedCfg, result.CatalogLoad.Catalogs, result.DisplayArtifacts())
	adapterResources, err := result.ListAdapterResources(ctx)
	if err != nil {
		return err
	}
	for _, resource := range adapterResources {
		status := "available"
		if resource.Selected {
			status = "enabled"
		}
		rows = append(rows, listRow{
			Kind: nameutil.FormatPlaceKindDisplay(resource.Kind), Name: resource.Name,
			Registry: resource.Source, Status: status,
		})
	}
	if hasKind {
		rows = filterListRowsByKind(rows, skill.KindLabel(kind))
	}
	if err := writeListTable(out, rows, "VIA"); err != nil {
		return err
	}

	// Use the resolved scope policy for dry-run drift detection.
	modes, err := config.ResolveMaterializationModes(result.GlobalCfg, result.RepoCfg, result.LocalCfg)
	if err != nil {
		return err
	}
	var dryRunReport *materialize.Report
	var dryRunErr error
	if !marketplaceCacheUnknown {
		deliverable, deliveryPending := pipeline.DeliverableArtifacts(result.Resolved, result.PluginPlan)
		for _, w := range deliveryPending {
			if _, werr := fmt.Fprintf(errOut, "warning: %s\n", terminalSafeText(fmt.Sprint(w))); werr != nil {
				return werr
			}
		}
		dryRunReport, dryRunErr = runListMaterialize(ctx, ws.MaterializeRoot(), deliverable, materialize.WithDryRun(), materialize.WithMaterializationModes(modes), materialize.WithImpliedPreview(result.ImpliedPreview))
	}
	if dryRunErr != nil {
		// A failed drift probe must not hide the listing itself, but file mode
		// returns manifest and containment problems as hard errors that would
		// otherwise vanish here.
		slog.Warn("list drift check failed", "error", dryRunErr)
		if _, err := fmt.Fprintf(errOut, "warning: could not check sync state: %s\n", terminalSafeText(dryRunErr.Error())); err != nil {
			return err
		}
	}
	if marketplaceCacheUnknown {
		if _, err := fmt.Fprintln(out, "Sync state unknown: Marketplace cache evidence missing — run 'agent-marketplace sync'"); err != nil {
			return err
		}
	} else if dryRunReport != nil && !dryRunReport.InSync() {
		pending := dryRunReport.TotalWritten() + dryRunReport.TotalRemoved()
		if _, err := fmt.Fprintf(out, "%d resources out of sync — run 'agent-marketplace sync'\n", pending); err != nil {
			return err
		}
	}
	if len(result.Errors) > 0 {
		return errors.Join(result.Errors...)
	}

	return nil
}

// runListFrom lists resources available at an ad-hoc registry URL without
// writing to any config. This is a browse-before-you-install feature.
func runListFrom(ctx context.Context, out io.Writer, errOut io.Writer, fromURL, fromRef, fromPath, kindFilter string) error {
	if err := lifecycle.PrepareDependencyTransactions(ctx, true); err != nil {
		return err
	}
	kind, hasKind, err := parseOptionalKind(kindFilter)
	if err != nil {
		return err
	}
	ws, err := pipeline.DiscoverWorkspace()
	if err != nil {
		return err
	}
	preview, previewErr := pipeline.PreviewSource(ctx, ws, fromURL, fromRef, fromPath)
	for _, warning := range preview.Warnings {
		fmt.Fprintf(errOut, "warning: %s\n", terminalSafeText(fmt.Sprint(warning))) //nolint:errcheck // best-effort warning on stderr
	}
	if previewErr != nil {
		return previewErr
	}

	displayName := registryDisplayName(preview.URL)

	rows := make([]listRow, 0)
	for _, catalogForEntry := range preview.Catalogs {
		for _, discovered := range catalogForEntry.Entries {
			if hasKind && discovered.Kind != kind {
				continue
			}
			rows = append(rows, listRow{
				Registry: displayName,
				Kind:     skill.KindLabel(discovered.Kind),
				Name:     discovered.Name,
				Tags:     strings.Join(discovered.Tags, ","),
				Status:   "available",
				Relation: requirementDeclarations(discovered),
			})
		}
		for _, malformed := range catalogForEntry.Malformed {
			rows = append(rows, listRow{
				Registry: displayName,
				Kind:     skill.MalformedKindLabel(malformed),
				Name:     malformed.DirName,
				Tags:     "",
				Status:   fmt.Sprintf("malformed: %v", malformed.Error),
			})
		}
	}

	if hasKind {
		rows = filterListRowsByKind(rows, skill.KindLabel(kind))
	}
	if len(rows) == 0 {
		if hasKind {
			_, err := fmt.Fprintf(out, "No %ss found at %s\n", skill.KindLabel(kind), fromURL)
			return err
		}
		_, err := fmt.Fprintf(out, "No resources found at %s\n", fromURL)
		return err
	}

	return writeListTable(out, rows, "REQUIRES")
}

func requirementDeclarations(entry catalog.Entry) string {
	requirements := catalog.RequirementsFromResource(entry.Resource)
	labels := make([]string, 0, len(requirements))
	for _, req := range requirements {
		labels = append(labels, fmt.Sprintf("%s:%s", skill.KindLabel(req.Kind), req.Name))
	}
	return strings.Join(labels, ", ")
}

func buildListRows(cfg *config.Config, catalogs map[string]loadedCatalog, resolved []resolver.ResolvedArtifact) []listRow {
	catalogEntries := make(map[string][]catalog.Entry, len(catalogs))
	for key, loaded := range catalogs {
		catalogEntries[key] = loaded.Entries
	}

	rows := make([]listRow, 0)
	for _, artifact := range resolver.ResolveCatalogView(cfg, catalogEntries, resolved) {
		status := "available"
		if artifact.Required {
			status = "required (org)"
		} else if artifact.Selected {
			status = "enabled"
		}
		if p := artifact.Plugin; p != nil && p.Refusal != nil {
			status = p.Refusal.Code
		}
		rows = append(rows, listRow{
			Registry: registryDisplayName(artifact.RegistryURL),
			Kind:     skill.KindLabel(artifact.Kind),
			Name:     artifact.Name,
			Tags:     strings.Join(artifact.Tags, ","),
			Status:   status,
			Relation: requirementVia(artifact.Via, artifact.RequiredBy),
		})
	}

	emittedMalformed := make(map[string]struct{}, len(cfg.Registries))
	for _, entry := range cfg.Registries {
		identity := config.NormalizeGitURL(entry.URL) + "\x00" + strings.TrimSpace(entry.Ref) + "\x00" + config.NormalizeRegistryPath(entry.Path)
		if entry.IsLocal() {
			identity = entry.CatalogKey
		}
		if _, emitted := emittedMalformed[identity]; emitted {
			continue
		}
		emittedMalformed[identity] = struct{}{}
		for _, malformed := range catalogs[entry.CatalogKey].Malformed {
			rows = append(rows, listRow{
				Registry: registryDisplayName(entry.URL),
				Kind:     skill.MalformedKindLabel(malformed),
				Name:     malformed.DirName,
				Tags:     "",
				Status:   fmt.Sprintf("malformed: %v", malformed.Error),
			})
		}
	}

	slices.SortFunc(rows, func(a, b listRow) int {
		if a.Registry != b.Registry {
			return strings.Compare(a.Registry, b.Registry)
		}
		if a.Kind != b.Kind {
			return strings.Compare(a.Kind, b.Kind)
		}
		if a.Name != b.Name {
			return strings.Compare(a.Name, b.Name)
		}
		if a.Tags != b.Tags {
			return strings.Compare(a.Tags, b.Tags)
		}
		return strings.Compare(a.Status, b.Status)
	})

	return rows
}

func writeListTable(out io.Writer, rows []listRow, relationHeader string) error {
	writer := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	if _, err := fmt.Fprintf(writer, "REGISTRY\tKIND\tNAME\tTAGS (metadata)\tSTATUS\t%s\n", relationHeader); err != nil {
		return err
	}

	for _, row := range rows {
		if _, err := fmt.Fprintf(writer, "%s\t%s\t%s\t%s\t%s\t%s\n", terminalSafeText(row.Registry), terminalSafeText(row.Kind), terminalSafeText(row.Name), terminalSafeText(row.Tags), terminalSafeText(row.Status), terminalSafeText(row.Relation)); err != nil {
			return err
		}
	}

	return writer.Flush()
}

func parseOptionalKind(value string) (ir.ResourceKind, bool, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false, nil
	}
	kind, ok := skill.ParseKind(value)
	if !ok {
		return 0, false, fmt.Errorf("unknown kind %q: must be one of skill, command, subagent, hook, mcp, collection, plugin", value)
	}
	return kind, true, nil
}

// filterListRowsByKind keeps the rows of kind, plus unclassified malformed
// entries such as registry-level audit diagnostics, which no kind filter can
// rule out.
func filterListRowsByKind(rows []listRow, kind string) []listRow {
	unknown := skill.MalformedKindLabel(skill.MalformedSkill{})
	filtered := rows[:0]
	for _, row := range rows {
		if row.Kind == kind || row.Kind == unknown {
			filtered = append(filtered, row)
		}
	}
	return filtered
}

func registryDisplayName(url string) string {
	trimmed := strings.TrimSuffix(strings.TrimRight(url, "/"), ".git")
	lastSeparator := strings.LastIndexAny(trimmed, "/:")
	if lastSeparator == -1 {
		return trimmed
	}

	return trimmed[lastSeparator+1:]
}
