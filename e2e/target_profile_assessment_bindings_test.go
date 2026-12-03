package e2e_test

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

// spec: marketplace-runtime-configuration/registry-level-binding-assesses-all-matching-target-packages-with-exact-digests
// spec: marketplace-runtime-configuration/invalid-or-missing-registry-level-profile-binding-fails-closed
func TestTargetProfileAssessmentBindings(t *testing.T) {
	env := newEnv(t)
	env.InitGitRepo()
	env.CreateBareRepo("profile-assessments", map[string]string{
		".agents/skills/catalogue/SKILL.md":                    "---\nname: catalogue\ndescription: Catalogued package\nlicense: MIT\n---\nCatalog entry.\n",
		"packages/herdr-app/mod/first/agent-marketplace.yaml":  `{target_id: herdr-app, kind: herdr-app/mod, name: first, files: [{source_path: guide.md, destination_path: mods/first/guide.md}]}`,
		"packages/herdr-app/mod/first/payload/guide.md":        "First package.\n",
		"packages/herdr-app/mod/second/agent-marketplace.yaml": `{target_id: herdr-app, kind: herdr-app/mod, name: second, files: [{source_path: guide.md, destination_path: mods/second/guide.md}]}`,
		"packages/herdr-app/mod/second/payload/guide.md":       "Second package.\n",
	})
	gitServer := newGitHTTPServer(t, env.repos)
	defer gitServer.Close()
	origin := gitServer.URL + "/profile-assessments.git"
	configPath := writeMarketplaceConfig(t, t.TempDir(), "profile-assessment-e2e", "profile-source", "profile-source-id", origin)
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	configText := strings.Replace(string(raw),
		"      - path: .\n        source_harness: claude\n",
		"      - path: .agents\n        source_harness: claude\n    target_profile_assessments:\n      herdr-app: builtin:herdr-app\n", 1)
	if configText == string(raw) || !strings.Contains(configText, "target_profile_assessments") {
		t.Fatal("could not add registry binding and non-package catalog root to Marketplace config")
	}
	if err := os.WriteFile(configPath, []byte(configText), 0o644); err != nil {
		t.Fatal(err)
	}
	reindex := env.RunAM("serve", "reindex", "--config", configPath)
	if reindex.ExitCode != 0 {
		t.Fatalf("serve reindex failed (exit %d):\n%s", reindex.ExitCode, reindex.Combined)
	}

	cfg, meta, _ := openPublicGateStores(t, configPath)
	t.Cleanup(func() { _ = meta.Close() })
	_, expectedIdentity, err := targetprofile.BuiltinProfile("herdr-app")
	if err != nil {
		t.Fatal(err)
	}

	captureLatest := func() [2]store.AssessedResourceRevision {
		t.Helper()
		var revisions [2]store.AssessedResourceRevision
		for i, name := range []string{"first", "second"} {
			revision, err := meta.GetLatestResourceRevision(t.Context(), store.ResourceCoordinate{
				Marketplace: store.MarketplaceID(cfg.Instance.ID),
				Registry:    "profile-source-id",
				Kind:        "herdr-app/mod",
				Name:        name,
			})
			if err != nil {
				t.Fatalf("read latest assessment for %s: %v", name, err)
			}
			revisions[i] = revision
		}
		return revisions
	}

	published := captureLatest()
	for i, name := range []string{"first", "second"} {
		revision := published[i]
		if revision.Assessment.HostPackageIdentity == nil ||
			revision.Assessment.HostPackageIdentity.ProfileIdentity != expectedIdentity {
			t.Fatalf("published %s profile identity = %#v, want exact built-in identity %#v",
				name, revision.Assessment.HostPackageIdentity, expectedIdentity)
		}
	}

	missingConfig := strings.Replace(configText, "herdr-app: builtin:herdr-app", "herdr-app: profiles/missing.yaml", 1)
	if missingConfig == configText {
		t.Fatal("could not change registry binding to missing profile")
	}
	if err := os.WriteFile(configPath, []byte(missingConfig), 0o644); err != nil {
		t.Fatal(err)
	}
	failedReindex := env.RunAM("serve", "reindex", "--config", configPath)
	if failedReindex.ExitCode == 0 {
		t.Fatalf("serve reindex with missing profile succeeded:\n%s", failedReindex.Combined)
	}
	for _, expected := range []string{"profile-source-id", "herdr-app", "marketplace.profile.unavailable"} {
		if !strings.Contains(failedReindex.Combined, expected) {
			t.Fatalf("failed reindex output %q does not contain %q", failedReindex.Combined, expected)
		}
	}

	afterFailure := captureLatest()
	for i, name := range []string{"first", "second"} {
		if !reflect.DeepEqual(afterFailure[i].Assessment, published[i].Assessment) {
			t.Fatalf("%s assessment changed after failed reindex: before %#v, after %#v",
				name, published[i].Assessment, afterFailure[i].Assessment)
		}
	}
}
