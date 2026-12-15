package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	"github.com/Adyen/agent-marketplace/internal/session"
	"github.com/Adyen/agent-marketplace/internal/skill"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	"github.com/charmbracelet/x/ansi"
)

const marketplaceSearchDebounce = session.DiscoverySearchDebounce

type discoveryLoadedMsg struct {
	generation requestGeneration
	sequence   uint64
	query      string
	browse     bool
	outcomes   []marketplace.DiscoveryOutcome
	updates    <-chan []marketplace.DiscoveryOutcome
	done       bool
	err        error
}

type discoveryDebounceMsg struct {
	generation requestGeneration
	query      string
}

type discoveryInstallMsg struct {
	operation     operationID
	options       pipeline.InstallOptions
	prepared      *pipeline.PreparedMarketplaceInstall
	placePrepared *pipeline.PreparedMarketplacePlaceSelection
	preview       string
	result        *pipeline.InstallResult
	err           error
}

func pipelineScope(s scope) pipeline.Scope {
	switch s {
	case scopeGlobal:
		return pipeline.ScopeUser
	case scopeLocal:
		return pipeline.ScopeLocal
	default:
		return pipeline.ScopeRepo
	}
}

func prepareDiscoveryInstall(ctx context.Context, operation operationID, options pipeline.InstallOptions) tea.Cmd {
	return func() tea.Msg {
		result := session.PrepareDiscoveryInstall(ctx, options)
		return discoveryInstallMsg{operation: operation, options: result.Options, prepared: result.Prepared, placePrepared: result.PlacePrepared, preview: result.Preview, err: result.Err}
	}
}

func commitDiscoveryPlaceInstall(ctx context.Context, operation operationID, options pipeline.InstallOptions, prepared *pipeline.PreparedMarketplacePlaceSelection) tea.Cmd {
	return func() tea.Msg {
		result := session.CommitDiscoveryPlaceInstall(ctx, options, prepared)
		return discoveryInstallMsg{operation: operation, options: result.Options, result: result.Result, err: result.Err}
	}
}

func commitDiscoveryInstall(ctx context.Context, operation operationID, options pipeline.InstallOptions, prepared *pipeline.PreparedMarketplaceInstall) tea.Cmd {
	return func() tea.Msg {
		result := session.CommitDiscoveryInstall(ctx, options, prepared)
		return discoveryInstallMsg{operation: operation, options: result.Options, result: result.Result, err: result.Err}
	}
}

func (m Model) startDiscoveryInstall(r row, s scope) (tea.Model, tea.Cmd) {
	options, err := discoveryInstallOptions(m.repoRoot, r, s)
	if err != nil {
		return m, func() tea.Msg {
			return toastMsg{text: err.Error(), historyText: "Marketplace install could not start", duration: 3 * time.Second}
		}
	}
	options.DependencyReconcile = m.dependencyLifecycle.InstallReconcile
	operation, ok := m.beginOperation(operationMutation)
	if !ok {
		return m, operationBlockedCmd()
	}
	m.pane = paneList
	m.marketplaceInstallIsSource = false
	m.mutationPendingWarnings = nil
	m.mutationPendingReport = nil
	m.marketplaceInstallOptions = options
	m.marketplaceInstallOperation = operation
	m.beginOperationProgressFor(operation, "install", m.requests.Active(requestSnapshot))
	return m, tea.Batch(
		prepareDiscoveryInstall(m.observedContext(ctxOrBackground(m.ctx)), operation, options),
		m.operationProgressCmd(),
	)
}

func (m *Model) finishMarketplaceInstallReload(generation requestGeneration, err error) tea.Cmd {
	if m.marketplaceInstallReload == 0 || generation < m.marketplaceInstallReload {
		return nil
	}
	m.clearOperationProgress()
	m.finishOperation(m.marketplaceInstallOperation)
	m.marketplaceInstallOperation = 0
	m.marketplaceInstallReload = 0
	if err != nil {
		m.recordOperationFailure(operationMutation, diagnosticMutation, err)
		message := "Marketplace install reload failed: " + err.Error()
		if m.marketplaceInstallIsSource {
			message = "Source install reload failed: " + err.Error()
		}
		history := "Marketplace install reload failed"
		if m.marketplaceInstallIsSource {
			history = "Source install reload failed"
		}
		m.marketplaceInstallIsSource = false
		m.finishMutationReview()
		m.pushToastWithHistory(message, history, 5*time.Second)
		return toastExpiryCmd(5 * time.Second)
	}
	m.recordOperationSuccess(operationMutation)
	m.finishMutationReview()
	message := "Marketplace resource installed"
	if m.marketplaceInstallIsSource {
		count := len(m.marketplaceInstallOptions.Locators)
		message = fmt.Sprintf("Installed %d from %s %s", count, registryDisplayName(m.marketplaceInstallOptions.FromURL), pipeline.InstallScopeLabel(m.marketplaceInstallOptions.Scope))
		m.cancelInstallSourcePreview()
		m.installSource = installSourceModal{}
	}
	m.marketplaceInstallIsSource = false
	m.pushToast(message, 2*time.Second)
	return toastExpiryCmd(2 * time.Second)
}

