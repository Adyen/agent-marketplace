package main

import (
	"bytes"
	"context"
	"errors"
	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/devincli"
	"github.com/Adyen/agent-marketplace/internal/harness"
	"github.com/Adyen/agent-marketplace/internal/materialize"
	"github.com/Adyen/agent-marketplace/internal/ownership"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// promptWatcher forwards doctor's output to a buffer and signals every time a new
// confirmation prompt has been printed.
//
// It is how the test synchronizes with the interactive loop WITHOUT sleeping: the
// signal is the prompt itself. Detecting the prompt after the write but possibly
// before doctor blocks in Read cannot produce a false pass — a lock held across the
// prompt would already be held when the prompt was written.
type promptWatcher struct {
	mu       sync.Mutex
	buf      strings.Builder
	seen     int
	promptCh chan int
}

func newPromptWatcher() *promptWatcher {
	return &promptWatcher{promptCh: make(chan int, 8)}
}

func (w *promptWatcher) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.buf.Write(p)
	count := strings.Count(w.buf.String(), "[y/N]")
	newPrompts := count - w.seen
	w.seen = count
	w.mu.Unlock()
	for i := 0; i < newPrompts; i++ {
		select {
		case w.promptCh <- count:
		default:
		}
	}
	return len(p), nil
}

func (w *promptWatcher) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

// requireLockIsFree asserts that some other Store can take the root's lock right
// now, with exactly one non-blocking attempt.
func requireLockIsFree(t *testing.T, outDir, when string) {
	t.Helper()
	// A SEPARATE Store, therefore a separate open file description: a flock
	// belongs to the description and not to the process, so this contends with
	// doctor's own store for real even though both live here.
	probe, err := ownership.Open(outDir, ownership.WithLockTimeout(0))
	if err != nil {
		t.Fatalf("open probe store: %v", err)
	}
	release, err := probe.Lock()
	if err != nil {
		t.Fatalf("%s: another writer could not take the ownership lock for %s: %v.\n"+
			"doctor --repair is holding the per-root lock across an interactive prompt. For the "+
			"machine-scope root ~/.config/devin that blocks every sync in every repository on the "+
			"machine for as long as the human takes to answer.", when, outDir, err)
	}
	release()
}

// TestDoctorRepairHoldsNoOwnershipLockWhileAwaitingConfirmation is the invariant
// "no lock may be held while doctor --repair waits on interactive input".
//
// The fixture has TWO conflicting entries, so the loop prompts twice and the
// assertion is made at both: before any mutation, and — the more interesting one —
// after the first replacement has committed. The second probe is therefore also
// the proof that a completed action RELEASES rather than leaking a depth level
// into the next prompt.
// spec: owned-entry-reconciliation/ownership-writers-remain-unblocked-at-confirmation-prompts
func TestDoctorRepairHoldsNoOwnershipLockWhileAwaitingConfirmation(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	repoRoot, _ := devinDoctorEnv(t)
	mcpPath, selection := prepareTwoDevinConflicts(t, repoRoot)
	outDir := filepath.Join(repoRoot, ".devin")
	// Fail-fast is the whole point of the probe below, and the env var BEATS
	// ownership.WithLockTimeout (it is the only knob a released binary has), so a
	// developer or a CI runner with AGENT_MARKETPLACE_OWNERSHIP_LOCK_TIMEOUT
	// exported would silently turn the probe into a 30s wait. It is pinned here
	// so "one non-blocking attempt" is a property of the test and not of the
	// environment it runs in. Nothing contends in this test, so doctor's own
	// acquisitions are unaffected.
	t.Setenv(ownership.LockTimeoutEnvVar, "0")

	stdinReader, stdinWriter := io.Pipe()
	watcher := newPromptWatcher()
	done := make(chan error, 1)
	go func() {
		done <- runDoctor(doctorOptions{
			out:     watcher,
			in:      stdinReader,
			isTTY:   true,
			repair:  true,
			probe:   staticProbe(devincli.Probe{Status: devincli.StatusNotInstalled}),
			resolve: staticResolve(selection),
		})
	}()

	for i, when := range []string{"at the first confirmation prompt", "at the second confirmation prompt"} {
		select {
		case <-watcher.promptCh:
		case err := <-done:
			t.Fatalf("doctor finished before prompt %d: %v\n%s", i+1, err, watcher.String())
		}
		requireLockIsFree(t, outDir, when)
		if _, err := stdinWriter.Write([]byte("y\n")); err != nil {
			t.Fatalf("answer prompt %d: %v", i+1, err)
		}
	}
	if err := stdinWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("two confirmed replacements must exit 0: %v\n%s", err, watcher.String())
	}

	// And the answers were acted on: both hand-written values are gone, which is
	// what makes the two probes above probes of a real mutating run.
	after, err := os.ReadFile(mcpPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-A", "-B"} {
		if strings.Contains(string(after), conflictSecret+suffix) {
			t.Fatalf("a confirmed replacement did not happen, so the prompts proved nothing:\n%s", after)
		}
	}
	if _, err := os.Lstat(filepath.Join(outDir, harness.DevinMcpConfigFile)); err != nil {
		t.Fatalf("the aggregate disappeared: %v", err)
	}
}

