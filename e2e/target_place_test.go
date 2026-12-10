package e2e_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Adyen/agent-marketplace/internal/gitidentity"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	"github.com/creack/pty"
)

func TestTargetPlacePublicLifecycle(t *testing.T) {
	env := newEnv(t)
	env.InitGitRepo()

	tree, err := readCommandTree(env.binary)
	if err != nil {
		t.Fatal(err)
	}
	for _, hidden := range []string{"adapter trust --yes", "adapter retire --yes"} {
		if slices.Contains(tree.Flags, hidden) {
			t.Fatalf("unsupported confirmation flag %q is public", hidden)
		}
	}

	profile := []byte(`apiVersion: agent-marketplace.io/adapter/v1
id: example-app
label: Example App
platforms: [macos, linux]
roots: {user: {override: EXAMPLE_APP_HOME, default: {macos: {base: home, path: .config/example-app}, linux: {base: xdg-config, path: example-app}}, allowed_bases: [home, xdg-config]}}
host: {executable: example-app-check, version_probe: {argv: [--version], pattern: '(\d+\.\d+\.\d+)'}, verified: [{range: ">=1.0.0 <2.0.0", date: 2026-11-12, evidence: fixture}]}
checks: {initial-load: {scope: eager-package-load, argv: [check, "{subject}"], subject: {under: mods, component: package-name}}}
kinds: {mod: {deliver: place, into: [mods/], verify: initial-load}}
`)
	const packageRevision = `adapter_id: example-app
kind: example-app/mod
name: sample
files:
  - source_path: guide.md
    destination_path: mods/sample/guide.md
`
	const profilePath = "-example-app.yaml"
	env.CreateBareRepo("place-e2e", map[string]string{
		profilePath: strings.TrimSuffix(string(profile), "\n"),
		"resources/example-app/mod/sample/agent-marketplace.yaml": packageRevision,
		"resources/example-app/mod/sample/payload/guide.md":       "place package guide",
		"skills/place-fixture/SKILL.md":                           "---\nname: place-fixture\ndescription: E2E source layout fixture\n---\n",
	})
	gitServer := newGitHTTPServer(t, env.repos)
	defer gitServer.Close()
	origin := gitServer.URL + "/place-e2e.git"
	canonicalOrigin, err := gitidentity.CanonicalV1(origin)
	if err != nil {
		t.Fatal(err)
	}
	profileDigest := sha256.Sum256(profile)
	profileRevision := "sha256:" + hex.EncodeToString(profileDigest[:])
	profileSourceID := "git:" + url.QueryEscape(canonicalOrigin) + "@main#" + url.QueryEscape(profilePath)

	marketplaceConfig := writeMarketplaceConfig(t, t.TempDir(), "place-e2e", "place-source", "place-source-id", origin)
	configFile, err := os.OpenFile(marketplaceConfig, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := fmt.Fprintf(configFile, `
host_resource_assessment_adapters:
  - registry_id: place-source-id
    kind: example-app/mod
    name: sample
    adapter_identity:
      adapter_id: example-app
      source_id: %q
      revision_digest: %q
`, profileSourceID, profileRevision)
	closeErr := configFile.Close()
	if writeErr != nil {
		t.Fatal(writeErr)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	reindex := env.RunAM("serve", "reindex", "--config", marketplaceConfig)
	if reindex.ExitCode != 0 {
		t.Fatalf("Marketplace reindex failed (exit %d):\n%s", reindex.ExitCode, reindex.Combined)
	}
	marketplaceConfigValue, meta, blobs := openPublicGateStores(t, marketplaceConfig)
	t.Cleanup(func() { _ = meta.Close() })
	marketplace := httptest.NewServer(mpapi.NewServer(marketplaceConfigValue, meta, blobs).PublicHandler())
	defer marketplace.Close()

	latestPackageRequest, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
		marketplace.URL+"/api/v1/resources/place-source/example-app%2Fmod/sample", nil)
	if err != nil {
		t.Fatal(err)
	}
	latestPackageRequest.Header.Set("X-Agent-Marketplace-Features", mpapi.TargetProfilePlaceFeature)
	latestPackage, err := http.DefaultClient.Do(latestPackageRequest)
	if err != nil {
		t.Fatal(err)
	}
	latestPackageBytes, err := io.ReadAll(latestPackage.Body)
	latestPackage.Body.Close()
	if err != nil || latestPackage.StatusCode != http.StatusOK {
		t.Fatalf("latest package status/body = %d/%s (%v)", latestPackage.StatusCode, latestPackageBytes, err)
	}
	var packageIdentity struct {
		ContentDigest string `json:"content_digest"`
	}
	if err := json.Unmarshal(latestPackageBytes, &packageIdentity); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(packageIdentity.ContentDigest, "sha256:") {
		t.Fatalf("latest package content digest = %q", packageIdentity.ContentDigest)
	}

	env.WriteFile("/root/.agents/config.yaml", fmt.Sprintf(`apiVersion: agent-marketplace/v4
sources:
  place-source: {marketplace: %q}
`, marketplace.URL))
	targetGroup := env.RunAM("adapter")
	env.AssertExitCode(targetGroup, 0)
	for _, command := range []string{"list", "show", "trust", "enable", "disable", "retire"} {
		if !strings.Contains(targetGroup.Combined, command) {
			t.Fatalf("adapter group output omits %q:\n%s", command, targetGroup.Combined)
		}
	}
	resourceGroup := env.RunAM("resource")
	env.AssertExitCode(resourceGroup, 0)
	for _, command := range []string{"validate", "pack", "verify"} {
		if !strings.Contains(resourceGroup.Combined, command) {
			t.Fatalf("resource group output omits %q:\n%s", command, resourceGroup.Combined)
		}
	}

	canonicalHome, err := filepath.EvalSymlinks(env.home)
	if err != nil {
		t.Fatal(err)
	}
	targetRoot := filepath.Join(canonicalHome, ".config", "example-app")
	if err := os.MkdirAll(filepath.Join(targetRoot, "mods"), 0o755); err != nil {
		t.Fatal(err)
	}
	unowned := filepath.Join(targetRoot, "mods", "unowned.txt")
	if err := os.WriteFile(unowned, []byte("keep this file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stateRoot := filepath.Join(canonicalHome, ".local", "state", "agent-marketplace")
	if err := os.MkdirAll(stateRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(targetRoot, "mods", "sample", "guide.md")

	binDir := t.TempDir()
	executable := filepath.Join(binDir, "example-app-check")
	if err := os.WriteFile(executable, []byte("#!/bin/sh\n[ \"$1\" = check ] && [ -f \"$2/guide.md\" ]\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	commandEnv := map[string]string{
		"EXAMPLE_APP_HOME": targetRoot,
		"PATH":             strings.Join([]string{binDir, env.path}, string(os.PathListSeparator)),
	}

	search := env.RunAM("search")
	env.AssertExitCode(search, 0)
	if !strings.Contains(search.Combined, "example-app") || !strings.Contains(search.Combined, "sample") {
		t.Fatalf("default search does not show the adapter resource:\n%s", search.Combined)
	}
	nonTTY := env.RunAMWithEnv(commandEnv, "install", "--scope", "user", "example-app.mod/sample")
	if nonTTY.ExitCode == 0 || strings.Contains(nonTTY.Combined, "Type yes to") {
		t.Fatalf("non-interactive guided install = %+v, want refusal without a trust prompt", nonTTY)
	}
	if _, err := os.Stat(installed); !os.IsNotExist(err) {
		t.Fatalf("non-interactive refusal changed installation: %v", err)
	}

	stdout, guidedPTY := runTargetPlaceConfirmationWithOutput(t, env, commandEnv,
		"install", "--scope", "user", "example-app.mod/sample")
	if !bytes.Contains(guidedPTY, []byte("Type yes to trust:")) {
		t.Fatalf("guided install did not prompt for adapter trust:\n%s", guidedPTY)
	}
	if got, err := os.ReadFile(installed); err != nil || string(got) != "place package guide\n" {
		t.Fatalf("guided installed package = %q, err=%v\n%s\n%s", got, err, stdout, guidedPTY)
	}
	userConfigBytes := env.ReadFile("/root/.agents/config.yaml")
	if !strings.Contains(userConfigBytes, "example-app") ||
		strings.Contains(userConfigBytes, "factory") {
		t.Fatalf("guided install did not author only the adapter selection: %q", userConfigBytes)
	}
	for _, args := range [][]string{
		{"adapter", "list"},
		{"adapter", "list", "--json"},
		{"adapter", "show", "example-app"},
		{"adapter", "show", "example-app", "--json"},
	} {
		inspection := env.RunAM(args...)
		if inspection.ExitCode != 0 {
			t.Fatalf("%s failed after the guided install (exit %d):\n%s",
				strings.Join(args, " "), inspection.ExitCode, inspection.Combined)
		}
	}

	sync := env.RunAMWithEnv(commandEnv, "sync")
	if sync.ExitCode != 0 {
		t.Fatalf("adapter-only sync failed (exit %d):\n%s", sync.ExitCode, sync.Combined)
	}
	if got, err := os.ReadFile(installed); err != nil || string(got) != "place package guide\n" {
		t.Fatalf("installed package = %q, err=%v", got, err)
	}

	installationID := targetprofile.InstallationID("example-app", targetRoot, stateRoot)
	if !regexp.MustCompile(`^[a-f0-9]{64}$`).MatchString(installationID) {
		t.Fatalf("installation ID %q is not 64 lowercase hex", installationID)
	}

	verify := env.RunAMWithEnv(commandEnv, "resource", "verify", "example-app.mod/sample")
	if verify.ExitCode != 0 || !strings.Contains(verify.Combined, "Verified example-app.mod/sample") {
		t.Fatalf("target verify failed (exit %d):\n%s", verify.ExitCode, verify.Combined)
	}
	verifyExplicit := env.RunAMWithEnv(commandEnv, "resource", "verify", "example-app.mod/sample", "--installation", installationID)
	if verifyExplicit.ExitCode != 0 || !strings.Contains(verifyExplicit.Combined, "Verified example-app.mod/sample") {
		t.Fatalf("explicit target verify failed (exit %d):\n%s", verifyExplicit.ExitCode, verifyExplicit.Combined)
	}

	enabledBoth := strings.Replace(userConfigBytes, "  - example-app", "  - example-app\n  - factory", 1)
	if enabledBoth == userConfigBytes {
		t.Fatalf("guided config has no adapter target list to widen:\n%s", userConfigBytes)
	}
	env.WriteFile("/root/.agents/config.yaml", enabledBoth)
	disable := env.RunAM("adapter", "disable", "example-app")
	env.AssertExitCode(disable, 0)
	if got, err := os.ReadFile(installed); err != nil || string(got) != "place package guide\n" {
		t.Fatalf("disable changed installed package = %q, err=%v", got, err)
	}
	enable := env.RunAM("adapter", "enable", "example-app")
	env.AssertExitCode(enable, 0)
	disable = env.RunAM("adapter", "disable", "example-app")
	env.AssertExitCode(disable, 0)

	approveRefusal := env.RunAMWithEnv(commandEnv, "adapter", "trust", "example-app", "--yes")
	if approveRefusal.ExitCode == 0 || !strings.Contains(approveRefusal.Combined, "target.confirmation-required") {
		t.Fatalf("target approve --yes = %+v, want explicit refusal", approveRefusal)
	}
	retireRefusal := env.RunAMWithEnv(commandEnv, "adapter", "retire", "example-app", "--yes")
	if retireRefusal.ExitCode == 0 || !strings.Contains(retireRefusal.Combined, "target.confirmation-required") {
		t.Fatalf("target retire --yes = %+v, want explicit refusal", retireRefusal)
	}
	if _, err := os.Stat(installed); err != nil {
		t.Fatalf("retire refusal changed installed package: %v", err)
	}
	retirement := runTargetPlaceConfirmation(t, env, commandEnv, "adapter", "retire", "example-app")
	if !bytes.Contains(retirement, []byte("Retired "+installationID)) {
		t.Fatalf("adapter-ID retirement output does not confirm installation ID:\n%s", retirement)
	}
	if _, err := os.Stat(installed); !os.IsNotExist(err) {
		t.Fatalf("retired package stat error = %v, want absent", err)
	}
	if got, err := os.ReadFile(unowned); err != nil || string(got) != "keep this file\n" {
		t.Fatalf("retirement changed unowned file = %q, err=%v", got, err)
	}

	// The adapter stays selected after retirement, so an explicit trust
	// confirms the installation again and covers the trust invocations.
	stdout = runTargetPlaceConfirmation(t, env, commandEnv, "adapter", "trust", "example-app", "--json")
	var approval struct {
		Status  string `json:"status"`
		Binding struct {
			InstallationID string `json:"installation_id"`
		} `json:"binding"`
	}
	if err := json.Unmarshal(stdout, &approval); err != nil {
		t.Fatalf("decode approval stdout: %v\n%s", err, stdout)
	}
	if approval.Status != "trusted" || approval.Binding.InstallationID != installationID {
		t.Fatalf("want approved status and the same installation ID; got:\n%s", stdout)
	}
	assertTargetPlaceInvocationCoverage(t)
}

func assertTargetPlaceInvocationCoverage(t *testing.T) {
	t.Helper()
	invocations, err := readCommandInvocations(e2eInvocationDir)
	if err != nil {
		t.Fatal(err)
	}
	covered := coveredRequirements(invocations)
	for _, requirement := range []string{
		"adapter [v4]",
		"adapter list [v4]",
		"adapter list --json [v4]",
		"adapter show [v4]",
		"adapter show --json [v4]",
		"adapter trust [v4]",
		"adapter trust --json [v4]",
		"adapter enable [v4]",
		"adapter disable [v4]",
		"adapter retire [v4]",
		"resource [v4]",
		"resource verify [v4]",
		"resource verify --installation [v4]",
	} {
		if !covered[requirement] {
			t.Errorf("public lifecycle did not record successful invocation for %q", requirement)
		}
	}
}

func runTargetPlaceConfirmation(t *testing.T, env *Env, extra map[string]string, args ...string) []byte {
	t.Helper()
	stdout, _ := runTargetPlaceConfirmationWithOutput(t, env, extra, args...)
	return stdout
}

func runTargetPlaceConfirmationWithOutput(
	t *testing.T,
	env *Env,
	extra map[string]string,
	args ...string,
) ([]byte, []byte) {
	stdout, output, err := runTargetPlaceConfirmationWithExitError(t, env, extra, args...)
	if err != nil {
		t.Fatalf("interactive %s failed: %v\n%s", strings.Join(args, " "), err, output)
	}
	return stdout, output
}

func runTargetPlaceConfirmationWithExitError(
	t *testing.T,
	env *Env,
	extra map[string]string,
	args ...string,
) ([]byte, []byte, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, env.binary, args...)
	cmd.Dir = env.workspace
	cmd.Env = subprocessEnvWithOverrides(env.subprocessEnv(), extra)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout // Leave stdin and stderr on the PTY for confirmation.
	terminal, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 40, Cols: 160})
	if err != nil {
		t.Fatalf("start interactive %s: %v", strings.Join(args, " "), err)
	}
	var output synchronizedBuffer
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		_, _ = io.Copy(&output, terminal)
	}()
	wait := make(chan error, 1)
	go func() { wait <- cmd.Wait() }()
	finished := false
	defer func() {
		if !finished {
			_ = cmd.Process.Kill()
			<-wait
		}
		_ = terminal.Close()
	}()

	deadline := time.Now().Add(20 * time.Second)
	for !strings.Contains(output.String(), "Type yes to") {
		if time.Now().After(deadline) {
			t.Fatalf("interactive prompt did not appear for %s:\n%s", strings.Join(args, " "), output.String())
		}
		time.Sleep(25 * time.Millisecond)
	}
	if _, err := terminal.Write([]byte("yes\n")); err != nil {
		t.Fatalf("confirm %s: %v", strings.Join(args, " "), err)
	}
	var commandErr error
	select {
	case commandErr = <-wait:
		finished = true
	case <-time.After(30 * time.Second):
		t.Fatalf("interactive %s timed out:\n%s", strings.Join(args, " "), output.String())
	}
	select {
	case <-drained:
	case <-ctx.Done():
		t.Fatalf("interactive %s exited before PTY output drained:\n%s", strings.Join(args, " "), output.String())
	}
	return stdout.Bytes(), []byte(output.String()), commandErr
}