func (m *Model) resizeMarketplaceConsentViewport(reset bool) {
	m.marketplaceConsentViewport.SetWidth(modalInnerWidth(*m))
	m.marketplaceConsentViewport.SetHeight(max(1, m.height-modalFrameRows-2))
	m.marketplaceConsentViewport.SetContent(ansi.Hardwrap(m.marketplaceInstallPreview, m.marketplaceConsentViewport.Width(), true))
	if reset {
		m.marketplaceConsentViewport.GotoTop()
	}
}

func (m *Model) setMarketplaceConsentPreview(preview string) {
	m.marketplaceInstallPreview = sanitizeTerminalData(preview, terminalMarkdownBody)
	if m.marketplacePlacePrepared != nil {
		m.marketplaceConsentFindingCount = m.marketplacePlacePrepared.RiskFindingCount()
	} else {
		m.marketplaceConsentFindingCount = m.marketplacePreparedInstall.RiskFindingCount()
	}
	m.resizeMarketplaceConsentViewport(true)
}

func (m *Model) clearMarketplaceConsent() {
	m.clearOperationProgress()
	m.finishOperation(m.marketplaceInstallOperation)
	m.marketplaceInstallOperation = 0
	m.marketplaceInstallIsSource = false
	m.marketplacePreparedInstall = nil
	m.marketplacePlacePrepared = nil
	m.marketplaceInstallPreview = ""
	m.marketplaceConsentFindingCount = 0
	m.marketplaceConsentViewport.SetContent("")
	m.marketplaceConsentViewport.GotoTop()
}

func renderMarketplaceConsent(m Model) string {
	t := m.currentTheme()
	finding := "security findings"
	if m.marketplaceConsentFindingCount == 1 {
		finding = "security finding"
	}
	title := warnBoldStyle(t).Render(fmt.Sprintf("%d %s", m.marketplaceConsentFindingCount, finding))
	return modalFrame(m, t.warn, title, []string{
		"Review before installing this revision.",
		m.marketplaceConsentViewport.View(),
	}, []footerHint{
		{"[Y]", "Install"}, {"[N]", "Cancel"}, {"Esc", "back"}, {"↑↓", ""}, {"Ctrl+C", "quit"},
	})
}

func (m Model) handleMarketplaceConsentKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "y", "Y":
		m.pane = paneList
		if m.marketplacePlacePrepared != nil {
			return m, commitDiscoveryPlaceInstall(m.observedContext(ctxOrBackground(m.ctx)), m.marketplaceInstallOperation, m.marketplaceInstallOptions, m.marketplacePlacePrepared)
		}
		return m, commitDiscoveryInstall(m.observedContext(ctxOrBackground(m.ctx)), m.marketplaceInstallOperation, m.marketplaceInstallOptions, m.marketplacePreparedInstall)
	case "n", "N", "esc":
		m.pane = paneList
		m.clearMarketplaceConsent()
		return m, nil
	}
	if key.Matches(msg, m.keys.Top) {
		m.marketplaceConsentViewport.GotoTop()
		return m, nil
	}
	if key.Matches(msg, m.keys.Bottom) {
		m.marketplaceConsentViewport.GotoBottom()
		return m, nil
	}
	var cmd tea.Cmd
	m.marketplaceConsentViewport, cmd = m.marketplaceConsentViewport.Update(msg)
	return m, cmd
}

func effectiveMarketplaceConfig(cfg *config.Config) config.EffectiveConfig {
	return session.EffectiveMarketplaceConfig(cfg)
}

