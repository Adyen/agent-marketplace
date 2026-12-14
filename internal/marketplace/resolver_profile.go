package marketplace

import (
	"context"
	"fmt"
	"strings"

	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/target"

	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/urlutil"
)

// PrepareTargetProfileLock acquires one explicitly pinned target-profile
// revision and returns its enriched Marketplace entry and virtual lock record.
func (r *Resolver) PrepareTargetProfileLock(
	ctx context.Context,
	entry config.MarketplaceEntry,
	locator MarketplaceLocator,
	budget *PreparationBudget,
) (config.MarketplaceEntry, lockfile.MarketplaceResourceLock, error) {
	fail := func(err error) (config.MarketplaceEntry, lockfile.MarketplaceResourceLock, error) {
		return config.MarketplaceEntry{}, lockfile.MarketplaceResourceLock{}, err
	}
	if locator.Kind != nameutil.TargetProfileKind {
		return fail(fmt.Errorf("target-profile locator kind %q is invalid", locator.Kind))
	}
	if !nameutil.IsTargetIdentifier(locator.Name) || target.IsValid(locator.Name) {
		return fail(fmt.Errorf("target-profile locator name %q is invalid", locator.Name))
	}
	enriched, client, coordinate, err := r.preparePinnedPlaceLock(ctx, entry, locator, budget)
	if err != nil {
		return fail(err)
	}
	evidence, err := client.AcquireTargetProfile(ctx, coordinate, store.RevisionDigest(locator.Revision), nil)
	if err != nil {
		return fail(fmt.Errorf("acquire target profile %s/%s: %w", locator.Registry, locator.Name, err))
	}
	if err := r.cache().writeTargetProfile(ctx, enriched.URL, enriched.InstanceID, string(coordinate.Registry), evidence.Identity, evidence.Bytes); err != nil {
		return fail(err)
	}
	identity := evidence.Identity
	locked := lockfile.MarketplaceResourceLock{
		RegistryName:    locator.Registry,
		RegistryID:      string(coordinate.Registry),
		Kind:            locator.Kind,
		Name:            locator.Name,
		Revision:        locator.Revision,
		ContentDigest:   lockfile.Digest(identity.RevisionDigest),
		Acquisition:     lockfile.MarketplaceAcquisitionMirror,
		ProfileIdentity: &identity,
	}
	return enriched, locked, nil
}

// PreparePlacePackageLock records exact scoped-package metadata without
// fetching or caching the package archive.
func (r *Resolver) PreparePlacePackageLock(
	ctx context.Context,
	entry config.MarketplaceEntry,
	locator MarketplaceLocator,
	budget *PreparationBudget,
) (config.MarketplaceEntry, lockfile.MarketplaceResourceLock, error) {
	fail := func(err error) (config.MarketplaceEntry, lockfile.MarketplaceResourceLock, error) {
		return config.MarketplaceEntry{}, lockfile.MarketplaceResourceLock{}, err
	}
	targetID, _, scoped := nameutil.SplitPlaceKind(locator.Kind)
	if !scoped || !nameutil.IsPlacePackageName(locator.Name) || target.IsValid(targetID) {
		return fail(fmt.Errorf("scoped place package locator %q/%q is invalid", locator.Kind, locator.Name))
	}
	enriched, client, coordinate, err := r.preparePinnedPlaceLock(ctx, entry, locator, budget)
	if err != nil {
		return fail(err)
	}
	revision, err := fetchPlaceRevisionMetadata(ctx, client, coordinate, store.RevisionDigest(locator.Revision))
	if err != nil {
		return fail(fmt.Errorf("acquire place package metadata %s/%s: %w", locator.Registry, locator.Name, err))
	}
	locked := placePackageLockRecord(config.MarketplaceResourcePin{
		RegistryID: string(coordinate.Registry), RegistrySlug: locator.Registry,
		Kind: locator.Kind, Name: locator.Name, Revision: locator.Revision,
	}, revision)
	return enriched, locked, nil
}

// PreparedScopedInstall carries the verified adapter profile, assessed scoped
// resource, and the exact two lock records of a guided scoped install. Nothing
// is cached or written until the caller admits the install.
type PreparedScopedInstall struct {
	Entry    config.MarketplaceEntry
	Profile  TargetProfileEvidence
	Resource store.AssessedResourceRevision
	Records  []lockfile.MarketplaceResourceLock
	registry store.RegistryID
	resolver *Resolver
	client   *Client
}

// CacheVerifiedProfile stores only the already verified profile evidence. It
// must be called after admission, never before consent.
func (p *PreparedScopedInstall) CacheVerifiedProfile(ctx context.Context) error {
	return p.resolver.cache().writeTargetProfile(ctx, p.Entry.URL, p.Entry.InstanceID, string(p.registry), p.Profile.Identity, p.Profile.Bytes)
}

