package worker

import (
	"slices"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/Adyen/agent-marketplace/pkg/marketplace/config"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

var (
	observationOutcomes = []string{"changed", "unchanged", "failed"}
	refreshTriggers     = []string{"source-change", "config-change", "reconciliation", "manual", "unknown"}
	refreshOutcomes     = []string{"succeeded", "failed", "superseded"}
	budgetOperations    = []string{"observation", "refresh"}
	candidateOutcomes   = []string{"applied", "rejected", "apply_failed"}
)

type Metrics struct {
	sourceObservations         *prometheus.CounterVec
	sourceObservationDuration  prometheus.Histogram
	registryRefreshes          *prometheus.CounterVec
	registryRefreshDuration    *prometheus.HistogramVec
	hostBudgetDelays           *prometheus.CounterVec
	configCandidates           *prometheus.CounterVec
	configRestartRequired      prometheus.Gauge
	lastSuccessfulObservation  *prometheus.GaugeVec
	lastSuccessfulIndex        *prometheus.GaugeVec
	consecutiveProbeFailures   *prometheus.GaugeVec
	consecutiveRefreshFailures *prometheus.GaugeVec
	registryMu                 sync.Mutex
	managedRegistryRevision    int64
	trackedRegistries          map[string]time.Time
}

type managedIndexSample struct {
	previous  time.Time
	indexedAt time.Time
	readOK    bool
}

func NewMetrics() *Metrics {
	metrics := &Metrics{
		sourceObservations: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "agent_marketplace_source_observations_total",
			Help: "Source observations by outcome.",
		}, []string{"outcome"}),
		sourceObservationDuration: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name: "agent_marketplace_source_observation_duration_seconds",
			Help: "Source observation duration in seconds.",
		}),
		registryRefreshes: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "agent_marketplace_registry_refreshes_total",
			Help: "Registry refreshes by trigger and outcome.",
		}, []string{"trigger", "outcome"}),
		registryRefreshDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "agent_marketplace_registry_refresh_duration_seconds",
			Help: "Registry refresh duration in seconds by outcome.",
		}, []string{"outcome"}),
		hostBudgetDelays: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "agent_marketplace_host_budget_delays_total",
			Help: "Worker operations delayed by a host budget.",
		}, []string{"operation"}),
		configCandidates: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "agent_marketplace_config_candidates_total",
			Help: "Runtime configuration candidates by outcome.",
		}, []string{"outcome"}),
		configRestartRequired: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "agent_marketplace_config_restart_required",
			Help: "Whether startup-owned configuration differs from the running process.",
		}),
		lastSuccessfulObservation: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "agent_marketplace_registry_last_successful_observation_timestamp_seconds",
			Help: "Unix timestamp of the last successful source observation.",
		}, []string{"registry"}),
		lastSuccessfulIndex: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "agent_marketplace_registry_last_successful_index_timestamp_seconds",
			Help: "Unix timestamp of the last successful registry index.",
		}, []string{"registry"}),
		consecutiveProbeFailures: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "agent_marketplace_registry_consecutive_probe_failures",
			Help: "Consecutive source probe failures.",
		}, []string{"registry"}),
		consecutiveRefreshFailures: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "agent_marketplace_registry_consecutive_refresh_failures",
			Help: "Consecutive registry refresh failures.",
		}, []string{"registry"}),
		trackedRegistries: make(map[string]time.Time),
	}
	for _, outcome := range observationOutcomes {
		metrics.sourceObservations.WithLabelValues(outcome)
	}
	for _, trigger := range refreshTriggers {
		for _, outcome := range refreshOutcomes {
			metrics.registryRefreshes.WithLabelValues(trigger, outcome)
		}
	}
	for _, outcome := range refreshOutcomes {
		metrics.registryRefreshDuration.WithLabelValues(outcome)
	}
	for _, operation := range budgetOperations {
		metrics.hostBudgetDelays.WithLabelValues(operation)
	}
	for _, outcome := range candidateOutcomes {
		metrics.configCandidates.WithLabelValues(outcome)
	}
	metrics.configRestartRequired.Set(0)
	return metrics
}

func (m *Metrics) Collectors() []prometheus.Collector {
	return []prometheus.Collector{
		m.sourceObservations,
		m.sourceObservationDuration,
		m.registryRefreshes,
		m.registryRefreshDuration,
		m.hostBudgetDelays,
		m.configCandidates,
		m.configRestartRequired,
		m.lastSuccessfulObservation,
		m.lastSuccessfulIndex,
		m.consecutiveProbeFailures,
		m.consecutiveRefreshFailures,
	}
}

func (m *Metrics) RecordObservation(id store.RegistryID, outcome string, duration time.Duration, lastObservedAt, lastIndexedAt time.Time, failures int) {
	if m == nil {
		return
	}
	m.TrackRegistry(id)
	m.RecordSuccessfulIndex(id, lastIndexedAt)
	if slices.Contains(observationOutcomes, outcome) {
		m.sourceObservations.WithLabelValues(outcome).Inc()
	}
	m.sourceObservationDuration.Observe(duration.Seconds())
	if outcome != "failed" && !lastObservedAt.IsZero() {
		m.lastSuccessfulObservation.WithLabelValues(string(id)).Set(unixSeconds(lastObservedAt))
	}
	m.consecutiveProbeFailures.WithLabelValues(string(id)).Set(float64(failures))
}

