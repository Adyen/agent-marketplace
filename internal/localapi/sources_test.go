package localapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/session"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func sourceGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test User",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test User",
		"GIT_COMMITTER_EMAIL=test@example.com",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, output)
	}
}

func newBareGitSource(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	work := filepath.Join(base, "work")
	bare := filepath.Join(base, "repo.git")
	sourceGit(t, "", "init", "--initial-branch=main", work)
	writeFile(t, filepath.Join(work, "solo", "SKILL.md"), fixtureSkillBody)
	sourceGit(t, work, "add", ".")
	sourceGit(t, work, "commit", "-m", "seed")
	sourceGit(t, "", "clone", "--bare", work, bare)
	return bare
}

type marketplaceEndpointTestServer struct {
	*httptest.Server
	endpoint     string
	pathPrefix   string
	instanceID   string
	canonicalURL string
	status       int
	nextStatus   atomic.Int32
	requests     atomic.Int32
}

func newMarketplaceEndpointTestServer(t *testing.T, pathPrefix, instanceID, canonicalURL string, status int) *marketplaceEndpointTestServer {
	t.Helper()
	fixture := &marketplaceEndpointTestServer{
		pathPrefix:   "/" + strings.Trim(pathPrefix, "/"),
		instanceID:   instanceID,
		canonicalURL: canonicalURL,
		status:       status,
	}
	fixture.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fixture.requests.Add(1)
		if r.URL.Path != fixture.pathPrefix+"/.well-known/agent-marketplace.json" {
			http.NotFound(w, r)
			return
		}
		if status := fixture.nextStatus.Swap(0); status != 0 {
			http.Error(w, "temporarily unavailable", int(status))
			return
		}
		if fixture.status != 0 && fixture.status != http.StatusOK {
			http.Error(w, "unavailable", fixture.status)
			return
		}
		canonical := fixture.canonicalURL
		if canonical == "" {
			canonical = fixture.endpoint
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(mpapi.DefaultWellKnown(fixture.instanceID, canonical))
	}))
	fixture.endpoint = fixture.URL + fixture.pathPrefix
	t.Cleanup(fixture.Close)
	return fixture
}

func (fixture *marketplaceEndpointTestServer) failNextStatus(status int) {
	fixture.nextStatus.Store(int32(status))
}

type marketplaceSourceFixture struct {
	home, userConfigPath, fragmentPath, organizationPath string
	repoConfigPath, localConfigPath, lockPath, statePath string
	userBefore, fragmentBefore, organizationBefore       []byte
	repoBefore, localBefore, lockBefore                  []byte
	lockExisted, stateExisted                            bool
	stateEntriesBefore                                   []string
	tmpDir                                               string
	api                                                  *API
	events                                               <-chan sessionEvent
}

func marketplaceSourceTestContents(t *testing.T, registeredEndpoint, organizationPolicy string) (userConfig, fragment, organization string) {
	t.Helper()
	keepDir := t.TempDir()
	fragmentDir := t.TempDir()
	writeFile(t, filepath.Join(keepDir, "solo", "SKILL.md"), fixtureSkillBody)
	writeFile(t, filepath.Join(fragmentDir, "fragment", "SKILL.md"), fixtureSkillBody)

	sources := "  keep: {directory: " + keepDir + "}\n"
	if registeredEndpoint != "" {
		sources += "  existing:\n    marketplace: " + registeredEndpoint + "\n"
	}
	userConfig = "apiVersion: agent-marketplace/v4\ninclude: fragment.yaml\nharnesses: [devin]\n" +
		"logging: {level: debug}\nsources:\n" + sources +
		"resources:\n  keep: {all: true, harnesses: [devin]}\n"
	fragment = "sources:\n  fragment: {directory: " + fragmentDir + "}\n" +
		"resources:\n  fragment: {all: true, harnesses: [claude]}\n"
	organization = "apiVersion: agent-marketplace/v4\nharnesses: [claude]\ntelemetry: {level: off}\n" + organizationPolicy
	return userConfig, fragment, organization
}