type scopedInstallMatch struct {
	entry      config.MarketplaceEntry
	client     *Client
	registry   store.Registry
	coordinate store.ResourceCoordinate
	revision   store.AssessedResourceRevision
}

// PrepareScopedInstall resolves one scoped adapter resource ("<target>/<kind>/<name>")
// to the verified adapter profile and the exact two lock records, performing no
// cache or config writes. A locator with an explicit registry uses only its
// permitted endpoint and immutable registry; the short form searches the
// configured endpoints and refuses ambiguity or truncated result pages.
func (r *Resolver) PrepareScopedInstall(ctx context.Context, ec config.EffectiveConfig, selector string, loc MarketplaceLocator, approvedProfile *targetprofile.Identity) (PreparedScopedInstall, error) {
	fail := func(err error) (PreparedScopedInstall, error) {
		return PreparedScopedInstall{}, err
	}
	targetID, _, scoped := nameutil.SplitPlaceKind(loc.Kind)
	if !scoped || !nameutil.IsPlacePackageName(loc.Name) || target.IsValid(targetID) {
		return fail(fmt.Errorf("scoped place locator %q/%q is invalid", loc.Kind, loc.Name))
	}
	if loc.Digest != "" && loc.Digest != loc.Revision {
		return fail(fmt.Errorf("place locator digest does not match its pinned revision"))
	}
	explicit := loc.Registry != ""
	flag := selector
	if explicit {
		switch {
		case loc.URL != "":
			flag = loc.URL
		case loc.Alias != "":
			flag = loc.Alias
		}
	}
	endpoints, err := resolveMarketplaceEndpointsWithAuthoredRegistrations(ec, flag, true)
	if err != nil {
		return fail(err)
	}
	if len(endpoints) == 0 {
		return fail(fmt.Errorf("no marketplaces configured"))
	}
	if explicit && strings.TrimSpace(selector) != "" {
		constrained, cerr := resolveMarketplaceEndpointsWithAuthoredRegistrations(ec, selector, true)
		if cerr != nil {
			return fail(cerr)
		}
		if len(constrained) != 1 {
			return fail(fmt.Errorf("--marketplace %q does not select exactly one endpoint", selector))
		}
		got, gerr := urlutil.NormalizeEndpointURL(endpoints[0].URL)
		want, werr := urlutil.NormalizeEndpointURL(constrained[0].URL)
		if gerr != nil || werr != nil || got != want {
			return fail(fmt.Errorf("--marketplace %q does not match the locator's Marketplace endpoint", selector))
		}
	}
	validationEntries := make([]config.MarketplaceEntry, 0, len(endpoints))
	for _, ep := range endpoints {
		validationEntries = append(validationEntries, ep.MarketplaceEntry)
	}
	if err := config.ValidateMarketplaceURLs(validationEntries, ec.AllowedMarketplaces); err != nil {
		return fail(fmt.Errorf("marketplace endpoint rejected before network access: %w", err))
	}
	var matches []scopedInstallMatch
	for _, ep := range endpoints {
		client, err := r.clientForEntry(ep.MarketplaceEntry)
		if err != nil {
			return fail(err)
		}
		enriched, err := acquireMarketplaceIdentity(ctx, client, ep.MarketplaceEntry)
		if err != nil {
			return fail(err)
		}
		if explicit {
			match, err := scopedExplicitMatch(ctx, client, enriched, loc)
			if err != nil {
				return fail(err)
			}
			matches = append(matches, match)
			continue
		}
		resp, err := client.Search(ctx, SearchRequest{Query: loc.Name, Kind: loc.Kind, Limit: defaultSearchLimit})
		if err != nil {
			return fail(err)
		}
		for _, item := range resp.Items {
			if item.Kind != loc.Kind || item.Name != loc.Name {
				continue
			}
			registry, err := client.GetRegistryBySlug(ctx, item.RegistrySlug)
			if err != nil {
				return fail(fmt.Errorf("resolve place registry %q: %w", item.RegistrySlug, err))
			}
			if item.RegistryID != "" && string(registry.ID) != item.RegistryID {
				return fail(fmt.Errorf("place registry %q resolved to %q, not %q", item.RegistrySlug, registry.ID, item.RegistryID))
			}
			if registry.Acquisition != store.AcquisitionMirror {
				return fail(fmt.Errorf("place registry %q does not use mirror acquisition", item.RegistrySlug))
			}
			coordinate := store.ResourceCoordinate{
				Marketplace: store.MarketplaceID(enriched.InstanceID), Registry: registry.ID,
				Kind: loc.Kind, Name: loc.Name,
			}
			revision, err := fetchPlaceRevisionMetadata(ctx, client, coordinate, "")
			if err != nil {
				return fail(fmt.Errorf("acquire place package metadata %s/%s: %w", registry.Slug, loc.Name, err))
			}
			matches = append(matches, scopedInstallMatch{entry: enriched, client: client, registry: registry, coordinate: coordinate, revision: revision})
		}
		if len(resp.Items) < resp.Total {
			return fail(fmt.Errorf("scoped resource search returned a truncated page; use the full registry/kind/name locator for %s", loc.Name))
		}
	}
	if len(matches) == 0 {
		return fail(fmt.Errorf("scoped adapter resource %s/%s is not published by the configured Marketplaces", loc.Kind, loc.Name))
	}
	if len(matches) > 1 {
		return fail(fmt.Errorf("scoped adapter resource %s/%s is ambiguous across Marketplaces; use the full registry/kind/name locator", loc.Kind, loc.Name))
	}
	match := matches[0]
	binding := match.revision.Assessment.HostPackageIdentity
	if binding == nil {
		return fail(fmt.Errorf("place revision has no package identity"))
	}
	profileIdentity := binding.ProfileIdentity
	if approvedProfile != nil && profileIdentity != *approvedProfile {
		return fail(fmt.Errorf("target.approval.context-changed: selected resource requires a different adapter profile"))
	}
	profileCoordinate := store.ResourceCoordinate{
		Marketplace: match.coordinate.Marketplace, Registry: match.coordinate.Registry,
		Kind: nameutil.TargetProfileKind, Name: targetID,
	}
	evidence, err := match.client.AcquireTargetProfile(ctx, profileCoordinate, store.RevisionDigest(profileIdentity.RevisionDigest), &profileIdentity)
	if err != nil {
		return fail(fmt.Errorf("acquire adapter profile %s/%s: %w", match.registry.Slug, targetID, err))
	}
	profileRecord := lockfile.MarketplaceResourceLock{
		RegistryName:    match.registry.Slug,
		RegistryID:      string(match.registry.ID),
		Kind:            nameutil.TargetProfileKind,
		Name:            targetID,
		Revision:        evidence.Identity.RevisionDigest,
		ContentDigest:   lockfile.Digest(evidence.Identity.RevisionDigest),
		Acquisition:     lockfile.MarketplaceAcquisitionMirror,
		ProfileIdentity: &evidence.Identity,
	}
	revision := string(match.revision.ContentDigest)
	packageRecord := placePackageLockRecord(config.MarketplaceResourcePin{
		RegistryID: string(match.registry.ID), RegistrySlug: match.registry.Slug,
		Kind: loc.Kind, Name: loc.Name, Revision: revision,
	}, match.revision)
	return PreparedScopedInstall{
		Entry:    match.entry,
		Profile:  evidence,
		Resource: match.revision,
		Records:  []lockfile.MarketplaceResourceLock{profileRecord, packageRecord},
		registry: match.registry.ID,
		resolver: r,
		client:   match.client,
	}, nil
}

