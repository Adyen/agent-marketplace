package materialize

import (
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
)

func hasErrorDiagnostics(diagnostics []diag.Diagnostic) bool { return diag.HasErrors(diagnostics) }