func newMarketplaceSourceFixture(t *testing.T, userConfig, fragment, organization string, lockData []byte) *marketplaceSourceFixture {
	t.Helper()
	home, repo := newUserAPIFixture(t, false)
	t.Setenv("TMPDIR", t.TempDir())
	fixture := &marketplaceSourceFixture{
		home:             home,
		userConfigPath:   filepath.Join(home, ".agents", "config.yaml"),
		fragmentPath:     filepath.Join(home, ".agents", "fragment.yaml"),
		organizationPath: filepath.Join(t.TempDir(), "organization.yaml"),
		repoConfigPath:   filepath.Join(repo, ".agents", "config.yaml"),
		localConfigPath:  filepath.Join(repo, ".agents", "config.local.yaml"),
		lockPath:         filepath.Join(home, ".agents", "lock.yaml"),
		statePath:        os.Getenv("XDG_STATE_HOME"),
		tmpDir:           os.Getenv("TMPDIR"),
	}
	writeFile(t, fixture.userConfigPath, userConfig)
	writeFile(t, fixture.fragmentPath, fragment)
	writeFile(t, fixture.organizationPath, organization)
	config.SetTestOrganizationConfigPath(t, fixture.organizationPath)
	fixture.repoBefore = []byte("apiVersion: agent-marketplace/v4\nharnesses: [claude]\n")
	fixture.localBefore = []byte("sources:\n  local: {directory: /tmp/personal-local-sentinel}\n")
	writeFile(t, fixture.repoConfigPath, string(fixture.repoBefore))
	writeFile(t, fixture.localConfigPath, string(fixture.localBefore))
	if lockData != nil {
		writeFile(t, fixture.lockPath, string(lockData))
	}
	var err error
	fixture.userBefore, err = os.ReadFile(fixture.userConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	fixture.fragmentBefore, err = os.ReadFile(fixture.fragmentPath)
	if err != nil {
		t.Fatal(err)
	}
	fixture.organizationBefore, err = os.ReadFile(fixture.organizationPath)
	if err != nil {
		t.Fatal(err)
	}
	if fixture.lockBefore, err = os.ReadFile(fixture.lockPath); err == nil {
		fixture.lockExisted = true
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	fixture.api, err = NewUser(context.Background(), home, session.RuntimeLifecycle(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fixture.api.Close)
	fixture.events = streamEvents(t, fixture.api)
	for nextEvent(t, fixture.events).snapshotStage() != "final" {
	}
	entries, err := os.ReadDir(fixture.statePath)
	if err == nil {
		fixture.stateExisted = true
		for _, entry := range entries {
			fixture.stateEntriesBefore = append(fixture.stateEntriesBefore, entry.Name())
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return fixture
}

func assertMarketplaceNoWrite(t *testing.T, fixture *marketplaceSourceFixture) {
	t.Helper()
	for _, check := range []struct {
		path   string
		before []byte
	}{
		{path: fixture.userConfigPath, before: fixture.userBefore},
		{path: fixture.fragmentPath, before: fixture.fragmentBefore},
		{path: fixture.organizationPath, before: fixture.organizationBefore},
		{path: fixture.repoConfigPath, before: fixture.repoBefore},
		{path: fixture.localConfigPath, before: fixture.localBefore},
	} {
		after, err := os.ReadFile(check.path)
		if err != nil || !bytes.Equal(after, check.before) {
			t.Fatalf("registration attempt changed %s: %q (err=%v)", check.path, after, err)
		}
	}
	if fixture.lockExisted {
		after, err := os.ReadFile(fixture.lockPath)
		if err != nil || !bytes.Equal(after, fixture.lockBefore) {
			t.Fatalf("registration attempt changed lock bytes: %q (err=%v)", after, err)
		}
	} else if _, err := os.Lstat(fixture.lockPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("registration attempt created lock, stat error = %v", err)
	}
	entries, err := os.ReadDir(fixture.statePath)
	if fixture.stateExisted {
		if err != nil {
			t.Fatalf("read state directory: %v", err)
		}
		var got []string
		for _, entry := range entries {
			got = append(got, entry.Name())
		}
		if !reflect.DeepEqual(got, fixture.stateEntriesBefore) {
			t.Fatalf("registration attempt changed state entries: %v -> %v", fixture.stateEntriesBefore, got)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("registration attempt created state directory, read error = %v", err)
	}
	assertNoSourceNativeOutput(t, fixture.home)
	residue, err := filepath.Glob(filepath.Join(fixture.tmpDir, ".agent-marketplace-config-*"))
	if err != nil || len(residue) != 0 {
		t.Fatalf("registration attempt left staging residue %v (err=%v)", residue, err)
	}
}

func assertNoSourceNativeOutput(t *testing.T, home string) {
	t.Helper()
	for _, path := range []string{
		filepath.Join(home, ".devin"),
		filepath.Join(home, ".claude"),
		filepath.Join(home, ".factory"),
		filepath.Join(home, ".codex"),
		os.Getenv("CODEX_HOME"),
		filepath.Join(home, ".agents", "skills"),
	} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("registration created native output %s (err=%v)", path, err)
		}
	}
}

func sourceAction(t *testing.T, api *API, body string) (int, map[string]any) {
	t.Helper()
	return postRaw(t, api, "/api/configuration/actions", body)
}

func jsonString(s string) string {
	data, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(data)
}

// spec: gui-configuration/blocked-endpoint-cannot-be-added
func TestUserMarketplaceEndpointAllowlistRejectedBeforeNetwork(t *testing.T) {
	for _, tc := range []struct {
		name   string
		policy string
	}{
		{name: "organization pattern", policy: `allowed_marketplaces: ['^https://allowed\.example$']` + "\n"},
		{name: "empty organization allowlist", policy: "allowed_marketplaces: []\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			userConfig, fragment, organization := marketplaceSourceTestContents(t, "", "")
			fixture := newMarketplaceSourceFixture(t, userConfig, fragment, organization+tc.policy, nil)
			endpoint := newMarketplaceEndpointTestServer(t, "/services/catalog", "marketplace-instance", "", 0)
			endpoint.requests.Store(0)
			body := `{"action":"add-source","source":{"kind":"marketplace","location":` + jsonString(endpoint.endpoint) + `}}`
			status, decoded := sourceAction(t, fixture.api, body)
			if status != http.StatusBadRequest || decoded["code"] != codeInvalidRequest {
				t.Fatalf("blocked add status/code = %d/%v, want 400/%s", status, decoded["code"], codeInvalidRequest)
			}
			if got := endpoint.requests.Load(); got != 0 {
				t.Fatalf("blocked endpoint made %d request(s) before policy rejection", got)
			}
			assertMarketplaceNoWrite(t, fixture)

			unrestrictedOrganization := organization
			writeFile(t, fixture.organizationPath, unrestrictedOrganization)
			status, decoded = sourceAction(t, fixture.api, body)
			if status != http.StatusAccepted {
				t.Fatalf("nil-allowlist control status = %d, body = %v", status, decoded)
			}
			if got := notificationSeverity(t, awaitNotification(t, fixture.events)); got != "info" {
				t.Fatalf("nil-allowlist control severity = %q, want info", got)
			}
			if endpoint.requests.Load() == 0 {
				t.Fatal("nil-allowlist control did not reach the Marketplace server")
			}
			if after, err := os.ReadFile(fixture.organizationPath); err != nil || !bytes.Equal(after, []byte(unrestrictedOrganization)) {
				t.Fatalf("registration changed organization config: %q (err=%v)", after, err)
			}
		})
	}
}

// spec: gui-configuration/source-preview-lists-resources-without-writing
func TestUserSourcePreviewListsResourcesWithoutWriting(t *testing.T) {
	home, _ := newUserAPIFixture(t, true)
	userConfig := filepath.Join(home, ".agents", "config.yaml")
	before, _ := os.ReadFile(userConfig)
	api, err := NewUser(context.Background(), home, session.DependencyLifecycle{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(api.Close)
	events := streamEvents(t, api)
	for nextEvent(t, events).snapshotStage() != "final" {
	}

	gitLocation := "file://" + filepath.ToSlash(newBareGitSource(t))
	status, decoded := postRaw(t, api, "/api/source-preview", `{"source":{"kind":"git","location":`+jsonString(gitLocation)+`}}`)
	if status != http.StatusOK {
		t.Fatalf("preview status = %d, body = %v", status, decoded)
	}
	if decoded["failure"] != nil || decoded["ref"] != "main" || len(decoded["commit"].(string)) != 40 {
		t.Fatalf("preview = %v, want the default branch main at a full commit", decoded)
	}
	resources := decoded["resources"].([]any)
	if len(resources) != 1 {
		t.Fatalf("resources = %v, want the one skill", resources)
	}
	if first := resources[0].(map[string]any); first["kind"] != "skill" || first["name"] != "solo" {
		t.Fatalf("resource = %v, want skill solo", first)
	}

	status, decoded = postRaw(t, api, "/api/source-preview", `{"source":{"kind":"git","location":`+jsonString(gitLocation)+`,"ref":"missing-branch"}}`)
	if status != http.StatusOK || decoded["failure"] == nil || decoded["failure"] == "" {
		t.Fatalf("preview of a missing ref = %d %v, want a reported failure", status, decoded)
	}

	if status, _ := postRaw(t, api, "/api/source-preview", `{"source":{"kind":"marketplace","location":"https://market.example"}}`); status != http.StatusBadRequest {
		t.Fatalf("marketplace preview status = %d, want 400", status)
	}
	if after, _ := os.ReadFile(userConfig); !bytes.Equal(after, before) {
		t.Fatal("preview changed the user configuration")
	}
}

// spec: gui-configuration/adding-a-source-installs-the-picked-resources
func TestUserSourceAddInstallsPickedResources(t *testing.T) {
	home, _ := newUserAPIFixture(t, true)
	userConfig := filepath.Join(home, ".agents", "config.yaml")
	api, err := NewUser(context.Background(), home, session.RuntimeLifecycle(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(api.Close)
	events := streamEvents(t, api)
	for nextEvent(t, events).snapshotStage() != "final" {
	}

	gitLocation := "file://" + filepath.ToSlash(newBareGitSource(t))
	for _, body := range []string{
		`{"action":"add-source","source":{"kind":"git","location":` + jsonString(gitLocation) + `,"ref":"main"},"install":[{"kind":"skill","name":""}]}`,
		`{"action":"add-source","source":{"kind":"git","location":` + jsonString(gitLocation) + `,"ref":"main"},"install":[{"kind":"nonsense","name":"solo"}]}`,
		`{"action":"add-source","source":{"kind":"git","location":` + jsonString(gitLocation) + `,"ref":"main"},"commit":"abc"}`,
		`{"action":"add-source","source":{"kind":"marketplace","location":"https://market.example"},"install":[{"kind":"skill","name":"solo"}]}`,
		`{"action":"remove-source","id":"x","install":[]}`,
	} {
		if status, _ := sourceAction(t, api, body); status != http.StatusBadRequest {
			t.Fatalf("status = %d for %s, want 400", status, body)
		}
	}

	status, decoded := sourceAction(t, api,
		`{"action":"add-source","source":{"kind":"git","location":`+jsonString(gitLocation)+`,"ref":"main"},"install":[{"kind":"skill","name":"solo"}]}`)
	if status != http.StatusAccepted {
		t.Fatalf("add with install status = %d, body = %v", status, decoded)
	}
	if got := notificationSeverity(t, awaitNotification(t, events)); got != "info" {
		t.Fatalf("add with install severity = %q", got)
	}
	current, err := os.ReadFile(userConfig)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(current), gitLocation) || !strings.Contains(string(current), "solo") {
		t.Fatalf("user config does not select solo from the added source:\n%s", current)
	}
}

// spec: gui-configuration/git-source-without-a-ref-uses-the-default-branch
func TestUserSourceAddResolvesDefaultBranchWhenRefIsOmitted(t *testing.T) {
	home, _ := newUserAPIFixture(t, true)
	userConfig := filepath.Join(home, ".agents", "config.yaml")
	api, err := NewUser(context.Background(), home, session.DependencyLifecycle{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(api.Close)

	events := streamEvents(t, api)
	for nextEvent(t, events).snapshotStage() != "final" {
	}

	gitLocation := "file://" + filepath.ToSlash(newBareGitSource(t))
	status, decoded := sourceAction(t, api,
		`{"action":"add-source","source":{"kind":"git","location":`+jsonString(gitLocation)+`}}`)
	if status != http.StatusAccepted {
		t.Fatalf("add git without ref status = %d, body = %v", status, decoded)
	}
	if got := notificationSeverity(t, awaitNotification(t, events)); got != "info" {
		t.Fatalf("git add without ref severity = %q", got)
	}
	current, err := os.ReadFile(userConfig)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(current), "ref: main") {
		t.Fatalf("user config does not record the default branch:\n%s", current)
	}
}