// VerifyResourcePackage downloads and verifies the package archive bytes of
// the assessed revision against the verified adapter profile, without caching
// or materializing anything. Callers that do not sync (such as selection-only
// writes) must run this before admission; a digest, manifest, or binding
// discrepancy is refused.
func (p *PreparedScopedInstall) VerifyResourcePackage(ctx context.Context) error {
	if p == nil || p.client == nil {
		return fmt.Errorf("place package acquisition is unavailable")
	}
	rev, _, err := p.client.AcquirePlacePackage(ctx, p.Resource.Coordinate, p.Resource.ContentDigest, p.Profile.Identity, p.Profile.Bytes)
	if err != nil {
		return err
	}
	if rev.ContentDigest != p.Resource.ContentDigest || rev.ArchiveDigest != p.Resource.ArchiveDigest ||
		rev.Assessment.AssessmentDigest != p.Resource.Assessment.AssessmentDigest {
		return fmt.Errorf("marketplace.place.revision-mismatch: acquired package %s does not match the assessed revision", p.Resource.Coordinate.Name)
	}
	return nil
}

func scopedExplicitMatch(ctx context.Context, client *Client, enriched config.MarketplaceEntry, loc MarketplaceLocator) (scopedInstallMatch, error) {
	registry, err := client.GetRegistryBySlug(ctx, loc.Registry)
	if err != nil {
		return scopedInstallMatch{}, fmt.Errorf("resolve place registry %q: %w", loc.Registry, err)
	}
	if loc.RegistryID != "" && string(registry.ID) != loc.RegistryID {
		return scopedInstallMatch{}, fmt.Errorf("place registry %q resolved to %q, not %q", loc.Registry, registry.ID, loc.RegistryID)
	}
	if registry.Acquisition != store.AcquisitionMirror {
		return scopedInstallMatch{}, fmt.Errorf("place registry %q does not use mirror acquisition", loc.Registry)
	}
	coordinate := store.ResourceCoordinate{
		Marketplace: store.MarketplaceID(enriched.InstanceID), Registry: registry.ID,
		Kind: loc.Kind, Name: loc.Name,
	}
	revision, err := fetchPlaceRevisionMetadata(ctx, client, coordinate, store.RevisionDigest(loc.Revision))
	if err != nil {
		return scopedInstallMatch{}, fmt.Errorf("acquire place package metadata %s/%s: %w", loc.Registry, loc.Name, err)
	}
	return scopedInstallMatch{entry: enriched, client: client, registry: registry, coordinate: coordinate, revision: revision}, nil
}

