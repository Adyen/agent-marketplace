package localapi

import (
	"context"
	"crypto/sha256"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	"github.com/Adyen/agent-marketplace/internal/session"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type availabilityFileState struct {
	mode    os.FileMode
	modTime time.Time
	digest  [sha256.Size]byte
	link    string
}

func captureAvailabilityTree(t *testing.T, root string) map[string]availabilityFileState {
	t.Helper()
	files := map[string]availabilityFileState{}
	err := filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		state := availabilityFileState{mode: info.Mode(), modTime: info.ModTime()}
		if info.Mode().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			state.digest = sha256.Sum256(data)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			state.link, err = os.Readlink(path)
			if err != nil {
				return err
			}
		}
		files[rel] = state
		return nil
	})
	if err != nil {
		t.Fatalf("capture %s: %v", root, err)
	}
	return files
}

// spec: gui-shell/update-availability-check-writes-nothing
func TestUserUpdateAvailabilityCountsMarketplaceRevisionWithoutWrites(t *testing.T) {
	home, repo := newUserAPIFixture(t, true)
	fixture := setupWork39MarketplaceFixture(t, home, repo, nil, work39ModeUserInstalled, false, false)
	configBytes, err := os.ReadFile(fixture.userConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	unpinnedConfig := strings.Replace(string(configBytes), ": {revision: "+fixture.contentDigest+"}", "", 1)
	if unpinnedConfig == string(configBytes) {
		t.Fatal("Marketplace fixture did not contain the expected explicit revision")
	}
	writeFile(t, fixture.userConfigPath, unpinnedConfig)
	ws, err := pipeline.NewWorkspace(home, home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := session.RuntimeDependencyLifecycle(context.Background(), ws, false); err != nil {
		t.Fatalf("initial Marketplace install: %v", err)
	}
	fixture.publishUpdatedRevision(t, "# Review code, updated\n")

	stateRoot := os.Getenv("XDG_STATE_HOME")
	if err := os.MkdirAll(stateRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	trees := map[string]string{
		"authored": filepath.Join(home, ".agents"),
		"state":    stateRoot,
		"harness":  filepath.Join(home, ".config", "devin"),
	}
	before := make(map[string]map[string]availabilityFileState, len(trees))
	for name, root := range trees {
		before[name] = captureAvailabilityTree(t, root)
	}

	count, err := session.RuntimeUpdateAvailability(context.Background(), ws)
	if err != nil {
		t.Fatalf("Marketplace availability preview: %v", err)
	}
	if count != 1 {
		t.Fatalf("available Marketplace update count = %d, want one changed resource", count)
	}
	for name, root := range trees {
		if after := captureAvailabilityTree(t, root); !reflect.DeepEqual(before[name], after) {
			t.Errorf("%s files changed during the Marketplace preview: before=%v after=%v", name, before[name], after)
		}
	}
}

// spec: gui-shell/update-availability-result-from-before-a-later-change-is-discarded
func TestUserAPIUpdateAvailabilityDiscardsResultAfterOperationStarts(t *testing.T) {
	api, _, _ := newUserAPI(t, session.DependencyLifecycle{})
	var checks atomic.Int32
	checkStarted := make(chan struct{})
	checkRelease := make(chan struct{})
	checkReturned := make(chan struct{})
	syncStarted := make(chan struct{})
	syncRelease := make(chan struct{})
	api.lifecycle.UpdateAvailability = func(ctx context.Context, _ pipeline.Workspace) (int, error) {
		if checks.Add(1) == 1 {
			close(checkStarted)
			<-checkRelease
			close(checkReturned)
			return 7, nil
		}
		return 0, nil
	}
	api.lifecycle.Sync = func(ctx context.Context, _ pipeline.Workspace) (pipeline.SyncResult, error) {
		close(syncStarted)
		select {
		case <-syncRelease:
			return pipeline.SyncResult{}, nil
		case <-ctx.Done():
			return pipeline.SyncResult{}, ctx.Err()
		}
	}

	handler := api.Handler()
	handler.ServeHTTP(httptest.NewRecorder(), authedRequest(t, api, "/api/snapshot", `{"checkUpdates":true}`))
	select {
	case <-checkStarted:
	case <-time.After(10 * time.Second):
		t.Fatal("initial snapshot did not start the availability check")
	}

	action := httptest.NewRecorder()
	handler.ServeHTTP(action, authedRequest(t, api, "/api/actions", `{"action":"sync"}`))
	if action.Code != http.StatusAccepted {
		t.Fatalf("sync status = %d, want 202: %s", action.Code, strings.TrimSpace(action.Body.String()))
	}
	select {
	case <-syncStarted:
	case <-time.After(10 * time.Second):
		t.Fatal("sync operation did not start")
	}
	api.mu.Lock()
	sequenceBeforeResult := api.sequence
	api.mu.Unlock()
	close(checkRelease)
	select {
	case <-checkReturned:
	case <-time.After(10 * time.Second):
		t.Fatal("availability checker did not return")
	}
	time.Sleep(50 * time.Millisecond)
	api.mu.Lock()
	sequenceAfterResult := api.sequence
	staleCount := api.current.AvailableUpdates
	api.mu.Unlock()
	if staleCount != 0 || sequenceAfterResult != sequenceBeforeResult {
		t.Fatalf("stale availability result was published during sync: count=%d sequence=%d/%d", staleCount, sequenceAfterResult, sequenceBeforeResult)
	}

	close(syncRelease)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		api.mu.Lock()
		settled := api.current.Operation == nil
		api.mu.Unlock()
		if settled {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("sync operation did not settle")
}
