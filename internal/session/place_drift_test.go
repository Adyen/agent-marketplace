package session

import (
	"context"
	"strings"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/lifecycle"
	"github.com/Adyen/agent-marketplace/internal/materialize"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	"github.com/Adyen/agent-marketplace/internal/targetprofile"
)

// spec: tui-navigation/full-width-adapter-detail-drift-triggered-sync-and-trust-remediation-in-tui
func TestMergePlaceDriftCountsAdaptersOnce(t *testing.T) {
	report := materialize.DriftReport{
		Missing: []materialize.DriftItem{{Name: "skill/review", Reason: materialize.DriftMissing}},
	}
	check := pipeline.PlaceCheckResult{
		Pending:    []targetprofile.Identity{{TargetID: "pending-app"}},
		Drift:      []string{"herdr-app", "plan-app"},
		Actionable: []string{"herdr-app", "plan-app"},
	}
	view := pipeline.DeployedPlaceView{
		Packages: []pipeline.PlaceStatusRow{
			{TargetID: "herdr-app", Kind: "herdr-app/mod", Name: "a", Drift: []string{"mods/a/main.js"}},
			{TargetID: "herdr-app", Kind: "herdr-app/mod", Name: "b", Drift: []string{"mods/b/main.js"}},
			{TargetID: "quiet-app", Kind: "quiet-app/mod", Name: "c"},
		},
		Collisions: []pipeline.PlaceCollision{{TargetID: "collide-app", Kind: "collide-app/mod", Name: "x"}},
	}
	merged := mergePlaceDrift(report, check, view)

	var missing, broken []string
	for _, item := range merged.Missing {
		missing = append(missing, item.Name)
	}
	for _, item := range merged.Broken {
		broken = append(broken, item.Name)
	}
	if strings.Join(missing, ",") != "skill/review,place:plan-app" {
		t.Fatalf("missing items = %v, want skill/review plus one adapter-scoped plan-app entry; a file-drifted adapter must not count as syncable", missing)
	}
	if strings.Join(broken, ",") != "place:herdr-app,place:collide-app" {
		t.Fatalf("broken items = %v, want the file-drifted and collision adapters; pending trust must not count as drift", broken)
	}
	for _, item := range append(merged.Missing[1:], merged.Broken...) {
		if !strings.HasPrefix(item.Name, "place:") || strings.Contains(item.Name, "/") {
			t.Fatalf("adapter drift identity %q could alias a harness resource key", item.Name)
		}
	}
	if merged.SyncableCount() != 2 {
		t.Fatalf("SyncableCount = %d, want skill/review plus plan-app pending plan only", merged.SyncableCount())
	}

	for _, tc := range []struct {
		name       string
		check      pipeline.PlaceCheckResult
		wantMiss   string
		wantBroken string
		wantCount  int
	}{
		{
			name: "refusal-only",
			check: pipeline.PlaceCheckResult{
				Drift: []string{"refused-app"}, AggregateRefused: []string{"refused-app"},
			},
			wantMiss: "skill/review", wantBroken: "place:refused-app", wantCount: 1,
		},
		{
			name: "mixed actionable and refusal",
			check: pipeline.PlaceCheckResult{
				Drift: []string{"mixed-app"}, Actionable: []string{"mixed-app"},
				AggregateRefused: []string{"mixed-app"},
			},
			wantMiss: "skill/review,place:mixed-app", wantCount: 2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			merged := mergePlaceDrift(report, tc.check, pipeline.DeployedPlaceView{})
			var missing, broken []string
			for _, item := range merged.Missing {
				missing = append(missing, item.Name)
			}
			for _, item := range merged.Broken {
				broken = append(broken, item.Name)
			}
			if strings.Join(missing, ",") != tc.wantMiss {
				t.Fatalf("missing items = %v, want %s", missing, tc.wantMiss)
			}
			if strings.Join(broken, ",") != tc.wantBroken {
				t.Fatalf("broken items = %v, want %s", broken, tc.wantBroken)
			}
			if merged.SyncableCount() != tc.wantCount {
				t.Fatalf("SyncableCount = %d, want %d", merged.SyncableCount(), tc.wantCount)
			}
		})
	}
}

// spec: tui-navigation/full-width-adapter-detail-drift-triggered-sync-and-trust-remediation-in-tui
func TestRuntimeDependencyLifecycleEnablesPlaceSync(t *testing.T) {
	realPrepare, realSync := PrepareTUILocks, RunTUIExactSync
	t.Cleanup(func() { PrepareTUILocks, RunTUIExactSync = realPrepare, realSync })
	PrepareTUILocks = func(context.Context, string, string, lifecycle.LockMode) (lifecycle.ExactLockLeaseFunc, error) {
		return func(context.Context) (func(), error) { return func() {}, nil }, nil
	}
	var options pipeline.ResolveOptions
	RunTUIExactSync = func(_ context.Context, opts pipeline.ResolveOptions) pipeline.SyncResult {
		options = opts
		return pipeline.SyncResult{}
	}
	if _, err := RuntimeDependencyLifecycle(context.Background(), DefaultWorkspace(t.TempDir()), false); err != nil {
		t.Fatalf("RuntimeDependencyLifecycle: %v", err)
	}
	if !options.EnablePlaceSync {
		t.Fatal("interactive dependency sync options do not include adapter (place) sync")
	}
}
