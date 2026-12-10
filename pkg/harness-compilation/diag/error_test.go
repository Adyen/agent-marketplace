package diag

import (
	"errors"
	"testing"
)

// spec: command-error-output/every-consumer-diagnostic-code-has-guidance
func TestCodedErrorDiagnosticCode(t *testing.T) {
	err := NewCodedError(CodeOwnershipStateCorrupt, SourceRef{File: "ownership.json"}, errors.New("corrupt"))
	if got := err.DiagnosticCode(); got != CodeOwnershipStateCorrupt {
		t.Fatalf("DiagnosticCode() = %q, want %q", got, CodeOwnershipStateCorrupt)
	}
}
