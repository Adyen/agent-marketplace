package pipeline

import (
	"context"
	"errors"
	"fmt"

	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/internal/materialize"
	"github.com/Adyen/agent-marketplace/internal/resolver"
)

type DependencyLockView struct {
	CatalogOption  catalog.LoadOption
	ExactLockLease func(context.Context) (func(), error)
	LockMetadata   []LockMetadata
	Warnings       []error
}

type DependencyReconciler func(context.Context, string, string, bool, []StagedConfigEdit) (DependencyLockView, error)

type DependencyCommittedSyncError struct{ Err error }

func (e *DependencyCommittedSyncError) Error() string {
	return "dependency-committed sync failure: " + e.Err.Error()
}
func (e *DependencyCommittedSyncError) Unwrap() error { return e.Err }

// silentReconcile runs the dependency reconciler and validates the prepared
// exact locks without resolving materialization or publishing anything. It is
// the preview counterpart of silentSyncCollect: staged config edits are
// collected, the reconciler prepares candidate locks in memory, and the exact
// lock lease is acquired once to prove the prepared candidates still match
// the on-disk generations the preview reported against.
func silentReconcile(ctx context.Context, ws Workspace, opts ...silentSyncOpt) error {
	var o silentSyncOptions
	for _, opt := range opts {
		opt(&o)
	}
	if err := ws.validate(); err != nil {
		return err
	}
	if o.DependencyReconciler == nil {
		return nil
	}
	if o.ConfigStaging != nil {
		var err error
		o.StagedConfigEdits, err = o.ConfigStaging.Edits()
		if err != nil {
			return fmt.Errorf("collect staged config edits: %w", err)
		}
	}
	localDir := ""
	if ws.LocalConfigDir() != ws.RepoRoot() {
		localDir = ws.LocalConfigDir()
	}
	view, err := o.DependencyReconciler(ctx, ws.RepoRoot(), localDir, o.IgnoreBlockedRegistries, o.StagedConfigEdits)
	if err != nil {
		return fmt.Errorf("reconcile dependency locks: %w", err)
	}
	if view.ExactLockLease != nil {
		release, leaseErr := view.ExactLockLease(ctx)
		if leaseErr != nil {
			return fmt.Errorf("validate prepared dependency locks: %w", leaseErr)
		}
		if release != nil {
			release()
		}
	}
	return nil
}

func silentSync(ctx context.Context, ws Workspace, opts ...silentSyncOpt) error {
	_, err := silentSyncCollect(ctx, ws, opts...)
	return err
}

func silentSyncCollect(ctx context.Context, ws Workspace, opts ...silentSyncOpt) (SyncResult, error) {
	var o silentSyncOptions
	for _, opt := range opts {
		opt(&o)
	}
	var dependencyWarnings []error
	// A zero Workspace must fail before staged edits are collected or the
	// dependency reconciler runs: both would otherwise operate on the ambient
	// working directory ahead of the ErrInvalidWorkspace Sync already returns.
	if err := ws.validate(); err != nil {
		return SyncResult{}, err
	}
	if o.DependencyReconciler != nil {
		if o.ConfigStaging != nil {
			var err error
			o.StagedConfigEdits, err = o.ConfigStaging.Edits()
			if err != nil {
				return SyncResult{}, fmt.Errorf("collect staged config edits: %w", err)
			}
		}
		// The reconciler keeps the pre-Workspace contract: an empty local dir
		// means "no nested local root", so only a genuinely nested root is
		// passed through.
		localDir := ""
		if ws.LocalConfigDir() != ws.RepoRoot() {
			localDir = ws.LocalConfigDir()
		}
		view, err := o.DependencyReconciler(ctx, ws.RepoRoot(), localDir, o.IgnoreBlockedRegistries, o.StagedConfigEdits)
		if err != nil {
			return SyncResult{}, fmt.Errorf("reconcile dependency locks: %w", err)
		}
		if view.CatalogOption != nil {
			o.CatalogOption = append(o.CatalogOption, view.CatalogOption)
		}
		o.ExactLockLease = view.ExactLockLease
		o.LockMetadata = view.LockMetadata
		dependencyWarnings = view.Warnings
		o.DependencyCommitted = true
	}
	resolveOpts := ResolveOptions{
		Workspace: ws, IgnoreBlockedRegistries: o.IgnoreBlockedRegistries, CatalogMode: o.CatalogMode,
		CatalogOption: o.CatalogOption, ExactLockLease: o.ExactLockLease, LockMetadata: o.LockMetadata,
		MarketplaceMode: o.MarketplaceMode, EnablePlaceSync: true,
		marketplaceInstall:           o.marketplaceInstall,
		marketplaceInstallSource:     o.marketplaceInstallSource,
		verifiedMarketplaceRevisions: o.verifiedMarketplaceRevisions,
		marketplacePinsToSkip:        o.marketplacePinsToSkip,
		retainedMarketplacePins:      o.retainedMarketplacePins,
	}
	syncResult := Sync(ctx, resolveOpts)
	if o.resolved != nil {
		*o.resolved = syncResult.Resolved
	}
	if o.result != nil {
		*o.result = syncResult.ResolveResult
	}
	err := errors.Join(syncResult.Errors...)
	if err != nil && o.DependencyCommitted {
		err = &DependencyCommittedSyncError{Err: err}
	}
	syncResult.Warnings = append(dependencyWarnings, syncResult.Warnings...)
	return syncResult, err
}