func marketplaceKindQuery(query string) (ir.ResourceKind, string, bool) {
	normalized := strings.TrimSpace(query)
	if normalized == "" || strings.IndexFunc(normalized, unicode.IsSpace) >= 0 || strings.EqualFold(normalized, "all") {
		return 0, "", false
	}
	kind, ok := skill.ParseKind(normalized)
	if !ok || kind == ir.KindPlugin {
		return 0, "", false
	}
	apiKind := marketplaceProtocolKind(kind)
	if !mpapi.IsMarketplaceKind(apiKind) {
		return 0, "", false
	}
	return kind, apiKind, true
}

func loadMarketplaceDiscovery(ctx context.Context, cfg *config.Config, query string, generation requestGeneration) tea.Cmd {
	return loadMarketplaceDiscoveryRequest(ctx, cfg, query, generation, false)
}

func loadMarketplaceBrowse(ctx context.Context, cfg *config.Config, generation requestGeneration) tea.Cmd {
	return loadMarketplaceDiscoveryRequest(ctx, cfg, "", generation, true)
}

func loadMarketplaceDiscoveryRequest(ctx context.Context, cfg *config.Config, query string, generation requestGeneration, browse bool) tea.Cmd {
	return func() tea.Msg {
		_, includeKind, _ := marketplaceKindQuery(query)
		updates, err := marketplace.DiscoverUpdates(ctx, effectiveMarketplaceConfig(cfg), query, marketplace.DiscoveryOptions{Limit: marketplace.DiscoveryPageLimit, IncludeKind: includeKind})
		if err != nil {
			return discoveryLoadedMsg{generation: generation, query: query, browse: browse, done: true, err: err}
		}
		return waitMarketplaceUpdate(generation, 1, query, browse, updates)()
	}
}

func waitMarketplaceDiscoveryUpdate(generation requestGeneration, sequence uint64, query string, updates <-chan []marketplace.DiscoveryOutcome) tea.Cmd {
	return waitMarketplaceUpdate(generation, sequence, query, false, updates)
}

func waitMarketplaceBrowseUpdate(generation requestGeneration, sequence uint64, updates <-chan []marketplace.DiscoveryOutcome) tea.Cmd {
	return waitMarketplaceUpdate(generation, sequence, "", true, updates)
}

func waitMarketplaceUpdate(generation requestGeneration, sequence uint64, query string, browse bool, updates <-chan []marketplace.DiscoveryOutcome) tea.Cmd {
	return func() tea.Msg {
		outcomes, ok := <-updates
		return discoveryLoadedMsg{generation: generation, sequence: sequence, query: query, browse: browse, outcomes: outcomes, updates: updates, done: !ok}
	}
}

func (m *Model) cancelMarketplaceDiscovery() {
	if m.discoveryCancel != nil {
		m.discoveryCancel()
		m.discoveryCancel = nil
	}
	m.cancelRequest(requestDiscovery)
	m.discoverySequence = 0
	m.discoveryLoading = false
}

func (m *Model) cancelMarketplaceBrowse() {
	if m.browseCancel != nil {
		m.browseCancel()
		m.browseCancel = nil
	}
	m.cancelRequest(requestBrowse)
	m.browseSequence = 0
	m.browseLoading = false
}

func (m *Model) cancelMarketplaceLoads() {
	m.cancelMarketplaceDiscovery()
	m.cancelMarketplaceBrowse()
}

func (m *Model) clearMarketplaceBrowse() {
	m.cancelMarketplaceBrowse()
	m.browseKey = ""
	m.browseFinished = false
	m.browseDiscoveryRows = nil
	m.browseOutcomes = nil
	m.browseErrs = nil
	m.browsePending = nil
}

func (m *Model) clearMarketplaceDiscovery(rebuildAuthoritative bool) {
	m.cancelMarketplaceDiscovery()
	m.clearMarketplaceBrowse()
	m.discoveryRows = nil
	m.discoveryOutcomes = nil
	m.discoveryErrs = nil
	if rebuildAuthoritative {
		m.mergeDiscoveryRows()
	}
}

