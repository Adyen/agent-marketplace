package remedy

import (
	"testing"
)

// spec: command-error-output/coded-errors-print-code-specific-guidance
func TestLowerFirstPreservesUTF8(t *testing.T) {
	if got := lowerFirst("Ändern"); got != "ändern" {
		t.Fatalf("lowerFirst() = %q, want %q", got, "ändern")
	}
}