type silentSyncOptions struct {
	IgnoreBlockedRegistries      bool
	CatalogMode                  catalog.LoadMode
	CatalogOption                []catalog.LoadOption
	ExactLockLease               func(context.Context) (func(), error)
	LockMetadata                 []LockMetadata
	DependencyReconciler         DependencyReconciler
	StagedConfigEdits            []StagedConfigEdit
	ConfigStaging                *configStagingManager
	DependencyCommitted          bool
	MarketplaceMode              *resolver.MarketplaceResolveMode
	marketplaceInstall           *marketplace.PreparedInstall
	marketplaceInstallSource     config.Source
	verifiedMarketplaceRevisions *marketplace.VerifiedRevisions
	marketplacePinsToSkip        map[marketplacePinIdentity]bool
	retainedMarketplacePins      []materialize.RetainedMarketplacePin
	resolved                     *[]resolver.ResolvedArtifact
	result                       *ResolveResult
}

type silentSyncOpt func(*silentSyncOptions)

// withResolvedCapture stores the sync's final resolution in dst.
func withResolvedCapture(dst *[]resolver.ResolvedArtifact) silentSyncOpt {
	return func(o *silentSyncOptions) { o.resolved = dst }
}

func withSyncResultCapture(dst *ResolveResult) silentSyncOpt {
	return func(o *silentSyncOptions) { o.result = dst }
}

func withMarketplaceInstall(plan *marketplace.PreparedInstall, source config.Source) silentSyncOpt {
	return func(o *silentSyncOptions) {
		o.marketplaceInstall = plan
		o.marketplaceInstallSource = source
	}
}

func withVerifiedMarketplaceRevisions(revisions *marketplace.VerifiedRevisions) silentSyncOpt {
	return func(o *silentSyncOptions) { o.verifiedMarketplaceRevisions = revisions }
}

func withMarketplacePinsSkipped(pins map[marketplacePinIdentity]bool) silentSyncOpt {
	return func(o *silentSyncOptions) { o.marketplacePinsToSkip = pins }
}

func withRetainedMarketplacePins(pins []materialize.RetainedMarketplacePin) silentSyncOpt {
	return func(o *silentSyncOptions) { o.retainedMarketplacePins = pins }
}

func withDependencyReconciler(reconciler DependencyReconciler) silentSyncOpt {
	return func(o *silentSyncOptions) { o.DependencyReconciler = reconciler }
}

func withConfigStaging(staging *configStagingManager) silentSyncOpt {
	return func(o *silentSyncOptions) { o.ConfigStaging = staging }
}

func withCatalogMode(mode catalog.LoadMode) silentSyncOpt {
	return func(o *silentSyncOptions) { o.CatalogMode = mode }
}

func withCatalogOptions(opts []catalog.LoadOption) silentSyncOpt {
	return func(o *silentSyncOptions) { o.CatalogOption = opts }
}

func withMarketplaceMode(mode resolver.MarketplaceResolveMode) silentSyncOpt {
	return func(o *silentSyncOptions) { o.MarketplaceMode = &mode }
}

// WithIgnoreBlockedRegistries causes the sync to treat registry-allowlist
// violations as non-fatal. Used during remove so a previously-allowed
// registry can be de-synced after the policy is tightened.
func WithIgnoreBlockedRegistries() silentSyncOpt {
	return func(o *silentSyncOptions) { o.IgnoreBlockedRegistries = true }
}