// discoveryEndpointMatcher never treats a missing pinned identity as a wildcard.
// Only an exactly empty, resource-free declaration can match a live-acquired ID,
// and even then the canonical configured transport URL must remain the same.
func discoveryEndpointMatcher(entries []config.MarketplaceEntry, allowed []string) func(config.MarketplaceEntry) bool {
	configured := make(map[string]struct{}, len(entries))
	unacquired := make(map[string]struct{})
	for _, endpoint := range entries {
		url, err := marketplace.NormalizeMarketplaceURL(endpoint.URL)
		if err != nil {
			continue
		}
		if endpoint.InstanceID == "" && len(endpoint.Resources) == 0 {
			unacquired[url] = struct{}{}
		} else if strings.TrimSpace(endpoint.InstanceID) != "" {
			configured[url+"\x00"+endpoint.InstanceID] = struct{}{}
		}
	}
	return func(endpoint config.MarketplaceEntry) bool {
		if config.ValidateMarketplaceURLs([]config.MarketplaceEntry{endpoint}, allowed) != nil {
			return false
		}
		url, err := marketplace.NormalizeMarketplaceURL(endpoint.URL)
		if err != nil || (endpoint.InstanceID != "" && strings.TrimSpace(endpoint.InstanceID) == "") {
			return false
		}
		if _, ok := configured[url+"\x00"+endpoint.InstanceID]; ok {
			return true
		}
		_, ok := unacquired[url]
		return ok
	}
}

func (m *Model) beginMarketplaceDiscovery(query string, debounce bool) tea.Cmd {
	if strings.TrimSpace(query) == "" {
		m.cancelMarketplaceDiscovery()
		return m.beginMarketplaceBrowse(false)
	}
	if m.mergedCfg == nil || len(m.mergedCfg.Marketplaces) == 0 {
		rebuildAuthoritative := len(m.discoveryRows) > 0 || len(m.browseDiscoveryRows) > 0 || m.authoritativeRows != nil
		m.clearMarketplaceDiscovery(rebuildAuthoritative)
		return nil
	}
	isConfigured := discoveryEndpointMatcher(m.mergedCfg.Marketplaces, effectiveMarketplaceConfig(m.mergedCfg).AllowedMarketplaces)
	before := len(m.discoveryRows)
	m.discoveryRows = filterMarketplaceRows(m.discoveryRows, isConfigured)
	if len(m.discoveryRows) != before {
		m.mergeDiscoveryRows()
	}
	retainedOutcomes := m.discoveryOutcomes[:0]
	for _, outcome := range m.discoveryOutcomes {
		if isConfigured(outcome.Endpoint) {
			retainedOutcomes = append(retainedOutcomes, outcome)
		}
	}
	m.discoveryOutcomes = retainedOutcomes
	m.rebuildDiscoveryErrors()
	m.cancelMarketplaceDiscovery()
	if !debounce {
		allowedMarketplaces := effectiveMarketplaceConfig(m.mergedCfg).AllowedMarketplaces
		if err := config.ValidateMarketplaceURLs(m.mergedCfg.Marketplaces, allowedMarketplaces); err != nil {
			var blocked *config.MarketplaceURLBlockedError
			if errors.As(err, &blocked) {
				for _, endpoint := range m.mergedCfg.Marketplaces {
					if config.ValidateMarketplaceURLs([]config.MarketplaceEntry{endpoint}, allowedMarketplaces) == nil {
						err = nil
						break
					}
				}
			}
			if err != nil {
				m.cancelMarketplaceDiscovery()
				m.discoveryRows = nil
				m.discoveryOutcomes = nil
				m.mergeDiscoveryRows()
				m.discoveryErrs = []error{err}
				return nil
			}
		}
	}
	generation := m.beginRequest(requestDiscovery)
	m.discoveryLoading = true
	if debounce {
		return tea.Tick(marketplaceSearchDebounce, func(time.Time) tea.Msg {
			return discoveryDebounceMsg{generation: generation, query: query}
		})
	}
	ctx, cancel := context.WithCancel(ctxOrBackground(m.ctx))
	m.discoveryCancel = cancel
	return loadMarketplaceDiscovery(ctx, m.mergedCfg, query, generation)
}

func filterMarketplaceRows(rows []row, matches func(config.MarketplaceEntry) bool) []row {
	kept := rows[:0]
	for _, candidate := range rows {
		if candidate.MarketplaceDiscovery != nil && matches(candidate.MarketplaceDiscovery.Endpoint) {
			kept = append(kept, candidate)
		}
	}
	return kept
}

func filterConfiguredOutcomes(outcomes []marketplace.DiscoveryOutcome, matches func(config.MarketplaceEntry) bool) []marketplace.DiscoveryOutcome {
	return slices.DeleteFunc(outcomes, func(outcome marketplace.DiscoveryOutcome) bool {
		return !matches(outcome.Endpoint)
	})
}

