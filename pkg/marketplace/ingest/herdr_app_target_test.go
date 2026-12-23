package ingest

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/fsboundary"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/analyze"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/config"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

// spec: herdr-app-target/curated-herdr-source-shapes-place-through-the-generic-engine
// spec: herdr-app-target/shipped-herdr-names-and-undeclared-destinations-refuse-before-placement
// spec: resource-prerequisites/sidecar-host-prerequisite-is-accepted-and-reported-when-unmet
func TestHerdrAppSourceShapesAndShippedNameRefusal(t *testing.T) {
	profileBytes, identity, err := targetprofile.BuiltinProfile("herdr-app")
	if err != nil {
		t.Fatal(err)
	}
	profile, err := targetprofile.Parse(profileBytes, identity)
	if err != nil {
		t.Fatal(err)
	}
	if profile.Host.Executable != "herdr-app" ||
		profile.Roots.User.Override != "HERDR_APP_HOME" ||
		strings.Join(profile.Roots.User.AllowedBases, ",") != "home,xdg-config" ||
		profile.Kinds["layout"].SupportFiles[0] != "review-prompt.md" {
		t.Fatalf("profile shape = %#v", profile)
	}

	for _, tc := range []struct {
		name, kind, manifest string
		payload              map[string]string
	}{
		{
			name: "pane-switcher", kind: "herdr-app/mod",
			manifest: `adapter_id: herdr-app
kind: herdr-app/mod
name: pane-switcher
files:
  - source_path: main.js
    destination_path: mods/pane-switcher/main.js
display_files: [README.md]
metadata:
  manual_setup: [Bind the pane-switcher key, Activate the kept window]
`,
			payload: map[string]string{"main.js": "export const pane = true\n", "README.md": "Pane switcher setup\n", "install.sh": "exit 1\n"},
		},
		{
			name: "workspace-bundle", kind: "herdr-app/layout",
			manifest: `adapter_id: herdr-app
kind: herdr-app/layout
name: workspace-bundle
files:
  - source_path: workspace.json
    destination_path: layouts/workspace-bundle.json
  - source_path: bundled-mod.js
    destination_path: mods/review-queue/main.js
  - source_path: review-prompt.md
    destination_path: review-prompt.md
metadata:
  requires: [herdr-app/mod:pane-switcher]
  manual_setup: [Select the workspace layout, Add deferred keys.json bindings]
`,
			payload: map[string]string{
				"workspace.json":   `{"mods":["review-queue"]}`,
				"bundled-mod.js":   "export const queue = true\n",
				"review-prompt.md": "Review prompt\n",
			},
		},
		{
			name: "midnight-theme", kind: "herdr-app/theme",
			manifest: `adapter_id: herdr-app
kind: herdr-app/theme
name: midnight-theme
files:
  - source_path: theme.json
    destination_path: themes/midnight-theme.json
`,
			payload: map[string]string{"theme.json": `{"background":"#101010"}`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeHerdrIngestPackage(t, root, tc.kind, tc.name, tc.manifest, tc.payload)
			result, err := buildHerdrIngestResult(t, root, identity, profileBytes, tc.kind, tc.name)
			if err != nil {
				t.Fatalf("buildPlaceResult() error = %v", err)
			}
			if result.result.Artifact.Manifest.Kind != tc.kind ||
				result.result.Artifact.Manifest.HostPackageIdentity == nil {
				t.Fatalf("accepted package artifact = %#v", result.result.Artifact.Manifest)
			}
			if tc.name == "workspace-bundle" && result.requires != `[{"kind":"herdr-app/mod","name":"pane-switcher"}]` {
				t.Fatalf("host-scoped requirement = %s", result.requires)
			}
		})
	}

	root := t.TempDir()
	_, err = buildHerdrIngestResult(t, root, identity, profileBytes, "herdr-app/mod", profile.Host.Shipped["mod"][0])
	if err == nil || !strings.Contains(err.Error(), "marketplace.package.shipped-name") {
		t.Fatalf("shipped-name package error = %v", err)
	}

	root = t.TempDir()
	undeclared := `adapter_id: herdr-app
kind: herdr-app/theme
name: midnight-theme
files:
  - source_path: theme.json
    destination_path: mods/midnight-theme/theme.json
`
	writeHerdrIngestPackage(t, root, "herdr-app/theme", "midnight-theme", undeclared, map[string]string{
		"theme.json": `{"background":"#101010"}`,
	})
	_, err = buildHerdrIngestResult(t, root, identity, profileBytes, "herdr-app/theme", "midnight-theme")
	if err == nil || !strings.Contains(err.Error(), "marketplace.package.destination-invalid") {
		t.Fatalf("undeclared destination error = %v", err)
	}
}

