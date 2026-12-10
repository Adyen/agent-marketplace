package tui

import (
	"testing"
)

// spec: tui-startup/superseded-browse-results-cannot-restore-removed-endpoints
func TestOlderManualReloadCannotSupersedeNewerSnapshot(t *testing.T) {
	m := newTestModel()
	older := m.beginRequest(requestSnapshot)
	newer := m.beginRequest(requestSnapshot)

	updated, cmd := m.Update(reloadMsg(snapshotLoadedMsg{generation: older}))
	m = updated.(Model)
	if got := m.requests.Active(requestSnapshot); got != newer {
		t.Fatalf("stale reload replaced generation %d with %d", newer, got)
	}
	if cmd != nil || m.browseLoading || m.discoveryLoading {
		t.Fatalf("stale reload started Marketplace work: cmd=%t browse=%t search=%t", cmd != nil, m.browseLoading, m.discoveryLoading)
	}
}
