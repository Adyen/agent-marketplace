package main

import (
	"encoding/json"
	"errors"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// endpointRegistrationFixture is one writable v4 layer that registers a
// Marketplace endpoint without selecting any resources. The served endpoint
// answers only its well-known identity document and counts every request.
type endpointRegistrationFixture struct {
	root       string
	home       string
	repo       string
	scope      lockfile.Scope
	configPath string
	lockPath   string
	url        string
	requests   *atomic.Int32
}

func newEndpointRegistrationFixture(t *testing.T, scope lockfile.Scope) *endpointRegistrationFixture {
	t.Helper()
	root := canonicalTempDir(t)
	f := &endpointRegistrationFixture{
		root:     root,
		home:     filepath.Join(root, "home"),
		repo:     filepath.Join(root, "repo"),
		scope:    scope,
		requests: &atomic.Int32{},
	}
	t.Setenv("HOME", f.home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.requests.Add(1)
		if r.URL.Path != "/.well-known/agent-marketplace.json" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(mpapi.DefaultWellKnown("endpoint-mp", "https://example.com"))
	}))
	t.Cleanup(server.Close)
	f.url = server.URL

	registration := "apiVersion: agent-marketplace/v4\nsources:\n  hosted: {marketplace: " + f.url + "}\n"
	userConfig := filepath.Join(f.home, ".agents", "config.yaml")
	repoConfig := filepath.Join(f.repo, ".agents", "config.yaml")
	// Every layer that sync would otherwise seed already exists, so a refusal
	// that writes nothing leaves both trees byte- and mtime-identical.
	writeFile(t, userConfig, "apiVersion: agent-marketplace/v4\nharnesses: [factory]\n")
	writeFile(t, repoConfig, "apiVersion: agent-marketplace/v4\nharnesses: [factory]\n")
	switch scope {
	case lockfile.ScopeUser:
		f.configPath = userConfig
		f.lockPath = filepath.Join(f.home, ".agents", "lock.yaml")
		writeFile(t, f.configPath, registration+"harnesses: [factory]\n")
	case lockfile.ScopeRepo:
		f.configPath = repoConfig
		f.lockPath = filepath.Join(f.repo, ".agents", "lock.yaml")
		writeFile(t, f.configPath, registration+"harnesses: [factory]\n")
	case lockfile.ScopeLocal:
		f.configPath = filepath.Join(f.repo, ".agents", "config.local.yaml")
		f.lockPath = filepath.Join(f.repo, ".agents", "lock.local.yaml")
		writeFile(t, f.configPath, registration)
	default:
		t.Fatalf("unsupported fixture scope %q", scope)
	}
	withWorkingDir(t, f.repo)
	config.ResetRepoRootCache()
	t.Cleanup(config.ResetRepoRootCache)
	return f
}

// recordedEndpoint serves a second Marketplace endpoint, identified as
// endpoint-locked, for tests whose lock already records it. Every request is
// counted so a test can prove a recorded endpoint is never contacted again.
func (f *endpointRegistrationFixture) recordedEndpoint(t *testing.T) (string, *atomic.Int32) {
	t.Helper()
	requests := &atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/.well-known/agent-marketplace.json" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(mpapi.DefaultWellKnown("endpoint-locked", "https://example.com"))
	}))
	t.Cleanup(server.Close)
	return server.URL, requests
}

// healthyLock is the independently authored v2 lock that records the served
// endpoint identity and nothing else.
func (f *endpointRegistrationFixture) healthyLock() string {
	return "apiVersion: agent-marketplace-lock/v2\nscope: " + string(f.scope) + "\nmarketplaces:\n  - url: " + f.url + "\n    instance_id: endpoint-mp\n"
}

func (f *endpointRegistrationFixture) snapshot(t *testing.T) map[string]string {
	t.Helper()
	snapshot := dependencyTreeSnapshot(t, f.home)
	maps.Copy(snapshot, dependencyTreeSnapshot(t, f.repo))
	return snapshot
}

func requireUnchangedEndpointRegistrationTree(t *testing.T, label string, before, after map[string]string) {
	t.Helper()
	if maps.Equal(before, after) {
		return
	}
	var diff []string
	for path, value := range after {
		if previous, ok := before[path]; !ok {
			diff = append(diff, "created "+path)
		} else if previous != value {
			diff = append(diff, "changed "+path)
		}
	}
	for path := range before {
		if _, ok := after[path]; !ok {
			diff = append(diff, "removed "+path)
		}
	}
	slices.Sort(diff)
	t.Fatalf("%s wrote consumer files:\n%s", label, strings.Join(diff, "\n"))
}

