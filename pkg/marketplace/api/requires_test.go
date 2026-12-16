package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Adyen/agent-marketplace/internal/targetprofile"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/config"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/nameutil"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/fsblob"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store/sqlite"
)

type requiresFixture struct {
	meta   *sqlite.Store
	public *httptest.Server
	mpID   store.MarketplaceID
	cfg    config.Config
}

func newRequiresFixture(t *testing.T) requiresFixture {
	t.Helper()
	ctx := context.Background()
	meta := sqlite.New(":memory:")
	if err := meta.Open(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = meta.Close() })
	cfg := config.Config{
		Instance:         config.Instance{ID: "mp-test", Name: "Test", CanonicalURL: "https://example.com"},
		Listen:           "127.0.0.1:0",
		OperationsListen: "127.0.0.1:0",
	}
	mpID := store.MarketplaceID(cfg.Instance.ID)
	if err := meta.PutMarketplace(ctx, store.Marketplace{ID: mpID, Name: "Test"}); err != nil {
		t.Fatal(err)
	}
	server := NewServer(cfg, meta, fsblob.New(t.TempDir()))
	public := httptest.NewServer(server.PublicHandler())
	t.Cleanup(public.Close)
	return requiresFixture{meta: meta, public: public, mpID: mpID, cfg: cfg}
}