func marketplaceBrowseRequestKey(cfg *config.Config) (string, int, error) {
	effective := effectiveMarketplaceConfig(cfg)
	endpoints := make([]string, 0, len(cfg.Marketplaces))
	allowedCount := 0
	for _, endpoint := range cfg.Marketplaces {
		normalized, err := marketplace.NormalizeMarketplaceURL(endpoint.URL)
		if err != nil {
			return "", 0, err
		}
		endpoints = append(endpoints, normalized+"\x00"+endpoint.InstanceID+"\x00"+endpoint.Alias)
		err = config.ValidateMarketplaceURLs([]config.MarketplaceEntry{endpoint}, effective.AllowedMarketplaces)
		if err == nil {
			allowedCount++
			continue
		}
		var blocked *config.MarketplaceURLBlockedError
		if !errors.As(err, &blocked) {
			return "", 0, err
		}
	}
	slices.Sort(endpoints)
	allowed := slices.Clone(effective.AllowedMarketplaces)
	slices.Sort(allowed)
	return strings.Join(endpoints, "\x00") + "\x01" + strings.Join(allowed, "\x00"), allowedCount, nil
}

func (m *Model) beginMarketplaceBrowse(force bool) tea.Cmd {
	if m.mergedCfg == nil || len(m.mergedCfg.Marketplaces) == 0 {
		rebuildAuthoritative := len(m.discoveryRows) > 0 || len(m.browseDiscoveryRows) > 0 || m.authoritativeRows != nil
		m.clearMarketplaceDiscovery(rebuildAuthoritative)
		return nil
	}
	key, allowedCount, err := marketplaceBrowseRequestKey(m.mergedCfg)
	if err != nil {
		m.clearMarketplaceDiscovery(true)
		m.browseErrs = []error{err}
		return nil
	}
	if allowedCount == 0 {
		validationErr := config.ValidateMarketplaceURLs(m.mergedCfg.Marketplaces, effectiveMarketplaceConfig(m.mergedCfg).AllowedMarketplaces)
		m.clearMarketplaceDiscovery(true)
		if validationErr != nil {
			m.browseErrs = []error{validationErr}
		}
		return nil
	}
	if !force && key == m.browseKey && (m.browseLoading || m.browseFinished) {
		return nil
	}
	keyChanged := m.browseKey != "" && key != m.browseKey
	if keyChanged {
		m.cancelMarketplaceBrowse()
		m.cancelMarketplaceDiscovery()
		isConfigured := discoveryEndpointMatcher(m.mergedCfg.Marketplaces, effectiveMarketplaceConfig(m.mergedCfg).AllowedMarketplaces)
		m.discoveryRows = filterMarketplaceRows(m.discoveryRows, isConfigured)
		m.browseDiscoveryRows = filterMarketplaceRows(m.browseDiscoveryRows, isConfigured)
		m.discoveryOutcomes = filterConfiguredOutcomes(m.discoveryOutcomes, isConfigured)
		m.browseOutcomes = filterConfiguredOutcomes(m.browseOutcomes, isConfigured)
		m.rebuildDiscoveryErrors()
		m.rebuildBrowseErrors()
		m.mergeDiscoveryRows()
	} else if m.browseLoading {
		m.cancelMarketplaceBrowse()
	}
	m.browseKey = key
	m.browseFinished = false
	m.browseLoading = true
	m.browsePending = m.browsePending[:0]
	allowed := effectiveMarketplaceConfig(m.mergedCfg).AllowedMarketplaces
	for _, endpoint := range m.mergedCfg.Marketplaces {
		if config.ValidateMarketplaceURLs([]config.MarketplaceEntry{endpoint}, allowed) == nil {
			m.browsePending = append(m.browsePending, endpoint)
		}
	}
	generation := m.beginRequest(requestBrowse)
	ctx, cancel := context.WithCancel(ctxOrBackground(m.ctx))
	m.browseCancel = cancel
	return loadMarketplaceBrowse(ctx, m.mergedCfg, generation)
}

func (m *Model) beginMarketplaceRefresh(forceBrowse bool) tea.Cmd {
	browse := m.beginMarketplaceBrowse(forceBrowse)
	if strings.TrimSpace(m.filter) == "" {
		return browse
	}
	return tea.Batch(browse, m.beginMarketplaceDiscovery(m.filter, false))
}

