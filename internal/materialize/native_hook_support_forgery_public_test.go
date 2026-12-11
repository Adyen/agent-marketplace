package materialize

import (
	hcc "github.com/Adyen/agent-marketplace/pkg/harness-compilation"
	"strings"
	"testing"
)

// spec: hook-resources/portable-admission-retains-native-hook-support-boundaries
func TestPortableWindsurfSupportNominationsStayBounded(t *testing.T) {
	digest := strings.Repeat("a", 64)
	key := "forged-" + digest
	for _, refused := range []portableNomination{
		{target: hcc.TargetWindsurf, entry: "hook-support", disk: "hook-support", tree: true},
		{target: hcc.TargetWindsurf, entry: "hook-support/" + key, disk: "hook-support/" + key, tree: true},
		{target: hcc.TargetWindsurf, entry: "hook-support/" + key + "/audit", disk: "hook-support/" + key + "/audit", tree: true},
		{target: hcc.TargetWindsurf, entry: "hook-support/forged-short/audit/x.sh", disk: "hook-support/forged-short/audit/x.sh"},
		{target: hcc.TargetWindsurf, entry: "hook-support/forged-" + strings.Repeat("A", 64) + "/audit/x.sh", disk: "hook-support/forged-" + strings.Repeat("A", 64) + "/audit/x.sh"},
		{target: hcc.TargetWindsurf, entry: "other/" + key + "/audit/x.sh", disk: "other/" + key + "/audit/x.sh"},
		{target: hcc.TargetWindsurf, entry: ".devin/hooks.json", disk: ".devin/hooks.json"},
	} {
		t.Run(refused.entry, func(t *testing.T) {
			repo, home := runNativePortableControl(t, hcc.TargetWindsurf, false)
			for _, dryRun := range []bool{false, true} {
				assertPortableNominationRefused(t, repo, home, refused, dryRun)
			}
		})
	}
}