func (f requiresFixture) addRegistry(t *testing.T, id, slug string, listed bool, roots ...string) store.Registry {
	t.Helper()
	reg := store.Registry{
		ID: store.RegistryID(id), Slug: slug, Ref: "main", Origins: []string{"https://example.com/" + slug + ".git"},
		Acquisition: store.AcquisitionMirror, License: "MIT", Listed: listed,
		Roots:     make([]store.RegistryRoot, 0, len(roots)),
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	for _, root := range roots {
		reg.Roots = append(reg.Roots, store.RegistryRoot{Path: root, SourceHarness: "factory"})
	}
	if err := f.meta.PutRegistry(context.Background(), reg); err != nil {
		t.Fatal(err)
	}
	return reg
}

var requiresDigestSeq int

func requiresDigest(suffix string) store.RevisionDigest {
	requiresDigestSeq++
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d-%s", requiresDigestSeq, suffix)))
	return store.RevisionDigest(fmt.Sprintf("sha256:%x", sum))
}

func requiresStableDigest(seed string) store.RevisionDigest {
	sum := sha256.Sum256([]byte(seed))
	return store.RevisionDigest(fmt.Sprintf("sha256:%x", sum))
}

// seed stores one revision and, unless unassessed, its current occurrence and
// assessment so that it is served by resource detail.
func (f requiresFixture) seed(t *testing.T, reg store.Registry, kind, name, requires, sourcePath string, assessed bool) store.ResourceRevision {
	t.Helper()
	ctx := context.Background()
	rev := store.ResourceRevision{
		Coordinate:    store.ResourceCoordinate{Marketplace: f.mpID, Registry: reg.ID, Kind: kind, Name: name},
		ContentDigest: requiresDigest(string(kind[0]) + name),
		License:       "MIT",
		Requires:      requires,
	}
	var binding *targetprofile.Binding
	if target, _, scoped := nameutil.SplitPlaceKind(kind); scoped {
		rev.ArchiveDigest = store.ArchiveDigest(requiresDigest("archive"))
		profile := string(requiresStableDigest(target))
		binding = &targetprofile.Binding{
			PackageContentDigest: string(rev.ContentDigest), DeliveryMappingDigest: string(requiresDigest("mapping")),
			ProfileDigest: profile, ProfileIdentity: targetprofile.Identity{TargetID: target, SourceID: "builtin:agent-marketplace", RevisionDigest: profile},
		}
	}
	if err := f.meta.PutResourceRevision(ctx, rev); err != nil {
		t.Fatal(err)
	}
	commit := fmt.Sprintf("%x", sha256.Sum256([]byte("commit-"+string(reg.ID))))[:40]
	manifest := requiresStableDigest("manifest-" + string(reg.ID))
	if err := f.meta.PutRegistryOccurrence(ctx, store.RegistryOccurrence{
		RegistryID: reg.ID, Ref: reg.Ref, Roots: reg.Roots, Commit: commit,
		RegistryRevisionManifestDigest: manifest, Acquisition: reg.Acquisition,
		OccurredAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.meta.PutResourceOccurrence(ctx, store.ResourceOccurrence{
		Coordinate: rev.Coordinate, ContentDigest: rev.ContentDigest, Commit: commit,
		ManifestDigest: manifest, SourcePath: sourcePath,
	}); err != nil {
		t.Fatal(err)
	}
	if !assessed {
		return rev
	}
	assessment, err := store.FinalizeResourceAssessment(store.ResourceAssessment{
		Coordinate: rev.Coordinate, ContentDigest: rev.ContentDigest, AnalyzerVersion: "1.0.0",
		PolicyDigest:             store.PolicyDigest(requiresDigest("p" + name)),
		Decision:                 store.AssessmentDecisionAllow,
		HostPackageIdentity:      binding,
		InspectionManifestDigest: requiresDigest("i" + name), AssessedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.meta.PutResourceAssessment(ctx, assessment); err != nil {
		t.Fatal(err)
	}
	if err := f.meta.SetCurrentResourceAssessment(ctx, assessment); err != nil {
		t.Fatal(err)
	}
	return rev
}

func (f requiresFixture) detail(t *testing.T, slug, kind, name string, features ...string) map[string]any {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, f.public.URL+"/api/v1/resources/"+slug+"/"+kind+"/"+name, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range features {
		req.Header.Add(placeFeaturesHeader, value)
	}
	resp, err := f.public.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body := mustRead(t, resp)
	if !slices.Contains(resp.Header.Values("Vary"), placeFeaturesHeader) {
		t.Fatalf("Vary = %v, want %s", resp.Header.Values("Vary"), placeFeaturesHeader)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("detail %s/%s/%s status %d: %s", slug, kind, name, resp.StatusCode, body)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatalf("detail body: %v", err)
	}
	return decoded
}

func (f requiresFixture) exactRevision(t *testing.T, slug, kind, name, revision string, features ...string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, f.public.URL+"/api/v1/resources/"+slug+"/"+url.PathEscape(kind)+"/"+name+"/revisions/"+revision, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range features {
		req.Header.Add(placeFeaturesHeader, value)
	}
	resp, err := f.public.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body := mustRead(t, resp)
	varyCount := 0
	for _, value := range resp.Header.Values("Vary") {
		for _, token := range strings.Split(value, ",") {
			if strings.TrimSpace(token) == placeFeaturesHeader {
				varyCount++
			}
		}
	}
	if strings.Contains(kind, "/") && varyCount != 1 {
		t.Fatalf("scoped exact Vary count = %d, want one; values %v", varyCount, resp.Header.Values("Vary"))
	}
	if !strings.Contains(kind, "/") && varyCount != 0 {
		t.Fatalf("ordinary exact response unexpectedly varies on Place features: %v", resp.Header.Values("Vary"))
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatalf("exact revision body: %v", err)
	}
	return resp.StatusCode, decoded
}

func detailRelation(t *testing.T, body map[string]any, key string) ([]any, bool) {
	t.Helper()
	raw, present := body[key]
	if !present {
		return nil, false
	}
	values, ok := raw.([]any)
	if !ok {
		t.Fatalf("%s must be an array, got %T", key, raw)
	}
	return values, true
}

func detailRequires(body map[string]any) ([]any, bool) {
	raw, present := body["requires"]
	if !present {
		return nil, false
	}
	list, _ := raw.([]any)
	return list, true
}

func detailRequiredBy(body map[string]any) ([]any, bool) {
	raw, present := body["required_by"]
	if !present {
		return nil, false
	}
	list, _ := raw.([]any)
	return list, true
}

func relations(list []any) []string {
	out := make([]string, 0, len(list))
	for _, item := range list {
		m, _ := item.(map[string]any)
		out = append(out, fmt.Sprintf("%v/%v/%v", m["registry"], m["kind"], m["name"]))
	}
	return out
}

func TestResourceDetailPlaceRelations(t *testing.T) {
	f := newRequiresFixture(t)
	reg := f.addRegistry(t, "src-a", "source-a", true, ".agents")
	const onSubject = `[{"kind":"skill","name":"subject"}]`
	f.seed(t, reg, "command", "legacy", onSubject, ".agents/legacy", true)
	f.seed(t, reg, "invented-app/mod", "scoped", onSubject, ".agents/scoped", true)
	f.seed(t, reg, "invented-app/mod", "hidden", onSubject, ".agents/hidden", false)
	f.seed(t, reg, "skill", "subject", `[{"kind":"command","name":"legacy"},{"kind":"invented-app/mod","name":"scoped"},{"kind":"invented-app/mod","name":"hidden"}]`, ".agents/subject", true)
	for _, tc := range []struct {
		name    string
		headers []string
		optedIn bool
	}{
		{"legacy", nil, false},
		{"invalid", []string{"other"}, false},
		{"duplicate", []string{TargetProfilePlaceFeature, TargetProfilePlaceFeature}, false},
		{"opt-in", []string{TargetProfilePlaceFeature}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := f.detail(t, reg.Slug, "skill", "subject", tc.headers...)
			requires, _ := detailRequires(body)
			requiredBy, _ := detailRequiredBy(body)
			want := []string{"source-a/command/legacy"}
			wantCount := 1
			if tc.optedIn {
				want = append(want, "source-a/invented-app/mod/scoped")
				wantCount = 3
			}
			if len(requires) != wantCount || !slices.Equal(relations(requiredBy), want) {
				t.Fatalf("requires = %v, required_by = %v", requires, requiredBy)
			}
			for i, coordinate := range want {
				entry := requires[i].(map[string]any)
				if got := relations([]any{entry["resolved"]}); got[0] != coordinate {
					t.Fatalf("requires[%d] = %v, want resolved %s", i, entry, coordinate)
				}
			}
			if tc.optedIn {
				hidden := requires[2].(map[string]any)
				if hidden["name"] != "hidden" || hidden["resolved"] != nil {
					t.Fatalf("hidden prerequisite = %v, want unresolved", hidden)
				}
			}
		})
	}
}

// spec: marketplace-api/indexed-revision-lists-its-prerequisites
// spec: marketplace-api/unhinted-prerequisite-resolves-in-the-same-registry
// spec: marketplace-api/indexed-revision-without-prerequisites-returns-an-empty-list
// spec: marketplace-api/unindexed-revision-omits-prerequisites
func TestResourceDetailRequires(t *testing.T) {
	f := newRequiresFixture(t)
	reg := f.addRegistry(t, "src-a", "source-a", true, ".agents")
	f.seed(t, reg, "skill", "helper", "[]", ".agents/skills/helper/SKILL.md", true)
	requiresJSON := `[{"kind":"skill","name":"helper"},{"kind":"command","name":"missing"}]`
	f.seed(t, reg, "skill", "parent", requiresJSON, ".agents/skills/parent/SKILL.md", true)
	f.seed(t, reg, "skill", "plain", "[]", ".agents/skills/plain/SKILL.md", true)
	f.seed(t, reg, "skill", "legacy", "", ".agents/skills/legacy/SKILL.md", true)

	body := f.detail(t, "source-a", "skill", "parent")
	list, present := detailRelation(t, body, "requires")
	if !present || len(list) != 2 {
		t.Fatalf("requires = %v, want two entries", body["requires"])
	}
	first, _ := list[0].(map[string]any)
	if first["kind"] != "skill" || first["name"] != "helper" {
		t.Fatalf("requires[0] = %v", first)
	}
	resolved, ok := first["resolved"].(map[string]any)
	if !ok || resolved["registry"] != "source-a" || resolved["kind"] != "skill" || resolved["name"] != "helper" {
		t.Fatalf("resolved = %v", first["resolved"])
	}
	second, _ := list[1].(map[string]any)
	if _, ok := second["resolved"]; ok {
		t.Fatalf("unresolved entry carried resolved: %v", second)
	}

	plain := f.detail(t, "source-a", "skill", "plain")
	if list, present := detailRelation(t, plain, "requires"); !present || len(list) != 0 {
		t.Fatalf("indexed-empty requires = %v present %v", plain["requires"], present)
	}
	legacy := f.detail(t, "source-a", "skill", "legacy")
	if _, present := detailRelation(t, legacy, "requires"); present {
		t.Fatalf("unindexed revision carried requires: %v", legacy["requires"])
	}
}

// spec: marketplace-api/exact-place-revision-returns-its-stored-declarations
// spec: marketplace-api/exact-historical-place-revision-does-not-use-the-current-head
// spec: marketplace-api/exact-place-indexed-empty-and-unknown-prerequisites-stay-distinct
// spec: marketplace-api/ineligible-exact-place-revision-does-not-expose-prerequisites
// spec: marketplace-api/invalid-exact-place-declarations-are-refused
func TestExactPlaceRevisionPrerequisites(t *testing.T) {
	f := newRequiresFixture(t)
	reg := f.addRegistry(t, "src-a", "source-a", true, "profiles")
	oldRequires := `[{"kind":"invented-app/mod","name":"old-mod"}]`
	newRequires := `[{"kind":"invented-app/mod","name":"new-mod"}]`
	old := f.seed(t, reg, "invented-app/layout", "sample", oldRequires, "profiles/sample", true)
	f.seed(t, reg, "invented-app/layout", "sample", newRequires, "profiles/sample", true)

	status, body := f.exactRevision(t, reg.Slug, old.Coordinate.Kind, old.Coordinate.Name, string(old.ContentDigest), TargetProfilePlaceFeature)
	if status != http.StatusOK {
		t.Fatalf("historical exact Place revision status = %d", status)
	}
	requires, present := detailRequires(body)
	if !present || len(requires) != 1 {
		t.Fatalf("historical exact requires = %v", body["requires"])
	}
	entry, _ := requires[0].(map[string]any)
	if entry["kind"] != "invented-app/mod" || entry["name"] != "old-mod" || len(entry) != 2 {
		t.Fatalf("historical exact prerequisite = %v; want kind/name only from the old revision", entry)
	}
	if _, ok := body["required_by"]; ok {
		t.Fatalf("exact Place revision carried required_by: %v", body["required_by"])
	}
	ordinary := f.seed(t, reg, "skill", "ordinary", "[]", ".agents/skills/ordinary/SKILL.md", true)
	ordinaryStatus, ordinaryExact := f.exactRevision(t, reg.Slug, "skill", "ordinary", string(ordinary.ContentDigest), TargetProfilePlaceFeature)
	if ordinaryStatus != http.StatusOK {
		t.Fatalf("ordinary exact status = %d, want 200", ordinaryStatus)
	}
	if entries, ok := ordinaryExact["requires"].([]any); !ok || len(entries) != 0 {
		t.Fatalf("ordinary exact revision requires = %v, want [] even with Place opt-in", ordinaryExact["requires"])
	}
	unoptedStatus, unopted := f.exactRevision(t, reg.Slug, old.Coordinate.Kind, old.Coordinate.Name, string(old.ContentDigest))
	if unoptedStatus != http.StatusBadRequest {
		t.Fatalf("unopted exact Place status = %d, want 400", unoptedStatus)
	}
	if _, ok := unopted["requires"]; ok {
		t.Fatalf("unopted exact Place revision carried requires: %v", unopted["requires"])
	}

	empty := f.seed(t, reg, "invented-app/mod", "empty", "[]", "profiles/empty", true)
	emptyStatus, emptyBody := f.exactRevision(t, reg.Slug, empty.Coordinate.Kind, empty.Coordinate.Name, string(empty.ContentDigest), TargetProfilePlaceFeature)
	if emptyStatus != http.StatusOK {
		t.Fatalf("known-empty exact Place status = %d, want 200", emptyStatus)
	}
	if requires, present := detailRequires(emptyBody); !present || requires == nil || len(requires) != 0 {
		t.Fatalf("indexed-empty exact requires = %v, present %v", emptyBody["requires"], present)
	}
	for i, value := range []string{"", "null"} {
		unknown := f.seed(t, reg, "invented-app/layout", fmt.Sprintf("unknown-%d", i), value, "profiles/unknown", true)
		unknownStatus, unknownBody := f.exactRevision(t, reg.Slug, unknown.Coordinate.Kind, unknown.Coordinate.Name, string(unknown.ContentDigest), TargetProfilePlaceFeature)
		if unknownStatus != http.StatusOK {
			t.Fatalf("unknown exact Place status = %d, want 200", unknownStatus)
		}
		if _, present := detailRequires(unknownBody); present {
			t.Fatalf("unknown exact prerequisites %q were exposed: %v", value, unknownBody["requires"])
		}
	}

	unavailable := f.seed(t, reg, "invented-app/layout", "blocked", oldRequires, "profiles/blocked", true)
	current, err := f.meta.GetResourceRevision(context.Background(), unavailable.Coordinate, unavailable.ContentDigest)
	if err != nil {
		t.Fatal(err)
	}
	rejected := current.Assessment
	rejected.Decision = store.AssessmentDecisionReject
	rejected.AssessmentDigest = ""
	rejected, err = store.FinalizeResourceAssessment(rejected)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.meta.PutResourceAssessment(context.Background(), rejected); err != nil {
		t.Fatal(err)
	}
	if err := f.meta.SetCurrentResourceAssessment(context.Background(), rejected); err != nil {
		t.Fatal(err)
	}
	blockedStatus, blockedBody := f.exactRevision(t, reg.Slug, unavailable.Coordinate.Kind, unavailable.Coordinate.Name, string(unavailable.ContentDigest), TargetProfilePlaceFeature)
	if blockedStatus != http.StatusOK {
		t.Fatalf("blocked Place exact status = %d, want 200", blockedStatus)
	}
	if _, ok := blockedBody["requires"]; ok {
		t.Fatalf("unavailable Place revision carried requires: %v", blockedBody["requires"])
	}

	for i, invalid := range []string{
		`[{"kind":"invented-app/mod","name":"other","registry":"source-a"}]`,
		`[{"kind":"invented-app/mod","name":"other","path":"profiles"}]`,
		`[{"kind":"another-app/mod","name":"other"}]`,
		`[{"kind":"invented-app/layout","name":"invalid-3"}]`,
		`not-json`,
	} {
		name := fmt.Sprintf("invalid-%d", i)
		revision := f.seed(t, reg, "invented-app/layout", name, invalid, "profiles/"+name, true)
		status, _ := f.exactRevision(t, reg.Slug, revision.Coordinate.Kind, name, string(revision.ContentDigest), TargetProfilePlaceFeature)
		if status != http.StatusInternalServerError {
			t.Fatalf("invalid exact Place declaration %d status = %d, want 500", i, status)
		}
	}
}

// spec: marketplace-api/registry-hint-resolves-by-slug-within-the-same-marketplace
// spec: marketplace-api/hidden-or-missing-target-is-unresolved
func TestResourceDetailRequiresRegistryHintAndHidden(t *testing.T) {
	f := newRequiresFixture(t)
	regA := f.addRegistry(t, "src-a", "source-a", true, ".agents")
	regB := f.addRegistry(t, "src-b", "source-b", true, ".agents")
	f.seed(t, regB, "skill", "target", "[]", ".agents/skills/target/SKILL.md", true)
	// The hidden target has a current occurrence but no assessment, so its own
	// detail request fails identically to a missing one.
	f.seed(t, regB, "skill", "hidden-target", "[]", ".agents/skills/hidden/SKILL.md", false)
	requiresJSON := `[{"kind":"skill","name":"target","registry":"source-b"},{"kind":"skill","name":"hidden-target","registry":"src-b"},{"kind":"skill","name":"ghost","registry":"source-b"}]`
	f.seed(t, regA, "skill", "parent", requiresJSON, ".agents/skills/parent/SKILL.md", true)

	body := f.detail(t, "source-a", "skill", "parent")
	list, present := detailRelation(t, body, "requires")
	if !present || len(list) != 3 {
		t.Fatalf("requires = %v", body["requires"])
	}
	first, _ := list[0].(map[string]any)
	resolved, ok := first["resolved"].(map[string]any)
	if !ok || resolved["registry"] != "source-b" || resolved["name"] != "target" {
		t.Fatalf("registry-hint resolved = %v", first["resolved"])
	}
	hidden, _ := list[1].(map[string]any)
	missing, _ := list[2].(map[string]any)
	if _, ok := hidden["resolved"]; ok {
		t.Fatalf("hidden target resolved: %v", hidden)
	}
	if _, ok := missing["resolved"]; ok {
		t.Fatalf("missing target resolved: %v", missing)
	}
	// Hidden and missing are indistinguishable: only the echoed hints differ.
	if len(hidden) != len(missing) {
		t.Fatalf("hidden entry shape differs from missing: %v vs %v", hidden, missing)
	}
}

// spec: marketplace-api/same-registry-dependent-is-listed
// spec: marketplace-api/visible-unindexed-candidate-makes-dependents-unknown
// spec: marketplace-api/hidden-or-unlisted-unindexed-revisions-do-not-affect-completeness
// spec: marketplace-api/resource-without-dependents-returns-an-empty-list
func TestResourceDetailRequiredBy(t *testing.T) {
	f := newRequiresFixture(t)
	regA := f.addRegistry(t, "src-a", "source-a", true, ".agents")
	regB := f.addRegistry(t, "src-b", "source-b", true, ".agents")
	regHidden := f.addRegistry(t, "src-h", "hidden-reg", false, ".agents")
	f.seed(t, regA, "skill", "target", "[]", ".agents/skills/target/SKILL.md", true)
	dep := `[{"kind":"skill","name":"target"}]`
	depOther := `[{"kind":"skill","name":"target","registry":"source-a"}]`
	f.seed(t, regA, "skill", "parent", dep, ".agents/skills/parent/SKILL.md", true)
	f.seed(t, regB, "skill", "other-parent", depOther, ".agents/skills/other/SKILL.md", true)
	// A hidden dependent and an unlisted other-registry dependent are not listed.
	f.seed(t, regA, "skill", "hidden-parent", dep, ".agents/skills/hidden/SKILL.md", false)
	f.seed(t, regHidden, "skill", "unlisted-parent", depOther, ".agents/skills/u/SKILL.md", true)
	// Unindexed revisions that are hidden or unlisted do not suppress completeness.
	f.seed(t, regA, "skill", "hidden-unindexed", "", ".agents/skills/hu/SKILL.md", false)
	f.seed(t, regHidden, "skill", "unlisted-unindexed", "", ".agents/skills/uu/SKILL.md", true)
	f.seed(t, regB, "skill", "lonely", "[]", ".agents/skills/lonely/SKILL.md", true)

	body := f.detail(t, "source-a", "skill", "target")
	list, present := detailRelation(t, body, "required_by")
	if !present {
		t.Fatalf("required_by omitted: %v", body)
	}
	got := relations(list)
	want := []string{"source-a/skill/parent", "source-b/skill/other-parent"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("required_by = %v, want %v", got, want)
	}

	lonely := f.detail(t, "source-b", "skill", "lonely")
	if list, present := detailRelation(t, lonely, "required_by"); !present || len(list) != 0 {
		t.Fatalf("lonely required_by = %v present %v", lonely["required_by"], present)
	}

	// A visible unindexed in-scope revision makes dependents unknown.
	f.seed(t, regA, "skill", "visible-unindexed", "", ".agents/skills/vu/SKILL.md", true)
	body = f.detail(t, "source-a", "skill", "target")
	if _, present := detailRelation(t, body, "required_by"); present {
		t.Fatalf("required_by present despite visible unindexed revision: %v", body["required_by"])
	}
}

func (f requiresFixture) revisionDetail(t *testing.T, slug, kind, name string, digest store.RevisionDigest) map[string]any {
	t.Helper()
	resp := mustGet(t, f.public.URL+"/api/v1/resources/"+slug+"/"+kind+"/"+name+"/revisions/"+string(digest))
	body := mustRead(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("revision detail %s/%s/%s@%s status %d: %s", slug, kind, name, digest, resp.StatusCode, body)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatalf("revision detail body: %v", err)
	}
	return decoded
}

// spec: marketplace-api/revision-detail-lists-its-indexed-prerequisites
func TestRevisionDetailRequires(t *testing.T) {
	f := newRequiresFixture(t)
	reg := f.addRegistry(t, "src-a", "source-a", true, ".agents")
	f.seed(t, reg, "skill", "helper-v1", "[]", ".agents/skills/helper-v1/SKILL.md", true)
	f.seed(t, reg, "skill", "helper-v2", "[]", ".agents/skills/helper-v2/SKILL.md", true)

	historical := f.seed(t, reg, "skill", "parent", `[{"kind":"skill","name":"helper-v1"},{"kind":"skill","name":"missing"}]`, ".agents/skills/parent/SKILL.md", true)
	latest := f.seed(t, reg, "skill", "parent", `[{"kind":"skill","name":"helper-v2"}]`, ".agents/skills/parent/SKILL.md", true)
	unindexed := f.seed(t, reg, "skill", "legacy", "", ".agents/skills/legacy/SKILL.md", true)
	empty := f.seed(t, reg, "skill", "standalone", "[]", ".agents/skills/standalone/SKILL.md", true)

	histBody := f.revisionDetail(t, "source-a", "skill", "parent", historical.ContentDigest)
	histReqs, present := detailRelation(t, histBody, "requires")
	if !present || len(histReqs) != 2 {
		t.Fatalf("historical revision requires = %v present %v", histBody["requires"], present)
	}
	first := histReqs[0].(map[string]any)
	if first["name"] != "helper-v1" || first["resolved"] == nil {
		t.Fatalf("first historical prerequisite = %v", first)
	}
	if second := histReqs[1].(map[string]any); second["name"] != "missing" || second["resolved"] != nil {
		t.Fatalf("second historical prerequisite = %v", second)
	}

	latestBody := f.revisionDetail(t, "source-a", "skill", "parent", latest.ContentDigest)
	latestReqs, present := detailRelation(t, latestBody, "requires")
	if !present || len(latestReqs) != 1 || latestReqs[0].(map[string]any)["name"] != "helper-v2" {
		t.Fatalf("latest revision requires = %v present %v", latestBody["requires"], present)
	}

	unindexedBody := f.revisionDetail(t, "source-a", "skill", "legacy", unindexed.ContentDigest)
	if _, present := detailRelation(t, unindexedBody, "requires"); present {
		t.Fatalf("unindexed revision carried requires: %v", unindexedBody["requires"])
	}

	emptyBody := f.revisionDetail(t, "source-a", "skill", "standalone", empty.ContentDigest)
	if list, present := detailRelation(t, emptyBody, "requires"); !present || len(list) != 0 {
		t.Fatalf("empty revision requires = %v present %v", emptyBody["requires"], present)
	}
}

// spec: marketplace-api/revision-detail-lists-its-current-head-dependents
func TestRevisionDetailRequiredBy(t *testing.T) {
	f := newRequiresFixture(t)
	ctx := context.Background()
	regA := f.addRegistry(t, "src-a", "source-a", true, ".agents")
	regB := f.addRegistry(t, "src-b", "source-b", true, ".agents")

	latest := f.seed(t, regA, "skill", "target", "[]", ".agents/skills/target/SKILL.md", true)
	f.seed(t, regA, "skill", "parent", `[{"kind":"skill","name":"target"}]`, ".agents/skills/parent/SKILL.md", true)
	f.seed(t, regB, "skill", "other-parent", `[{"kind":"skill","name":"target","registry":"source-a"}]`, ".agents/skills/other/SKILL.md", true)

	// Seed a historical revision in a prior registry occurrence without moving the current head.
	historical := store.ResourceRevision{
		Coordinate:    store.ResourceCoordinate{Marketplace: f.mpID, Registry: regA.ID, Kind: "skill", Name: "target"},
		ContentDigest: requiresDigest("starget-v1"),
		License:       "MIT",
		Requires:      "[]",
	}
	if err := f.meta.PutResourceRevision(ctx, historical); err != nil {
		t.Fatal(err)
	}
	priorCommit := fmt.Sprintf("%x", sha256.Sum256([]byte("prior-commit-"+string(regA.ID))))[:40]
	priorManifest := requiresStableDigest("prior-manifest-" + string(regA.ID))
	if err := f.meta.PutRegistryOccurrence(ctx, store.RegistryOccurrence{
		RegistryID: regA.ID, Ref: regA.Ref, Roots: regA.Roots, Commit: priorCommit,
		RegistryRevisionManifestDigest: priorManifest, Acquisition: regA.Acquisition,
		OccurredAt: time.Now().UTC().Add(-time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.meta.PutResourceOccurrence(ctx, store.ResourceOccurrence{
		Coordinate: historical.Coordinate, ContentDigest: historical.ContentDigest, Commit: priorCommit,
		ManifestDigest: priorManifest, SourcePath: ".agents/skills/target/SKILL.md",
	}); err != nil {
		t.Fatal(err)
	}
	histAssessment, err := store.FinalizeResourceAssessment(store.ResourceAssessment{
		Coordinate: historical.Coordinate, ContentDigest: historical.ContentDigest, AnalyzerVersion: "1.0.0",
		PolicyDigest:             store.PolicyDigest(requiresDigest("ptarget-v1")),
		Decision:                 store.AssessmentDecisionAllow,
		InspectionManifestDigest: requiresDigest("itarget-v1"), AssessedAt: time.Now().UTC().Add(-time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.meta.PutResourceAssessment(ctx, histAssessment); err != nil {
		t.Fatal(err)
	}
	if err := f.meta.SetCurrentResourceAssessment(ctx, histAssessment); err != nil {
		t.Fatal(err)
	}

	for _, rev := range []store.ResourceRevision{historical, latest} {
		body := f.revisionDetail(t, "source-a", "skill", "target", rev.ContentDigest)
		list, present := detailRelation(t, body, "required_by")
		if !present {
			t.Fatalf("revision %s omitted required_by: %v", rev.ContentDigest, body)
		}
		got := relations(list)
		want := []string{"source-a/skill/parent", "source-b/skill/other-parent"}
		if !slices.Equal(got, want) {
			t.Fatalf("revision %s required_by = %v, want %v", rev.ContentDigest, got, want)
		}
	}

	// A revision whose resource has no current-head occurrence must not list dependents,
	// because prerequisites only resolve to targets with a current-head occurrence.
	removed := store.ResourceRevision{
		Coordinate:    store.ResourceCoordinate{Marketplace: f.mpID, Registry: regA.ID, Kind: "skill", Name: "removed"},
		ContentDigest: requiresDigest("sremoved-v1"),
		License:       "MIT",
		Requires:      "[]",
	}
	if err := f.meta.PutResourceRevision(ctx, removed); err != nil {
		t.Fatal(err)
	}
	if err := f.meta.PutResourceOccurrence(ctx, store.ResourceOccurrence{
		Coordinate: removed.Coordinate, ContentDigest: removed.ContentDigest, Commit: priorCommit,
		ManifestDigest: priorManifest, SourcePath: ".agents/skills/removed/SKILL.md",
	}); err != nil {
		t.Fatal(err)
	}
	removedAssessment, err := store.FinalizeResourceAssessment(store.ResourceAssessment{
		Coordinate: removed.Coordinate, ContentDigest: removed.ContentDigest, AnalyzerVersion: "1.0.0",
		PolicyDigest:             store.PolicyDigest(requiresDigest("premoved-v1")),
		Decision:                 store.AssessmentDecisionAllow,
		InspectionManifestDigest: requiresDigest("iremoved-v1"), AssessedAt: time.Now().UTC().Add(-time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.meta.PutResourceAssessment(ctx, removedAssessment); err != nil {
		t.Fatal(err)
	}
	if err := f.meta.SetCurrentResourceAssessment(ctx, removedAssessment); err != nil {
		t.Fatal(err)
	}
	f.seed(t, regA, "skill", "dangling-parent", `[{"kind":"skill","name":"removed"}]`, ".agents/skills/dangling/SKILL.md", true)
	removedBody := f.revisionDetail(t, "source-a", "skill", "removed", removed.ContentDigest)
	if list, present := detailRelation(t, removedBody, "required_by"); !present || len(list) != 0 {
		t.Fatalf("removed resource revision required_by = %v present %v, want empty array", removedBody["required_by"], present)
	}

	// A visible unindexed in-scope revision makes dependents unknown on revision-by-digest responses too.
	f.seed(t, regA, "skill", "visible-unindexed", "", ".agents/skills/vu/SKILL.md", true)
	histBody := f.revisionDetail(t, "source-a", "skill", "target", historical.ContentDigest)
	if _, present := detailRelation(t, histBody, "required_by"); present {
		t.Fatalf("revision required_by present despite visible unindexed revision: %v", histBody["required_by"])
	}
}

// spec: marketplace-api/search-and-revision-responses-are-unchanged
func TestOtherResourceResponsesDoNotCarryRelations(t *testing.T) {
	f := newRequiresFixture(t)
	reg := f.addRegistry(t, "src-a", "source-a", true, ".agents")
	f.seed(t, reg, "skill", "helper", "[]", ".agents/skills/helper/SKILL.md", true)
	f.seed(t, reg, "skill", "parent", `[{"kind":"skill","name":"helper"}]`, ".agents/skills/parent/SKILL.md", true)

	for _, url := range []string{
		"/api/v1/search?query=parent",
		"/api/v1/resources/source-a/skill/parent/revisions",
	} {
		resp := mustGet(t, f.public.URL+url)
		body := mustRead(t, resp)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s status %d: %s", url, resp.StatusCode, body)
		}
		if strings.Contains(body, `"requires"`) || strings.Contains(body, `"required_by"`) {
			t.Fatalf("%s carried relation fields: %s", url, body)
		}
	}
}