type marketplaceEndpointError struct {
	Endpoint config.MarketplaceEntry
	Err      error
}

func (e *marketplaceEndpointError) Error() string {
	return fmt.Sprintf("%s: %v", marketplaceEndpointDisplay(e.Endpoint), e.Err)
}

func (e *marketplaceEndpointError) Unwrap() error { return e.Err }

func marketplaceEndpointIdentity(endpoint config.MarketplaceEntry) string {
	url := endpoint.URL
	if normalized, err := marketplace.NormalizeMarketplaceURL(url); err == nil {
		url = normalized
	}
	return url + "\x00" + endpoint.InstanceID
}

func marketplaceSearchTruncated(outcome marketplace.DiscoveryOutcome) bool {
	return outcome.Truncated && outcome.Err == nil && len(outcome.Items) < outcome.Total
}

func (m Model) marketplaceSearchTruncationCounts() (count, shown, total int) {
	for _, outcome := range m.discoveryOutcomes {
		if marketplaceSearchTruncated(outcome) {
			count++
			shown += len(outcome.Items)
			total += outcome.Total
		}
	}
	return count, shown, total
}

func (m *Model) setProvisionalRows(rows []row) {
	if m.authoritativeRows != nil {
		m.provisionalRows = nil
		return
	}
	m.provisionalRows = rows
	m.mergeDiscoveryRows()
}

func (m *Model) mergeDiscoveryRows() {
	var previousCollection row
	hadPreviousCollection := false
	if m.pane == paneDetail && m.detailKey != "" {
		previousCollection, hadPreviousCollection = m.rowByKey(m.detailKey)
		if !hadPreviousCollection || !marketplaceInspectableCollection(previousCollection) {
			hadPreviousCollection = false
		}
	}

	m.replaceDiscoveryRows()
	if !hadPreviousCollection {
		return
	}
	current, found := m.rowByKey(m.detailKey)
	if !found || !marketplaceInspectableCollection(current) ||
		rowKey(previousCollection) != rowKey(current) ||
		marketplaceEndpointIdentity(previousCollection.MarketplaceDiscovery.Endpoint) != marketplaceEndpointIdentity(current.MarketplaceDiscovery.Endpoint) ||
		!sameInspectedCollection(previousCollection, current) {
		m.rebuildOpenBundle(previousCollection, true)
	}
}

func (m *Model) replaceDiscoveryRows() {
	selection := m.captureRebuildAnchor()
	discoveryRows := m.displayDiscoveryRows()
	rows := session.MergeDiscoveryRows(m.authoritativeRows, m.provisionalRows, discoveryRows)
	retainInspectedCollections(m.rows, rows)
	m.rows = rows

	m.recomputeView()
	m.restoreSelectionAfterRebuild(selection)
}

func retainInspectedCollections(previous, current []row) {
	key := func(r row) [2]string {
		return [2]string{rowKey(r), marketplaceEndpointIdentity(r.MarketplaceDiscovery.Endpoint)}
	}
	var verified map[[2]string]*ir.Collection
	for _, r := range previous {
		if collection, ok := r.Artifact.Resource.(*ir.Collection); ok && marketplaceInspectableCollection(r) {
			if verified == nil {
				verified = make(map[[2]string]*ir.Collection)
			}
			verified[key(r)] = collection
		}
	}
	if len(verified) == 0 {
		return
	}
	for i := range current {
		if current[i].Artifact.Resource == nil && marketplaceInspectableCollection(current[i]) {
			if collection := verified[key(current[i])]; collection != nil {
				current[i].Artifact.Resource = collection
			}
		}
	}
}

func sameInspectedCollection(previous, current row) bool {
	previousCollection, previousVerified := previous.Artifact.Resource.(*ir.Collection)
	currentCollection, currentVerified := current.Artifact.Resource.(*ir.Collection)
	return previous.Artifact.Resource == nil && current.Artifact.Resource == nil ||
		previousVerified && currentVerified && previousCollection == currentCollection
}

func marketplaceRowCoordinate(r row) string {
	d := r.MarketplaceDiscovery
	if d == nil {
		return ""
	}
	url := d.Endpoint.URL
	if normalized, err := marketplace.NormalizeMarketplaceURL(url); err == nil {
		url = normalized
	}
	return d.Endpoint.InstanceID + "\x00" + url + "\x00" + d.Item.RegistryID + "\x00" + d.Item.Kind + "\x00" + d.Item.Name
}

