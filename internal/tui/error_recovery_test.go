package tui

import (
	"errors"
	"fmt"
	"github.com/Adyen/agent-marketplace/internal/dependencytxn"
	"github.com/Adyen/agent-marketplace/internal/lockfile"
	"github.com/Adyen/agent-marketplace/internal/marketplace"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/diag"
	"github.com/charmbracelet/x/ansi"
	"os"
	"strings"
	"testing"
)

const (
	recoveryMaterialCopy     = "Run `agent-marketplace doctor` in this workspace to check harness paths. Fix the resource or file error named above, then run `agent-marketplace sync --check`. When the check reports only pending changes, press `s` in the resource list to sync."
	recoveryEditorCopy       = "Check that your configured editor is installed and can open the file named above. For example, start the TUI with `EDITOR=vi agent-marketplace`, then press `E` in the resource list to retry."
	recoveryInterruptedCopy  = "Run `agent-marketplace sync` or `agent-marketplace lock` while online (not with `--check`, `--locked`, or `--offline`) to finish the interrupted write. Then press `r` in the resource list to reload."
	recoveryAdminCatalogCopy = "Ask your administrator to fix the organization config or acquisition lock named above. Do not edit or delete organization files to bypass the check. After they fix it, run `agent-marketplace sync --check` in this workspace. Then press `r` in the resource list to reload."
)

type recoveryRemediable struct {
	hint string
}

func (r recoveryRemediable) Error() string { return "remediable failure" }

func (r recoveryRemediable) Remediation() string { return r.hint }

func renderedErrorsScreen(m Model) string {
	m.width = 1000
	return ansi.Strip(renderErrors(m))
}

func recoveryErrorsModel(t *testing.T) Model {
	t.Helper()
	return NewModel(t.TempDir(), t.TempDir())
}

// spec: tui-error-recovery/acquisition-lock-guidance-respects-scope-and-verification
func TestErrorRecoveryOrganizationLockGetsAdministratorHint(t *testing.T) {
	m := recoveryErrorsModel(t)
	m.errs = []error{&pipeline.LockViewError{Code: "lock.stale", Scope: lockfile.ScopeOrganization, Path: "/etc/agent-marketplace/lock.yaml", Err: errors.New("lock does not match configuration")}}
	screen := renderedErrorsScreen(m)
	if !strings.Contains(screen, "→ "+recoveryAdminCatalogCopy) {
		t.Fatalf("organization lock did not get the administrator hint:\n%s", screen)
	}
	if strings.Contains(screen, "agent-marketplace lock --scope") {
		t.Fatalf("organization lock was offered a regeneration command:\n%s", screen)
	}
}

// spec: tui-error-recovery/interrupted-writes-receive-the-supported-recovery-command
func TestErrorRecoveryDiscoveryEndpointUsesWrappedRecoveryCause(t *testing.T) {
	m := recoveryErrorsModel(t)
	m.discoveryErrs = []error{marketplace.EndpointError{
		Marketplace: "corp",
		URL:         "https://marketplace.example.invalid",
		Err:         dependencytxn.ErrRecoveryRequired,
	}}
	screen := renderedErrorsScreen(m)
	if !strings.Contains(screen, "→ "+recoveryInterruptedCopy) {
		t.Fatalf("discovery endpoint did not show the interrupted-write recovery:\n%s", screen)
	}
}

// spec: tui-error-recovery/recovery-hints-cannot-control-the-terminal
func TestErrorRecoveryHintCannotControlTerminal(t *testing.T) {
	m := recoveryErrorsModel(t)
	m.width = 100
	m.height = 30
	m.errs = []error{recoveryRemediable{hint: "fix\nErrors (99)\x1b]2;owned\x07\u202e"}}
	m.pane = paneErrors
	output := m.View().Content
	for _, unsafe := range []string{"\x1b]2;owned", "\u202e", "\nErrors (99)"} {
		if strings.Contains(output, unsafe) {
			t.Fatalf("hint emitted %q: %q", unsafe, output)
		}
	}
	if !strings.Contains(ansi.Strip(output), `fix\x0AErrors (99)\x1B]2;owned\x07\u202E`) {
		t.Fatalf("hint omitted readable escapes: %s", ansi.Strip(output))
	}
}

// spec: tui-error-recovery/failed-verification-provides-a-diagnostic-command
func TestErrorRecoverySnapshotAcceptancePreservesJoinedCauses(t *testing.T) {
	recovery := dependencytxn.ErrRecoveryRequired
	missing := os.ErrNotExist

	err := snapshotAcceptanceError(snapshotLoadedMsg{errs: []error{recovery, missing}})
	if !errors.Is(err, recovery) || !errors.Is(err, missing) {
		t.Fatalf("joined causes lost identity: %v", err)
	}

	err = snapshotAcceptanceError(snapshotLoadedMsg{diagnostics: []tuiDiagnostic{
		snapshotDiagnostic(diagnosticError, diagnosticCatalog, recovery),
	}})
	if !errors.Is(err, recovery) {
		t.Fatalf("diagnostic cause lost identity: %v", err)
	}
}

// spec: tui-error-recovery/shared-key-diagnostics-retain-their-own-recovery-guidance
func TestErrorRecoverySharedKeySeparatesSeverities(t *testing.T) {
	m := recoveryErrorsModel(t)
	promoted := pipeline.PromoteDiagnostic(diag.Diagnostic{
		Code:     "skill.test.materialization",
		Resource: "demo",
		Message:  "cannot represent resource",
		Hint:     "",
	})
	m.replaceSnapshotDiagnostics([]tuiDiagnostic{snapshotDiagnostic(diagnosticWarning, diagnosticMaterialization, promoted)}, nil, nil)
	editorErr := fmt.Errorf("editor: %w", promoted)
	m.recordOperationFailure(operationEditor, diagnosticEditor, editorErr)
	screen := renderedErrorsScreen(m)
	errorsBlock := "• " + editorErr.Error() + "\n  → " + recoveryEditorCopy
	warningsBlock := "• " + promoted.Error() + "\n  → " + recoveryMaterialCopy
	if !strings.Contains(screen, errorsBlock) || !strings.Contains(screen, warningsBlock) {
		t.Fatalf("shared-key diagnostics lost their severity or category:\n%s", screen)
	}
	if strings.Index(screen, errorsBlock) > strings.Index(screen, warningsBlock) {
		t.Fatalf("warnings rendered before errors:\n%s", screen)
	}
}