// spec: herdr-app-target/unbundled-helper-dependency-refuses-until-bundled-in-payload
// spec: herdr-app-target/unresolved-layout-placeholders-and-missing-scripts-are-not-repaired-by-the-engine
func TestKnownIncompletePackagesRequireCurationRepair(t *testing.T) {
	profileBytes, identity, err := targetprofile.BuiltinProfile("herdr-app")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	raw := `adapter_id: herdr-app
kind: herdr-app/mod
name: link-opener
files:
  - source_path: main.py
    destination_path: mods/link-opener/main.py
`
	writeHerdrIngestPackage(t, root, "herdr-app/mod", "link-opener", raw, map[string]string{
		"main.py": `open("../../helpers/open.py")`,
	})
	_, err = buildHerdrIngestResult(t, root, identity, profileBytes, "herdr-app/mod", "link-opener")
	if err == nil || !strings.Contains(err.Error(), "marketplace.package.helper-unbundled") {
		t.Fatalf("unbundled helper error = %v", err)
	}

	root = t.TempDir()
	repaired := strings.Replace(raw, "main.py", "mods/link-opener/main.py", 1)
	repaired = strings.Replace(repaired, "destination_path: mods/link-opener/main.py", "destination_path: mods/link-opener/main.py\n  - source_path: helper.py\n    destination_path: mods/link-opener/scripts/helper.py", 1)
	writeHerdrIngestPackage(t, root, "herdr-app/mod", "link-opener", repaired, map[string]string{
		"mods/link-opener/main.py": `Path(__file__).parent / "./scripts/helper.py"`,
		"helper.py":                "def open_link():\n    return True\n",
	})
	if _, err := buildHerdrIngestResult(t, root, identity, profileBytes, "herdr-app/mod", "link-opener"); err != nil {
		t.Fatalf("bundled helper error = %v", err)
	}

	root = t.TempDir()
	layout := `adapter_id: herdr-app
kind: herdr-app/layout
name: queue-board
files:
  - source_path: queue.json
    destination_path: layouts/queue-board.json
`
	writeHerdrIngestPackage(t, root, "herdr-app/layout", "queue-board", layout, map[string]string{
		"queue.json": `{"python":"@@PYTHON@@","script":"@@SCRIPT@@","home":"@@COS_HOME@@","run":"scripts/queue-board.py"}`,
	})
	_, err = buildHerdrIngestResult(t, root, identity, profileBytes, "herdr-app/layout", "queue-board")
	if err == nil || !strings.Contains(err.Error(), "marketplace.package.layout-incomplete") {
		t.Fatalf("unresolved layout error = %v", err)
	}

	root = t.TempDir()
	writeHerdrIngestPackage(t, root, "herdr-app/layout", "queue-board", layout, map[string]string{
		"queue.json": `{"script":"scripts/queue-board.py"}`,
	})
	_, err = buildHerdrIngestResult(t, root, identity, profileBytes, "herdr-app/layout", "queue-board")
	if err == nil || !strings.Contains(err.Error(), "marketplace.package.layout-incomplete") ||
		!strings.Contains(err.Error(), "not bundled") {
		t.Fatalf("unbundled layout script error = %v", err)
	}

	for _, tc := range []struct {
		name, kind, manifest, packageName, filename, payload, wantCode string
	}{
		{
			name: "leading-dot-slash-layout-script", kind: "herdr-app/layout",
			manifest: layout, packageName: "queue-board", filename: "queue.json", payload: `{"run":"./scripts/queue-board.py"}`,
			wantCode: "marketplace.package.layout-incomplete",
		},
		{
			name: "unquoted-layout-script", kind: "herdr-app/layout",
			manifest: layout, packageName: "queue-board", filename: "queue.json", payload: "run: scripts/queue-board.py\n",
			wantCode: "marketplace.package.layout-incomplete",
		},
		{
			name: "unbundled-mod-script", kind: "herdr-app/mod",
			manifest: raw, packageName: "link-opener", filename: "main.py", payload: `open("scripts/helper.py")`,
			wantCode: "marketplace.package.helper-unbundled",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeHerdrIngestPackage(t, root, tc.kind, tc.packageName, tc.manifest, map[string]string{
				tc.filename: tc.payload,
			})
			_, err := buildHerdrIngestResult(t, root, identity, profileBytes, tc.kind, tc.packageName)
			if err == nil || !strings.Contains(err.Error(), tc.wantCode) {
				t.Fatalf("incomplete package error = %v, want %s", err, tc.wantCode)
			}
			if tc.kind == "herdr-app/layout" && !strings.Contains(err.Error(), "not bundled") {
				t.Fatalf("incomplete layout script error = %v, want not bundled", err)
			}
		})
	}
}

func writeHerdrIngestPackage(t *testing.T, root, kind, name, manifest string, payload map[string]string) {
	t.Helper()
	packageRoot := filepath.Join(root, "resources", filepath.FromSlash(kind), name)
	if err := os.MkdirAll(filepath.Join(packageRoot, "payload"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packageRoot, "agent-marketplace.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, contents := range payload {
		base := filepath.Join(packageRoot, "payload")
		if name == "README.md" || name == "install.sh" {
			base = packageRoot
		}
		file := filepath.Join(base, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func buildHerdrIngestResult(t *testing.T, root string, identity targetprofile.Identity, profileBytes []byte, kind, name string) (placeCheckoutResult, error) {
	t.Helper()
	checkout, err := fsboundary.OpenDir(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := checkout.Close(); err != nil {
			t.Errorf("close package checkout: %v", err)
		}
	}()
	registry := store.Registry{
		ID: "herdr", Slug: "herdr", Ref: "main",
		Origins:     []string{"https://example.invalid/herdr.git"},
		Acquisition: store.AcquisitionMirror, License: "MIT",
	}
	return buildPlaceResult(
		context.Background(), registry, checkout,
		config.HostPackageAssessmentProfile{Kind: kind, Name: name},
		identity, profileBytes, analyze.Policy{},
		config.Limits{FileCount: 64, FileBytes: 1 << 20, RepositoryBytes: 4 << 20, ArtifactBytes: 4 << 20},
		licensePolicy{},
	)
}