func (m *Model) displayDiscoveryRows() []row {
	var rows []row
	if m.filter == "" {
		rows = m.browseDiscoveryRows
	} else {
		rows = slices.Clone(m.discoveryRows)
		seen := make(map[string]struct{}, len(rows)+len(m.browseDiscoveryRows))
		for _, r := range rows {
			seen[marketplaceRowCoordinate(r)] = struct{}{}
		}
		for _, r := range m.browseDiscoveryRows {
			coordinate := marketplaceRowCoordinate(r)
			if _, ok := seen[coordinate]; ok {
				continue
			}
			seen[coordinate] = struct{}{}
			rows = append(rows, r)
		}
	}
	return m.suppressSelectedAdapterDiscovery(rows)
}

// suppressSelectedAdapterDiscovery drops Marketplace discovery rows whose
// immutable endpoint/registry/kind/name coordinate is already selected as an
// adapter resource, so an installed resource does not reappear as available.
// Deselecting restores the row on the next snapshot refresh.
func (m *Model) suppressSelectedAdapterDiscovery(rows []row) []row {
	if len(m.adapterResources) == 0 || len(rows) == 0 {
		return rows
	}
	selected := make(map[string]struct{})
	for i := range m.adapterResources {
		listing := m.adapterResources[i]
		if !listing.Selected || listing.Marketplace == nil || listing.Pin == nil {
			continue
		}
		selected[listing.Marketplace.InstanceID+"\x00"+listing.Pin.RegistryID+"\x00"+listing.Pin.Kind+"\x00"+listing.Pin.Name] = struct{}{}
	}
	if len(selected) == 0 {
		return rows
	}
	kept := make([]row, 0, len(rows))
	for _, r := range rows {
		if d := r.MarketplaceDiscovery; d != nil {
			key := d.Endpoint.InstanceID + "\x00" + d.Item.RegistryID + "\x00" + d.Item.Kind + "\x00" + d.Item.Name
			if _, ok := selected[key]; ok {
				continue
			}
		}
		kept = append(kept, r)
	}
	return kept
}

func (m *Model) rebuildDiscoveryErrors() {
	m.discoveryErrs = m.discoveryErrs[:0]
	seen := make(map[string]struct{})
	for _, outcome := range m.discoveryOutcomes {
		if outcome.Err != nil {
			m.discoveryErrs = append(m.discoveryErrs, &marketplaceEndpointError{Endpoint: outcome.Endpoint, Err: outcome.Err})
			seen[marketplaceEndpointIdentity(outcome.Endpoint)] = struct{}{}
		}
	}
	if m.mergedCfg != nil {
		browseErrors := make(map[string]struct{}, len(m.browseErrs))
		for _, err := range m.browseErrs {
			var endpointErr *marketplaceEndpointError
			if errors.As(err, &endpointErr) {
				browseErrors[marketplaceEndpointIdentity(endpointErr.Endpoint)] = struct{}{}
			}
		}
		for _, err := range configuredMarketplaceErrors(m.mergedCfg) {
			var endpointErr *marketplaceEndpointError
			if !errors.As(err, &endpointErr) {
				continue
			}
			key := marketplaceEndpointIdentity(endpointErr.Endpoint)
			if _, exists := seen[key]; exists {
				continue
			}
			if _, exists := browseErrors[key]; exists {
				continue
			}
			m.discoveryErrs = append(m.discoveryErrs, err)
			seen[key] = struct{}{}
		}
	}
}

func (m *Model) rebuildBrowseErrors() {
	m.browseErrs = m.browseErrs[:0]
	seen := make(map[string]struct{})
	for _, outcome := range m.browseOutcomes {
		if outcome.Err != nil {
			m.browseErrs = append(m.browseErrs, &marketplaceEndpointError{Endpoint: outcome.Endpoint, Err: outcome.Err})
			seen[marketplaceEndpointIdentity(outcome.Endpoint)] = struct{}{}
		}
	}
	for _, err := range configuredMarketplaceErrors(m.mergedCfg) {
		var endpointErr *marketplaceEndpointError
		if !errors.As(err, &endpointErr) {
			continue
		}
		key := marketplaceEndpointIdentity(endpointErr.Endpoint)
		if _, exists := seen[key]; exists {
			continue
		}
		m.browseErrs = append(m.browseErrs, err)
		seen[key] = struct{}{}
	}
}