func placePackageLockRecord(pin config.MarketplaceResourcePin, revision store.AssessedResourceRevision) lockfile.MarketplaceResourceLock {
	binding := *revision.Assessment.HostPackageIdentity
	selectedBy := pin.SelectedBy.List()
	lockedSelections := make([]lockfile.MarketplaceSelectionLock, 0, len(selectedBy))
	for _, selection := range selectedBy {
		lockedSelections = append(lockedSelections, lockfile.MarketplaceSelectionLock{
			RegistryID: selection.RegistryID, Name: selection.Name, Revision: lockfile.Digest(selection.Revision),
		})
	}
	return lockfile.MarketplaceResourceLock{
		RegistryName:        pin.RegistrySlug,
		RegistryID:          pin.RegistryID,
		Kind:                pin.Kind,
		Name:                pin.Name,
		Revision:            pin.Revision,
		ContentDigest:       lockfile.Digest(revision.ContentDigest),
		ArchiveDigest:       lockfile.Digest(revision.ArchiveDigest),
		AssessmentDigest:    lockfile.Digest(revision.Assessment.AssessmentDigest),
		HostPackageIdentity: &binding,
		Acquisition:         lockfile.MarketplaceAcquisitionMirror,
		SelectedBy:          lockedSelections,
	}
}

func (r *Resolver) preparePinnedPlaceLock(
	ctx context.Context,
	entry config.MarketplaceEntry,
	locator MarketplaceLocator,
	budget *PreparationBudget,
) (config.MarketplaceEntry, *Client, store.ResourceCoordinate, error) {
	fail := func(err error) (config.MarketplaceEntry, *Client, store.ResourceCoordinate, error) {
		return config.MarketplaceEntry{}, nil, store.ResourceCoordinate{}, err
	}
	if err := nameutil.ValidateSegment(locator.Registry); err != nil {
		return fail(fmt.Errorf("place locator registry: %w", err))
	}
	if err := validateSHA256Digest(locator.Revision); err != nil {
		return fail(fmt.Errorf("place locator revision: %w", err))
	}
	if locator.Digest != "" && locator.Digest != locator.Revision {
		return fail(fmt.Errorf("place locator digest does not match its pinned revision"))
	}
	if entry.Source != config.UserPersonal && entry.Source != config.Organization {
		return fail(fmt.Errorf("place locks require user or organization scope"))
	}
	if err := budget.reserve(1); err != nil {
		return fail(err)
	}
	canonical, err := canonicalMarketplaceEntry(entry)
	if err != nil {
		return fail(err)
	}
	if locator.URL != "" {
		locatorURL, err := urlutil.NormalizeEndpointURL(locator.URL)
		if err != nil {
			return fail(fmt.Errorf("normalize locator Marketplace endpoint: %w", err))
		}
		if locatorURL != canonical.URL {
			return fail(fmt.Errorf("place locator endpoint does not match the configured Marketplace"))
		}
	}
	client, err := r.clientForEntry(canonical)
	if err != nil {
		return fail(err)
	}
	enriched, err := acquireMarketplaceIdentity(ctx, client, canonical)
	if err != nil {
		return fail(err)
	}
	registry, err := client.GetRegistryBySlug(ctx, locator.Registry)
	if err != nil {
		return fail(fmt.Errorf("resolve place registry %q: %w", locator.Registry, err))
	}
	if registry.Acquisition != store.AcquisitionMirror {
		return fail(fmt.Errorf("place registry %q does not use mirror acquisition", locator.Registry))
	}
	coordinate := store.ResourceCoordinate{
		Marketplace: store.MarketplaceID(enriched.InstanceID), Registry: registry.ID,
		Kind: locator.Kind, Name: locator.Name,
	}
	return enriched, client, coordinate, nil
}