// spec: deployed-acquisition-locks/writing-commands-record-a-registration-identity
func TestEndpointRegistrationLockWritingCommandsCreateIdentityLock(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	for _, command := range []string{"sync", "lock"} {
		for _, scope := range []lockfile.Scope{lockfile.ScopeUser, lockfile.ScopeRepo, lockfile.ScopeLocal} {
			t.Run(command+"/"+string(scope), func(t *testing.T) {
				f := newEndpointRegistrationFixture(t, scope)
				authored, err := os.ReadFile(f.configPath)
				if err != nil {
					t.Fatal(err)
				}

				output, err := executeCommand(command)
				if err != nil {
					t.Fatalf("%s: %v\n%s", command, err, output)
				}
				if f.requests.Load() == 0 {
					t.Fatalf("%s created no identity evidence through the endpoint", command)
				}
				raw, err := os.ReadFile(f.lockPath)
				if err != nil {
					t.Fatalf("%s did not create the owning lock: %v\n%s", command, err, output)
				}
				if string(raw) != f.healthyLock() {
					t.Fatalf("%s lock bytes:\n%s\nwant:\n%s", command, raw, f.healthyLock())
				}
				doc := readLockDocument(t, f.lockPath)
				if doc.APIVersion != "agent-marketplace-lock/v2" || doc.Scope != scope || len(doc.Registries) != 0 || len(doc.Marketplaces) != 1 {
					t.Fatalf("%s lock header = %#v", command, doc)
				}
				locked := doc.Marketplaces[0]
				if locked.URL != f.url || locked.InstanceID != "endpoint-mp" || len(locked.Resources) != 0 || len(locked.RegistryBindings) != 0 {
					t.Fatalf("%s endpoint record = %#v", command, locked)
				}
				after, err := os.ReadFile(f.configPath)
				if err != nil || string(after) != string(authored) {
					t.Fatalf("%s changed authored config: %v\nbefore:\n%s\nafter:\n%s", command, err, authored, after)
				}
			})
		}
	}
}

// spec: deployed-acquisition-locks/read-only-modes-refuse-an-unrecorded-registration
func TestEndpointRegistrationLockReadOnlyModesRefuseUnrecordedRegistration(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	// The repository lock exists and records endpoint A. The configuration
	// also registers the fixture endpoint B without resources, and the lock
	// has no identity record for B. Read-only modes must refuse from config
	// and lock bytes alone: trusting B's identity on first use would bypass
	// the lock they promise to honor.
	for _, test := range []struct {
		args []string
		code string
	}{
		{args: []string{"sync", "--check"}, code: "lock.change-required"},
		{args: []string{"sync", "--locked"}, code: "lock.stale"},
		{args: []string{"sync", "--offline"}, code: "lock.stale"},
	} {
		label := strings.Join(test.args, " ")
		t.Run(label, func(t *testing.T) {
			f := newEndpointRegistrationFixture(t, lockfile.ScopeRepo)
			recordedURL, recordedRequests := f.recordedEndpoint(t)
			writeFile(t, f.configPath, "apiVersion: agent-marketplace/v4\nsources:\n  hosted: {marketplace: "+f.url+"}\n  locked: {marketplace: "+recordedURL+"}\nharnesses: [factory]\n")
			header := "apiVersion: agent-marketplace-lock/v2\nscope: repo\nmarketplaces:\n"
			recordedRecord := "  - url: " + recordedURL + "\n    instance_id: endpoint-locked\n"
			hostedRecord := "  - url: " + f.url + "\n    instance_id: endpoint-mp\n"
			writeFile(t, f.lockPath, header+recordedRecord)
			before := f.snapshot(t)

			output, err := executeCommand(test.args...)
			var lockErr *pipeline.LockViewError
			if !errors.As(err, &lockErr) || lockErr.Code != test.code || lockErr.Scope != lockfile.ScopeRepo || lockErr.Path != f.lockPath {
				t.Fatalf("%s error = %v, want repo %s naming %s\n%s", label, err, test.code, f.lockPath, output)
			}
			if !strings.Contains(err.Error(), f.url) {
				t.Fatalf("%s error does not name the unrecorded registration %s: %v", label, f.url, err)
			}
			if test.code == "lock.stale" && !strings.Contains(err.Error(), "agent-marketplace lock") {
				t.Fatalf("%s error does not point at agent-marketplace lock: %v", label, err)
			}
			if unrecorded, recorded := f.requests.Load(), recordedRequests.Load(); unrecorded != 0 || recorded != 0 {
				t.Fatalf("%s made %d unrecorded-endpoint and %d recorded-endpoint requests", label, unrecorded, recorded)
			}
			requireUnchangedEndpointRegistrationTree(t, label, before, f.snapshot(t))

			// Control: once lock records B's identity, the same read-only
			// mode accepts the lock and leaves config and lock untouched.
			if output, err := executeCommand("lock"); err != nil {
				t.Fatalf("lock: %v\n%s", err, output)
			}
			if f.requests.Load() == 0 {
				t.Fatal("lock acquired no identity for the unrecorded registration")
			}
			want := header + recordedRecord + hostedRecord
			if f.url < recordedURL {
				want = header + hostedRecord + recordedRecord
			}
			if raw, err := os.ReadFile(f.lockPath); err != nil || string(raw) != want {
				t.Fatalf("lock bytes = %q, %v; want:\n%s", raw, err, want)
			}
			authored := map[string]string{}
			for _, path := range []string{f.configPath, f.lockPath} {
				authored[path] = dependencyTreeSnapshot(t, path)[path]
			}
			if output, err := executeCommand(test.args...); err != nil {
				t.Fatalf("%s after lock: %v\n%s", label, err, output)
			}
			for path, state := range authored {
				if got := dependencyTreeSnapshot(t, path)[path]; got != state {
					t.Fatalf("%s after lock changed %s", label, path)
				}
			}
		})
	}
}
