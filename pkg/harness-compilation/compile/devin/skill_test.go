package devin

import (
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"testing"
)

// wantDiag is one expected diagnostic identity. Messages are asserted only
// where the exact wording is part of the contract.
type wantDiag struct {
	code     string
	severity diag.Severity
}

func gotDiags(t *testing.T, diagnostics []diag.Diagnostic) []wantDiag {
	t.Helper()
	got := make([]wantDiag, 0, len(diagnostics))
	for _, d := range diagnostics {
		got = append(got, wantDiag{code: d.Code, severity: d.Severity})
	}
	return got
}
