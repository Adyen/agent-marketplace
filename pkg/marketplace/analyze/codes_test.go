package analyze

import (
	"strings"
	"testing"
)

// spec: marketplace-api/code-catalog-parity
func TestFindingCodesAreStable(t *testing.T) {
	codes := FindingCodes()
	seen := make(map[string]bool)
	for _, code := range codes {
		if seen[code] {
			t.Fatalf("duplicate finding code %q", code)
		}
		seen[code] = true
		if !strings.HasPrefix(code, "marketplace.find.") {
			t.Errorf("finding code %q does not use marketplace.find. prefix", code)
		}
	}
}