type repairPolicyChangeWriter struct {
	path    string
	once    sync.Once
	mutated bool
	err     error
}

func (w *repairPolicyChangeWriter) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("doctor repair decision")) && bytes.Contains(p, []byte("action=replace")) && bytes.Contains(p, []byte("decision=authorized")) {
		w.once.Do(func() {
			w.err = os.WriteFile(w.path, []byte("apiVersion: agent-marketplace/v4\nharnesses: [factory]\nsources: {}\n"), 0o644)
			w.mutated = true
		})
	}
	return len(p), nil
}

// spec: owned-entry-reconciliation/policy-changes-between-confirmation-validation-and-mutation
func TestDoctorRepairRefusesPolicyChangeAtMutationBoundary(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	repoRoot, _ := devinDoctorEnv(t)
	policyPath := filepath.Join(repoRoot, ".agents", "config.yaml")
	writeConfig(t, policyPath, "apiVersion: agent-marketplace/v4\nharnesses: [devin]\nsources: {}\n")
	aggregate, selection := prepareTwoDevinConflicts(t, repoRoot)
	before, err := os.ReadFile(aggregate)
	if err != nil {
		t.Fatal(err)
	}
	injector := &repairPolicyChangeWriter{path: policyPath}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(injector, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	var out bytes.Buffer
	err = runDoctor(doctorOptions{
		out: &out, in: strings.NewReader("y\nn\n"), isTTY: true, repair: true,
		probe: staticProbe(devincli.Probe{Status: devincli.StatusNotInstalled}), resolve: staticResolve(selection),
	})
	if !injector.mutated || injector.err != nil {
		t.Fatalf("policy mutation did not execute at the authorized replacement boundary: %v", injector.err)
	}
	if !errors.Is(err, dependencytxn.ErrGenerationConflict) {
		t.Fatalf("repair error = %v, want a policy generation conflict", err)
	}
	after, readErr := os.ReadFile(aggregate)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("repair changed the aggregate after policy validation became stale")
	}
}

// spec: owned-entry-reconciliation/repair-stops-at-the-first-policy-conflict
func TestDoctorRepairStopsAtFirstPolicyChangeAcrossTargets(t *testing.T) {
	if isolateCommandTest(t) {
		return
	}
	repoRoot, _ := devinDoctorEnv(t)
	configPath := filepath.Join(repoRoot, ".agents", "config.yaml")
	writeConfig(t, configPath, "apiVersion: agent-marketplace/v4\nharnesses: [devin, codex]\nsources: {}\n")
	devinPath, selection := prepareTwoDevinConflicts(t, repoRoot)
	codexPath := filepath.Join(repoRoot, ".codex", "config.toml")
	writeFile(t, codexPath, "[mcp_servers.codex-conflict]\ncommand = 'handwritten'\n")
	selection = append(selection, resolver.ResolvedArtifact{
		Entry:     catalog.Entry{Name: "codex-conflict", Resource: ir.NewMcpServer("codex-conflict", "generated", nil, nil, nil, ir.SourceRef{})},
		Source:    config.RepoCommitted,
		Harnesses: []hcc.Target{hcc.TargetCodex},
	})
	if _, err := materialize.Run(context.Background(), repoRoot, selection); err != nil {
		t.Fatalf("seed sync: %v", err)
	}
	before := map[string][]byte{}
	for _, path := range []string{devinPath, codexPath} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		before[path] = data
	}
	stdinReader, stdinWriter := io.Pipe()
	watcher := newPromptWatcher()
	done := make(chan error, 1)
	go func() {
		done <- runDoctor(doctorOptions{
			out: watcher, in: stdinReader, isTTY: true, repair: true,
			probe:   staticProbe(devincli.Probe{Status: devincli.StatusNotInstalled}),
			resolve: staticResolve(selection),
		})
	}()

	select {
	case <-watcher.promptCh:
	case err := <-done:
		t.Fatalf("doctor finished before confirmation: %v\n%s", err, watcher.String())
	}
	writeConfig(t, configPath, "apiVersion: agent-marketplace/v4\nharnesses: [devin, codex, factory]\nsources: {}\n")
	if _, err := stdinWriter.Write([]byte("y\n")); err != nil {
		t.Fatal(err)
	}
	if err := stdinWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, dependencytxn.ErrGenerationConflict) {
		t.Fatalf("doctor did not reject changed selection policy: %v\n%s", err, watcher.String())
	}
	if got := strings.Count(watcher.String(), "[y/N]"); got != 1 {
		t.Fatalf("repair prompted %d times after the policy changed, want 1:\n%s", got, watcher.String())
	}
	for path, data := range before {
		if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, data) {
			t.Fatalf("doctor changed %s after the policy changed: %v\n%s", path, err, after)
		}
	}
}