func configuredMarketplaceErrors(cfg *config.Config) []error {
	if cfg == nil {
		return nil
	}
	allowed := effectiveMarketplaceConfig(cfg).AllowedMarketplaces
	var errs []error
	for _, endpoint := range cfg.Marketplaces {
		if err := config.ValidateMarketplaceURLs([]config.MarketplaceEntry{endpoint}, allowed); err != nil {
			errs = append(errs, &marketplaceEndpointError{Endpoint: endpoint, Err: err})
		}
	}
	return errs
}

func (m Model) marketplaceDiscoveryErrors() []error {
	var errs []error
	seenPolicyDenials := make(map[string]struct{})
	for _, err := range slices.Concat(m.discoveryErrs, m.browseErrs) {
		if key, ok := policyDenialEndpoint(err); ok {
			if _, exists := seenPolicyDenials[key]; exists {
				continue
			}
			seenPolicyDenials[key] = struct{}{}
		}
		errs = append(errs, err)
	}
	return errs
}

// policyDenialEndpoint returns the endpoint identity of a configured policy denial.
func policyDenialEndpoint(err error) (string, bool) {
	var endpointErr *marketplaceEndpointError
	var blocked *config.MarketplaceURLBlockedError
	if errors.As(err, &endpointErr) && errors.As(err, &blocked) {
		return marketplaceEndpointIdentity(endpointErr.Endpoint), true
	}
	return "", false
}

func (m *Model) applyDiscovery(query string, outcomes []marketplace.DiscoveryOutcome) {
	if query == "" {
		m.applyBrowseDiscovery(outcomes)
		return
	}
	// The request generation/sequence is checked by Update before applying a
	// snapshot. Also match the current endpoint declarations: acquiring a new ID
	// must not attach results from a replaced URL or an existing exact identity.
	if m.mergedCfg != nil {
		isConfigured := discoveryEndpointMatcher(m.mergedCfg.Marketplaces, effectiveMarketplaceConfig(m.mergedCfg).AllowedMarketplaces)
		outcomes = filterConfiguredOutcomes(slices.Clone(outcomes), isConfigured)
	}
	m.discoveryOutcomes = outcomes
	m.rebuildDiscoveryErrors()

	m.discoveryRows = session.DiscoveryRows(outcomes)
	m.mergeDiscoveryRows()
}

func (m *Model) applyBrowseDiscovery(outcomes []marketplace.DiscoveryOutcome) {
	if m.mergedCfg != nil {
		isConfigured := discoveryEndpointMatcher(m.mergedCfg.Marketplaces, effectiveMarketplaceConfig(m.mergedCfg).AllowedMarketplaces)
		outcomes = filterConfiguredOutcomes(slices.Clone(outcomes), isConfigured)
	}
	m.browseOutcomes = outcomes
	m.rebuildBrowseErrors()
	m.updateBrowsePending(outcomes)
	m.browseDiscoveryRows = session.DiscoveryRows(outcomes)
	m.mergeDiscoveryRows()
}

func (m *Model) updateBrowsePending(outcomes []marketplace.DiscoveryOutcome) {
	if len(m.browsePending) == 0 {
		return
	}
	remaining := m.browsePending[:0]
	var allowed []string
	if m.mergedCfg != nil {
		allowed = effectiveMarketplaceConfig(m.mergedCfg).AllowedMarketplaces
	}
	for _, endpoint := range m.browsePending {
		pending := true
		matchesEndpoint := discoveryEndpointMatcher([]config.MarketplaceEntry{endpoint}, allowed)
		for _, outcome := range outcomes {
			if !matchesEndpoint(outcome.Endpoint) {
				continue
			}
			pending = outcome.Err == nil && (outcome.Truncated || outcome.CacheState == marketplace.DiscoveryCacheStale)
			break
		}
		if pending {
			remaining = append(remaining, endpoint)
		}
	}
	m.browsePending = remaining
}

func (m Model) marketplaceDiscoveryFailureCount() int {
	seen := make(map[string]struct{})
	for _, err := range m.marketplaceDiscoveryErrors() {
		var endpointErr *marketplaceEndpointError
		key := ""
		if errors.As(err, &endpointErr) {
			key = "endpoint:" + marketplaceEndpointIdentity(endpointErr.Endpoint)
		} else {
			key = "error:" + err.Error()
		}
		seen[key] = struct{}{}
	}
	return len(seen)
}