func (m *Metrics) RecordSuccessfulIndex(id store.RegistryID, indexedAt time.Time) {
	if m == nil || id == "" || indexedAt.IsZero() {
		return
	}
	m.registryMu.Lock()
	defer m.registryMu.Unlock()
	if _, tracked := m.trackedRegistries[string(id)]; !tracked {
		return
	}
	m.setRegistryIndexLocked(string(id), indexedAt)
}

func (m *Metrics) registryIndexAt(id store.RegistryID) time.Time {
	m.registryMu.Lock()
	defer m.registryMu.Unlock()
	return m.trackedRegistries[string(id)]
}

func (m *Metrics) TrackRegistry(id store.RegistryID) {
	m.trackRegistry(id, true)
}

func (m *Metrics) trackRegistry(id store.RegistryID, initializeIndex bool) {
	if m == nil {
		return
	}
	m.registryMu.Lock()
	defer m.registryMu.Unlock()
	m.ensureRegistryLocked(string(id))
	if initializeIndex {
		m.lastSuccessfulIndex.WithLabelValues(string(id))
	}
}

func (m *Metrics) syncManagedRegistries(revision int64, active map[store.RegistryID]managedIndexSample) {
	if m == nil {
		return
	}
	m.registryMu.Lock()
	defer m.registryMu.Unlock()
	if revision < m.managedRegistryRevision {
		return
	}
	m.managedRegistryRevision = revision
	for id := range m.trackedRegistries {
		if _, exists := active[store.RegistryID(id)]; !exists {
			m.removeRegistryLocked(id)
		}
	}
	for id, sample := range active {
		m.ensureRegistryLocked(string(id))
		current := m.trackedRegistries[string(id)]
		if sample.readOK && (current.Equal(sample.previous) || sample.indexedAt.After(current)) {
			m.setRegistryIndexLocked(string(id), sample.indexedAt)
		} else {
			m.lastSuccessfulIndex.WithLabelValues(string(id))
		}
	}
}

func (m *Metrics) RecordRefreshOutcome(id store.RegistryID, outcome string) {
	if m == nil || id == "" {
		return
	}
	switch outcome {
	case "succeeded", "failed":
	default:
		return
	}
	m.registryMu.Lock()
	defer m.registryMu.Unlock()
	if _, tracked := m.trackedRegistries[string(id)]; !tracked {
		return
	}
	gauge := m.consecutiveRefreshFailures.WithLabelValues(string(id))
	if outcome == "succeeded" {
		gauge.Set(0)
	} else {
		gauge.Inc()
	}
}

func (m *Metrics) RecordRefresh(trigger, outcome string, duration time.Duration) {
	if m == nil {
		return
	}
	trigger = knownRefreshTrigger(trigger)
	if !slices.Contains(refreshOutcomes, outcome) {
		return
	}
	m.registryRefreshes.WithLabelValues(trigger, outcome).Inc()
	m.registryRefreshDuration.WithLabelValues(outcome).Observe(duration.Seconds())
}

func (m *Metrics) RecordHostBudgetDelay(operation string) {
	if m == nil || !slices.Contains(budgetOperations, operation) {
		return
	}
	m.hostBudgetDelays.WithLabelValues(operation).Inc()
}

func (m *Metrics) RecordCandidateOutcome(outcome string) {
	if m == nil || !slices.Contains(candidateOutcomes, outcome) {
		return
	}
	m.configCandidates.WithLabelValues(outcome).Inc()
}

func (m *Metrics) SetRestartRequired(required bool) {
	if m == nil {
		return
	}
	if required {
		m.configRestartRequired.Set(1)
	} else {
		m.configRestartRequired.Set(0)
	}
}

func (m *Metrics) RemoveRegistry(id string) {
	if m == nil {
		return
	}
	m.registryMu.Lock()
	defer m.registryMu.Unlock()
	m.removeRegistryLocked(id)
}

func (m *Metrics) ensureRegistryLocked(id string) {
	if _, exists := m.trackedRegistries[id]; exists {
		return
	}
	m.trackedRegistries[id] = time.Time{}
	m.consecutiveRefreshFailures.WithLabelValues(id).Set(0)
}

func (m *Metrics) setRegistryIndexLocked(id string, indexedAt time.Time) {
	// Match the timestamp precision in the metadata store.
	indexedAt = indexedAt.Truncate(time.Microsecond)
	m.trackedRegistries[id] = indexedAt
	m.lastSuccessfulIndex.WithLabelValues(id).Set(unixSeconds(indexedAt))
}

func (m *Metrics) removeRegistryLocked(id string) {
	m.lastSuccessfulObservation.DeleteLabelValues(id)
	m.lastSuccessfulIndex.DeleteLabelValues(id)
	m.consecutiveProbeFailures.DeleteLabelValues(id)
	m.consecutiveRefreshFailures.DeleteLabelValues(id)
	delete(m.trackedRegistries, id)
}

var _ config.RuntimeReporter = (*Metrics)(nil)

func knownRefreshTrigger(trigger string) string {
	if slices.Contains(refreshTriggers, trigger) {
		return trigger
	}
	return "unknown"
}

func unixSeconds(t time.Time) float64 {
	if t.IsZero() {
		return 0
	}
	return float64(t.UnixNano()) / float64(time.Second)
}
