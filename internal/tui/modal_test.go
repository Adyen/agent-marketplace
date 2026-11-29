package tui

import (
	"context"
	"errors"
	"fmt"
	"github.com/charmbracelet/x/ansi"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"

	"github.com/Adyen/agent-marketplace/internal/catalog"
	"github.com/Adyen/agent-marketplace/internal/config"
	"github.com/Adyen/agent-marketplace/internal/pipeline"
	"github.com/Adyen/agent-marketplace/internal/resolver"
	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
)

// helperFlatCursorOnSkill returns a model with cursor on a known skill row.
func helperFlatCursorOnSkill(t *testing.T, r row) Model {
	t.Helper()
	m := NewModel("/repo", "/home")
	m.loading = false
	m.rows = []row{r}
	m.filteredRows = m.rows
	m.rebuildFlatItems()
	for i, it := range m.flatItems {
		if it.Kind == flatArtifact {
			m.cursor = i
			return m
		}
	}
	t.Fatalf("no skill flatItem found")
	return m
}

func TestSpaceOnSkillRowOpensToggleModal(t *testing.T) {
	r := mkRow("code-review", withProject, withRegistry("t.git", "t"))
	m := helperFlatCursorOnSkill(t, r)

	mi, _ := m.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	m = mi.(Model)

	if m.pane != paneToggleModal {
		t.Fatalf("expected pane=paneToggleModal, got %v", m.pane)
	}
	if m.modalSkill.Artifact.Name != "code-review" {
		t.Fatalf("expected modalSkill=code-review, got %q", m.modalSkill.Artifact.Name)
	}
}

func TestSpaceOnOptionalOrganizationMarketplaceCollectionLeafOpensModal(t *testing.T) {
	r := mkRow("collection-leaf", withGlobal)
	r.Artifact.IsMarketplace = true
	r.Artifact.Source = config.Organization
	r.MarketplaceCollectionOnly = true
	r.MarketplaceSelections = map[config.Source]marketplaceSelection{config.Organization: {
		Entry: config.MarketplaceEntry{URL: "https://market.example", Source: config.Organization},
		Pin:   config.MarketplaceResourcePin{RegistrySlug: "tools", Kind: "skill", Name: "collection-leaf"},
	}}
	m := helperFlatCursorOnSkill(t, r)

	mi, _ := m.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	if mi.(Model).pane != paneToggleModal {
		t.Fatal("optional organization collection leaf must offer a user override")
	}
}

func TestSpaceOnMarketplaceCollectionLeafShowsToastNotModal(t *testing.T) {
	r := mkRow("collection-leaf", withProject)
	r.Artifact.IsMarketplace = true
	r.MarketplaceCollectionOnly = true
	m := helperFlatCursorOnSkill(t, r)

	mi, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	m = mi.(Model)

	if m.pane == paneToggleModal {
		t.Fatal("collection-selected Marketplace leaf must bypass modal")
	}
	if cmd == nil {
		t.Fatal("expected a toast cmd for collection-selected Marketplace leaf")
	}
	msg := cmd()
	toast, ok := msg.(toastMsg)
	if !ok {
		t.Fatalf("expected toastMsg, got %T", msg)
	}
	if toast.text != "collection-selected Marketplace items must be toggled through their collection" {
		t.Fatalf("unexpected toast text: %q", toast.text)
	}
}

func TestSpaceOnRequiredMarketplaceCollectionLeafShowsRequiredToast(t *testing.T) {
	r := mkRow("collection-leaf", withRequired, withGlobal)
	r.Artifact.IsMarketplace = true
	r.Artifact.Source = config.Organization
	r.MarketplaceCollectionOnly = true
	m := helperFlatCursorOnSkill(t, r)
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	if cmd == nil || cmd().(toastMsg).text != "required items cannot be toggled" {
		t.Fatal("required collection leaf must report required policy")
	}
}

// spec: tui-interactions/required-resources-and-machine-scope-local-boundaries-remain-enforced
func TestSpaceOnRequiredSkillShowsToastNotModal(t *testing.T) {
	r := mkRow("req-skill", withRequired, withProject)
	m := helperFlatCursorOnSkill(t, r)

	mi, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	m = mi.(Model)
	if m.pane == paneToggleModal {
		t.Fatalf("required skill must bypass modal, got pane=paneToggleModal")
	}
	// Cmd should emit a toast message.
	if cmd == nil {
		t.Fatalf("expected a toast cmd for required skill")
	}
	msg := cmd()
	toast, ok := msg.(toastMsg)
	if !ok {
		t.Fatalf("expected toastMsg, got %T", msg)
	}
	if toast.text != "required items cannot be toggled" {
		t.Fatalf("unexpected toast text: %q", toast.text)
	}
}

func TestRenderToggleModalShowsPerScopeState(t *testing.T) {
	r := mkRow("audit", withGlobal, withProject, withExcluded, withRegistry("s.git", "s"))
	m := NewModel("/repo", "/home")
	m.pane = paneToggleModal
	m.modalSkill = r

	out := ansi.Strip(renderToggleModal(m))
	for _, want := range []string{
		"audit",
		"Global",
		"Project",
		"Local",
		"Local exclude",
		"[g]",
		"[p]",
		"[l]",
		"esc cancel",
	} {
		if !contains(out, want) {
			t.Fatalf("modal missing %q in output:\n%s", want, out)
		}
	}
}

// spec: tui-interactions/local-key-disables-and-restores-a-project-committed-resource-locally
func TestSourceFreeProjectSkillCannotBeLocallyExcluded(t *testing.T) {
	for _, r := range []row{mkRow("project", withProject), mkRow("excluded", withExcluded)} {
		t.Run(r.Artifact.Name, func(t *testing.T) {
			m := newViewModel(t, []row{r})
			m.pane = paneToggleModal
			m.modalSkill = r

			out := ansi.Strip(renderToggleModal(m))
			if strings.Contains(out, "[l]") {
				t.Fatalf("source-free row offered a local override:\n%s", out)
			}
			updated, cmd := m.Update(keyPress('l'))
			m = updated.(Model)
			if m.pane != paneToggleModal || cmd == nil {
				t.Fatalf("source-free local override should be refused without closing the modal: pane=%v cmd=%v", m.pane, cmd)
			}
			toast, ok := cmd().(toastMsg)
			if !ok || toast.text != "local overrides require a configured source" {
				t.Fatalf("source-free local override result = %#v, want configured-source explanation", toast)
			}
		})
	}
}

// spec: tui-interactions/local-key-disables-and-restores-a-project-committed-resource-locally
func TestRelativeDirectorySourceKeepsLocalOverride(t *testing.T) {
	r := mkRow("audit", withProject, withRegistry("./registry", "registry"))
	m := newViewModel(t, []row{r})
	m.pane = paneToggleModal
	m.modalSkill = r

	out := ansi.Strip(renderToggleModal(m))
	if !strings.Contains(out, "[l]") || !strings.Contains(out, "disable locally") {
		t.Fatalf("relative directory source lost its local override:\n%s", out)
	}
}

func TestModalGkeyTogglesGlobalByCurrentState(t *testing.T) {
	// Not enabled globally: g should schedule an Add.
	m := NewModel("/repo", "/home")
	m.pane = paneToggleModal
	m.modalSkill = mkRow("audit", withProject)

	mi, cmd := m.Update(tea.KeyPressMsg{Code: 'g', Text: string('g')})
	m = mi.(Model)
	if cmd == nil {
		t.Fatalf("expected a cmd for modal 'g'")
	}
	if m.pane != paneList {
		t.Fatalf("modal should close on action, got pane=%v", m.pane)
	}
}

// spec: tui-interactions/global-key-disables-and-restores-an-optional-organization-default
func TestModalGKeyDisablesAndRestoresOptionalOrganizationDefault(t *testing.T) {
	repoRoot, home := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	userPath, err := config.GlobalConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(userPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userPath, []byte("apiVersion: agent-marketplace/v4\nharnesses: [factory]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := mkRow("review", withGlobal)
	r.Artifact.IsMarketplace = true
	r.Artifact.Source = config.Organization
	r.MarketplaceSelections = map[config.Source]marketplaceSelection{
		config.Organization: {
			Entry: config.MarketplaceEntry{URL: "https://market.example", Source: config.Organization},
			Pin:   config.MarketplaceResourcePin{RegistrySlug: "tools", Kind: "skill", Name: "review"},
		},
	}
	if !r.CanOverrideMarketplace() {
		t.Fatalf("optional organization fixture cannot be overridden: %#v", r.Artifact)
	}

	for _, excluded := range []bool{false, true} {
		r.ExcludedByUser = excluded
		m := NewModel(repoRoot, home)
		m.pane = paneToggleModal
		m.modalSkill = r
		_, cmd := m.Update(keyPress('g'))
		if cmd == nil {
			t.Fatal("global key did not start an organization default toggle")
		}
		written, ok := cmd().(configWrittenMsg)
		if !ok || written.err != nil {
			t.Fatalf("global key result = %#v", written)
		}

		user, err := config.LoadConfigFromPath(userPath)
		if err != nil {
			t.Fatal(err)
		}
		if excluded {
			if len(user.MarketplaceExclusions) != 0 {
				t.Fatalf("restoring the organization default kept user exclusions: %#v", user.MarketplaceExclusions)
			}
		} else if len(user.MarketplaceExclusions) != 1 || user.MarketplaceExclusions[0].Locator != "tools/skill/review" {
			t.Fatalf("global key did not write the user exclusion: %#v", user.MarketplaceExclusions)
		}
	}
	if _, err := os.Stat(config.ProjectConfigPath(repoRoot)); !os.IsNotExist(err) {
		t.Fatalf("global override created or changed project config: %v", err)
	}
}

// spec: tui-interactions/global-key-disables-and-restores-an-optional-organization-default
func TestModalUnsupportedOrganizationScopesRecommendGlobalOverride(t *testing.T) {
	r := mkRow("review", withGlobal)
	r.Artifact.IsMarketplace = true
	r.Artifact.Source = config.Organization
	r.MarketplaceSelections = map[config.Source]marketplaceSelection{
		config.Organization: {
			Entry: config.MarketplaceEntry{URL: "https://market.example", Source: config.Organization},
			Pin:   config.MarketplaceResourcePin{RegistrySlug: "tools", Kind: "skill", Name: "review"},
		},
	}

	for _, key := range []string{"p", "l"} {
		t.Run(key, func(t *testing.T) {
			m := NewModel("/repo", "/home")
			m.pane = paneToggleModal
			m.modalSkill = r

			_, cmd := m.Update(keyPress(rune(key[0])))
			if cmd == nil {
				t.Fatal("unsupported organization scope did not explain the available action")
			}
			msg := cmd()
			toast, ok := msg.(toastMsg)
			if !ok {
				t.Fatalf("unsupported organization scope result = %T, want toastMsg", msg)
			}
			const want = "use [g] to disable or restore this organization default"
			if toast.text != want {
				t.Fatalf("unsupported organization scope toast = %q, want %q", toast.text, want)
			}
		})
	}
}

func TestModalGlobalRepoRelativeSelectionFailsBeforeWrite(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	repoRoot := t.TempDir()
	selected := mkRow("audit", withAvailable, withRegistry("./local-registry", "local"))
	selected.Artifact.Source = config.UserPersonal
	competitor := mkRow("audit", withAvailable, withRegistry("https://example.com/remote.git", "remote"))
	competitor.Artifact.Source = config.RepoCommitted
	m := NewModel(repoRoot, homeDir)
	m.pane = paneToggleModal
	m.modalSkill = selected
	m.rows = []row{selected, competitor}
	m.errs = []error{fmt.Errorf(`skill "audit" is provided by multiple registries`)}

	updated, cmd := m.Update(tea.KeyPressMsg{Code: 'g', Text: string('g')})
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("expected global toggle command")
	}
	msg, ok := cmd().(configWrittenMsg)
	if !ok {
		t.Fatalf("expected configWrittenMsg, got %T", msg)
	}
	var globalRelativeErr *config.GlobalRelativeRegistryError
	if !errors.As(msg.err, &globalRelativeErr) {
		t.Fatalf("expected GlobalRelativeRegistryError, got %v", msg.err)
	}
	globalConfig := filepath.Join(homeDir, ".agents", "config.yaml")
	if _, err := os.Stat(globalConfig); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("global config was created before collision policy failed: %v", err)
	}
	if m.pendingExcludeAction != nil {
		t.Fatal("collision follow-up remained pending after preflight failure")
	}
}

func TestModalLocalCollisionDoesNotScheduleUnsupportedFollowUp(t *testing.T) {
	selected := mkRow("audit", withAvailable, withRegistry("https://example.com/remote.git", "remote"))
	competitor := mkRow("audit", withAvailable, withRegistry("./local-registry", "local"))
	m := NewModel(t.TempDir(), t.TempDir())
	m.pane = paneToggleModal
	m.modalSkill = selected
	m.rows = []row{selected, competitor}
	m.errs = []error{fmt.Errorf(`skill "audit" is provided by multiple registries`)}

	updated, cmd := m.Update(keyPress('l'))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("expected local toggle command")
	}
	if m.pendingExcludeAction != nil {
		t.Fatal("unsupported local collision follow-up was scheduled")
	}
}

func TestModalMarketplaceEnableDoesNotScheduleRegistryCollisionExcludes(t *testing.T) {
	m := NewModel("/repo", "/home")
	m.pane = paneToggleModal
	m.modalSkill = mkRow("audit")
	m.modalSkill.Artifact.Kind = ir.KindSkill
	m.modalSkill.Artifact.IsMarketplace = true
	m.errs = []error{fmt.Errorf(`skill "audit" is provided by multiple registries: marketplace, registry`)}

	mi, cmd := m.Update(tea.KeyPressMsg{Code: 'p', Text: string('p')})
	m = mi.(Model)

	if cmd == nil {
		t.Fatal("expected Marketplace toggle command")
	}
	if m.pendingExcludeAction != nil {
		t.Fatalf("Marketplace toggle scheduled registry collision excludes: %#v", m.pendingExcludeAction)
	}
}

func TestModalPkeyTogglesProject(t *testing.T) {
	m := NewModel("/repo", "/home")
	m.pane = paneToggleModal
	m.modalSkill = mkRow("audit")

	mi, cmd := m.Update(tea.KeyPressMsg{Code: 'p', Text: string('p')})
	m = mi.(Model)
	if cmd == nil {
		t.Fatalf("expected a cmd for modal 'p'")
	}
	if m.pane != paneList {
		t.Fatalf("modal should close on action")
	}
}

func TestModalLkeyTogglesLocal(t *testing.T) {
	m := NewModel("/repo", "/home")
	m.pane = paneToggleModal
	m.modalSkill = mkRow("audit")

	mi, cmd := m.Update(tea.KeyPressMsg{Code: 'l', Text: string('l')})
	m = mi.(Model)
	if cmd == nil {
		t.Fatalf("expected a cmd for modal 'l'")
	}
	if m.pane != paneList {
		t.Fatalf("modal should close on action")
	}
}

// spec: tui-interactions/local-key-disables-and-restores-a-project-committed-resource-locally
func TestModalLKeyDisablesAndRestoresProjectResourceLocally(t *testing.T) {
	repoRoot, home := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	projectPath := config.ProjectConfigPath(repoRoot)
	projectBytes := []byte("apiVersion: agent-marketplace/v4\nharnesses: [factory]\n")
	if err := os.MkdirAll(filepath.Dir(projectPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(projectPath, projectBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	r := mkRow("review", withProject, withRegistry("https://example.invalid/team.git", "team"))
	r.RegistryRef = "main"
	for _, excluded := range []bool{false, true} {
		r.ExcludedLocally = excluded
		m := NewModel(repoRoot, home)
		m.pane = paneToggleModal
		m.modalSkill = r
		updated, cmd := m.Update(keyPress('l'))
		m = updated.(Model)
		if cmd == nil {
			t.Fatal("local key did not start a toggle")
		}
		result, ok := cmd().(configWrittenMsg)
		if !ok || result.err != nil {
			t.Fatalf("local key result = %#v", result)
		}

		localConfig, err := config.LoadLocalConfigFromPath(config.LocalConfigPath(repoRoot))
		if err != nil {
			t.Fatal(err)
		}
		excludedNow := false
		for _, entry := range localConfig.Registries {
			excludedNow = excludedNow || containsString(entry.Skills.Exclude, "review")
		}
		if excluded {
			if excludedNow {
				t.Fatalf("restoring the project resource kept its local exclusion: %#v", localConfig.Registries)
			}
		} else if !excludedNow {
			t.Fatalf("local key did not exclude the project resource: %#v", localConfig.Registries)
		}
		if got, err := os.ReadFile(projectPath); err != nil || string(got) != string(projectBytes) {
			t.Fatalf("local override changed project config: %v\n%s", err, got)
		}
	}
}

// spec: tui-interactions/local-key-disables-and-restores-a-project-committed-resource-locally
func TestProjectMarketplaceLocalKeyKeepsInstallationControls(t *testing.T) {
	r := mkRow("review", withProject)
	r.Artifact.IsMarketplace = true
	r.Artifact.Source = config.RepoCommitted
	r.MarketplaceSelections = map[config.Source]marketplaceSelection{
		config.RepoCommitted: {
			Entry: config.MarketplaceEntry{URL: "https://market.example", Source: config.RepoCommitted},
			Pin:   config.MarketplaceResourcePin{RegistrySlug: "tools", Kind: "skill", Name: "review", Direct: true},
		},
	}
	options := toggleModalActionOptions(r)
	if len(options) != 3 {
		t.Fatalf("project Marketplace pin actions = %d, want the three installation scopes", len(options))
	}
	m := NewModel(t.TempDir(), t.TempDir())
	m.pane = paneToggleModal
	m.modalSkill = r
	out := ansi.Strip(renderToggleModal(m))
	if !strings.Contains(out, "[l]") ||
		!strings.Contains(out, "toggle local installation") ||
		strings.Contains(out, "disable locally") ||
		strings.Contains(out, "Local exclude") ||
		strings.Contains(out, "[e]") {
		t.Fatalf("project Marketplace pin must retain local installation controls without an ineffective exclude:\n%s", out)
	}
}

// spec: tui-interactions/local-key-disables-and-restores-a-project-committed-resource-locally
func TestPluginMemberLocalKeyKeepsOwnerSelectionControl(t *testing.T) {
	r := mkRow("review", withProject, withLocal)
	r.Artifact.PluginPackage = &resolver.PluginPackage{Name: "kit"}
	r.PluginSelectedLocal = true
	m := NewModel(t.TempDir(), t.TempDir())
	m.pane = paneToggleModal
	m.modalSkill = r

	out := ansi.Strip(renderToggleModal(m))
	if !strings.Contains(out, "toggle local") || strings.Contains(out, "disable locally") || strings.Contains(out, "Local exclude") {
		t.Fatalf("plugin member must keep its owner-selection control:\n%s", out)
	}
}

// spec: tui-interactions/required-resources-and-machine-scope-local-boundaries-remain-enforced
func TestMachineScopeLocalKeyDoesNotCreatePersonalLocalExclude(t *testing.T) {
	repoRoot, home := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	r := mkRow("audit", withGlobal, withRegistry("https://example.invalid/team.git", "team"))
	r.RegistryRef = "main"
	r.Artifact.Source = config.UserPersonal
	m := NewModel(repoRoot, home)
	m.pane = paneToggleModal
	m.modalSkill = r

	_, cmd := m.Update(keyPress('l'))
	if cmd == nil {
		t.Fatal("local key did not start the local selection toggle")
	}
	result, ok := cmd().(configWrittenMsg)
	if !ok || result.err != nil {
		t.Fatalf("machine-scope local selection = %#v", result)
	}
	localConfig, err := config.LoadLocalConfigFromPath(config.LocalConfigPath(repoRoot))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range localConfig.Registries {
		if len(entry.Skills.Exclude) > 0 {
			t.Fatalf("machine-scope local key wrote an ineffective exclusion: %#v", localConfig.Registries)
		}
	}
}

func TestModalEKeyDoesNotOfferASeparateExcludeAction(t *testing.T) {
	m := NewModel("/repo", "/home")
	m.pane = paneToggleModal
	m.modalSkill = mkRow("audit", withProject, withRegistry("r.git", "r"))

	mi, cmd := m.Update(tea.KeyPressMsg{Code: 'e', Text: string('e')})
	m = mi.(Model)
	if cmd != nil || m.pane != paneToggleModal {
		t.Fatalf("e must not dispatch a toggle: pane=%v cmd=%v", m.pane, cmd)
	}
}

func TestRenderToggleModalDisablesLocalExcludeForMachineScopeSkill(t *testing.T) {
	r := mkRow("audit", withGlobal)
	r.Artifact.Source = config.UserPersonal

	m := NewModel("/repo", "/home")
	m.pane = paneToggleModal
	m.modalSkill = r

	out := renderToggleModal(m)
	if !contains(out, "[l]") || contains(out, "[e]") {
		t.Fatalf("machine-scope modal must omit local excludes but keep local selection:\n%s", out)
	}
}

func TestOptionalOrganizationMarketplaceCollectionLeafDoesNotOfferDirectInstall(t *testing.T) {
	m := NewModel(t.TempDir(), t.TempDir())
	m.pane = paneToggleModal
	m.modalSkill = mkRow("audit", withGlobal)
	m.modalSkill.Artifact.IsMarketplace = true
	m.modalSkill.Artifact.Source = config.Organization
	m.modalSkill.MarketplaceCollectionOnly = true
	mi, cmd := m.Update(tea.KeyPressMsg{Code: 'g', Text: string('g')})
	if mi.(Model).pane != paneToggleModal || cmd == nil {
		t.Fatal("collection leaf must not offer direct installation")
	}
	if _, ok := cmd().(toastMsg); !ok {
		t.Fatal("expected collection-only explanation")
	}
}

func TestRenderOptionalOrganizationMarketplaceModalShowsOnlyOverrideAction(t *testing.T) {
	m := NewModel(t.TempDir(), t.TempDir())
	m.pane = paneToggleModal
	m.modalSkill = mkRow("audit", withGlobal)
	m.modalSkill.Artifact.IsMarketplace = true
	m.modalSkill.Artifact.Source = config.Organization
	m.modalSkill.MarketplaceSelections = map[config.Source]marketplaceSelection{config.Organization: {
		Entry: config.MarketplaceEntry{URL: "https://market.example", Source: config.Organization},
		Pin:   config.MarketplaceResourcePin{RegistrySlug: "tools", Kind: "skill", Name: "audit"},
	}}
	out := ansi.Strip(renderToggleModal(m))
	if !strings.Contains(out, "User override") || !strings.Contains(out, "disable for me") || strings.Contains(out, "toggle global") || strings.Contains(out, "[e]") {
		t.Fatalf("organization Marketplace modal advertised an ineffective scope action: %s", out)
	}
}

func TestModalEKeyDoesNotExcludeOptionalOrganizationMarketplaceLeaf(t *testing.T) {
	m := NewModel(t.TempDir(), t.TempDir())
	m.pane = paneToggleModal
	m.modalSkill = mkRow("audit", withGlobal)
	m.modalSkill.Artifact.IsMarketplace = true
	m.modalSkill.Artifact.Source = config.Organization
	m.modalSkill.MarketplaceCollectionOnly = true

	mi, cmd := m.Update(tea.KeyPressMsg{Code: 'e', Text: string('e')})
	if mi.(Model).pane != paneToggleModal || cmd != nil {
		t.Fatal("optional organization Marketplace leaf must not offer a separate e action")
	}
}

func TestModalEKeyDoesNotExcludeProjectMarketplacePin(t *testing.T) {
	m := NewModel("/repo", "/home")
	m.pane = paneToggleModal
	m.modalSkill = mkRow("audit", withProject)
	m.modalSkill.Artifact.IsMarketplace = true

	mi, cmd := m.Update(tea.KeyPressMsg{Code: 'e', Text: string('e')})
	m = mi.(Model)

	if m.pane != paneToggleModal || cmd != nil {
		t.Fatalf("project Marketplace pin accepted a separate exclude action: pane=%v cmd=%v", m.pane, cmd)
	}
}

func TestModalEKeyDoesNotExcludeMachineScopeSkill(t *testing.T) {
	m := NewModel("/repo", "/home")
	m.pane = paneToggleModal
	m.modalSkill = mkRow("audit", withGlobal)
	m.modalSkill.Artifact.Source = config.UserPersonal

	mi, cmd := m.Update(tea.KeyPressMsg{Code: 'e', Text: string('e')})
	m = mi.(Model)
	if cmd != nil || m.pane != paneToggleModal {
		t.Fatalf("machine-scope row accepted a separate e action: pane=%v cmd=%v", m.pane, cmd)
	}
}

func TestModalEscCancelsWithoutWrite(t *testing.T) {
	m := NewModel("/repo", "/home")
	m.pane = paneToggleModal
	m.modalSkill = mkRow("audit")

	mi, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m = mi.(Model)
	if m.pane != paneList {
		t.Fatalf("esc should close modal")
	}
	if cmd != nil {
		t.Fatalf("esc must not emit a write cmd")
	}
}

func TestScopedToggleAddsWhenDisabledRemovesWhenEnabled(t *testing.T) {
	// Global disabled → action = enable
	r1 := mkRow("x", withProject)
	act := scopedToggleAction(r1, scopeGlobal)
	if !act.enable {
		t.Fatalf("scopeGlobal on project-only skill should enable")
	}
	if act.disablesResource() {
		t.Fatal("enabling a global selection should not disable the resource")
	}

	r2 := mkRow("x", withGlobal, withProject)
	act = scopedToggleAction(r2, scopeGlobal)
	if act.enable {
		t.Fatalf("scopeGlobal on globally-enabled skill should disable")
	}
	if !act.disablesResource() {
		t.Fatal("removing a global selection should disable the resource")
	}

	// Exclude toggle: if not excluded → add; if excluded → remove.
	r3 := mkRow("x", withProject)
	act = scopedToggleAction(r3, scopeLocalExclude)
	if !act.enable {
		t.Fatalf("scopeLocalExclude on non-excluded skill should add exclude")
	}
	if !act.disablesResource() {
		t.Fatal("adding a local exclusion should disable the resource")
	}

	r4 := mkRow("x", withProject, withExcluded)
	act = scopedToggleAction(r4, scopeLocalExclude)
	if act.enable {
		t.Fatalf("scopeLocalExclude on excluded skill should remove exclude")
	}
	if act.disablesResource() {
		t.Fatal("removing a local exclusion should not disable the resource")
	}
}

func TestScopedToggleActionPopulatesRegistryMetadata(t *testing.T) {
	r := mkRow("audit", withAvailable,
		withRegistry("git@example.com:sec.git", "sec"),
		withRegistryMeta("main", "skills"),
	)

	act := scopedToggleAction(r, scopeProject)
	if act.registryURL != "git@example.com:sec.git" {
		t.Fatalf("expected registryURL=git@example.com:sec.git, got %q", act.registryURL)
	}
	if act.registryRef != "main" {
		t.Fatalf("expected registryRef=main, got %q", act.registryRef)
	}
	if act.registryPath != "skills" {
		t.Fatalf("expected registryPath=skills, got %q", act.registryPath)
	}
}

func TestRunScopedToggleDisablesProjectMarketplacePinWithoutRegistryMutation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	userPath, err := config.GlobalConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(userPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userPath, []byte("apiVersion: agent-marketplace/v4\nharnesses: [factory]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	repoRoot := t.TempDir()
	configPath := config.ProjectConfigPath(repoRoot)
	digest := "sha256:" + strings.Repeat("a", 64)
	pin := config.MarketplaceResourcePin{
		RegistryID: "source-id", RegistrySlug: "source", Kind: "skill", Name: "review", Revision: "v1", Digest: digest,
		Acquisition: config.MarketplaceAcquisitionMirror, InstalledName: "team-review", Direct: true,
	}
	entry := config.MarketplaceEntry{URL: "https://market.example", InstanceID: "market-id", Alias: "public", Source: config.RepoCommitted}
	if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		t.Fatal(err)
	}
	mustWriteFile(t, configPath, []byte("apiVersion: agent-marketplace/v4\nsources:\n  public: {marketplace: https://market.example}\n"))
	pin.Digest = warmMarketplaceSkillPin(t, entry, pin)
	pin.Revision = pin.Digest
	if _, err := pipeline.MutateMarketplaceLayer(context.Background(), repoRoot, repoRoot, configPath, config.RepoCommitted, func(m *pipeline.MarketplaceLayerMutation) error {
		return m.IncludePins(entry, []config.MarketplaceResourcePin{pin})
	}, nil); err != nil {
		t.Fatal(err)
	}
	seeded, err := config.LoadConfigFromPath(configPath)
	if err != nil || len(seeded.Marketplaces) != 1 || len(seeded.Marketplaces[0].Resources) != 1 {
		t.Fatalf("v4 seeded Marketplace selection = %#v, %v", seeded, err)
	}
	r := row{
		Artifact: resolver.ResolvedArtifact{
			Entry:                   catalog.Entry{Kind: ir.KindSkill, Name: "team-review"},
			IsMarketplace:           true,
			MarketplaceURL:          entry.URL,
			MarketplaceInstanceID:   entry.InstanceID,
			MarketplaceRegistryID:   pin.RegistryID,
			MarketplaceResourceName: pin.Name,
			MarketplaceDigest:       pin.Digest,
		},
		EnabledProject: true,
		RegistryURL:    entry.URL,
		MarketplaceSelections: map[config.Source]marketplaceSelection{
			config.RepoCommitted: {Entry: entry, Pin: pin},
		},
		MarketplaceDiscovery: &marketplaceDiscovery{
			Endpoint: entry,
			Item: mpapi.ResourceListItem{
				RegistryID: pin.RegistryID, Kind: pin.Kind, Name: pin.Name,
				Revision: pin.Revision, ContentDigest: pin.Digest, Availability: mpapi.AvailabilityAvailable,
			},
		},
	}
	parent := marketplaceDiscoveryRow("collection", "bundle", mpapi.AvailabilityAvailable)
	parent.MarketplaceDiscovery.Endpoint = entry
	parent.Artifact.Resource = ir.NewCollection("bundle", "", "", []ir.CollectionMember{
		{Name: pin.Name, Kind: ir.KindSkill, Registry: pin.RegistryID, Ref: pin.Digest},
	}, nil, nil, ir.SourceRef{})
	members := collectionMemberRows(parent, []row{r})
	if len(members) != 1 || len(members[0].MarketplaceSelections) == 0 {
		t.Fatalf("collection member did not retain its direct pin data: %#v", members)
	}

	msg := runScopedToggle(repoRoot, scopedToggleAction(members[0], scopeProject))()

	if written, ok := msg.(configWrittenMsg); !ok || written.err != nil {
		t.Fatalf("Marketplace toggle = %#v", msg)
	}
	loaded, err := config.LoadConfigFromPath(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Marketplaces) != 1 || len(loaded.Marketplaces[0].Resources) != 0 {
		t.Fatalf("Marketplace resources after disable = %#v", loaded.Marketplaces)
	}
	if len(loaded.Registries) != 0 {
		t.Fatalf("registries mutated by Marketplace disable: %#v", loaded.Registries)
	}
}

func TestRunScopedToggleExcludesOptionalOrganizationMarketplaceLeaf(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	userPath, err := config.GlobalConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(userPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userPath, []byte("apiVersion: agent-marketplace/v4\nharnesses: [factory]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	entry := config.MarketplaceEntry{URL: "https://market.example", InstanceID: "market-id", Source: config.Organization}
	pin := config.MarketplaceResourcePin{RegistryID: "source-id", RegistrySlug: "source", Kind: "skill", Name: "review"}
	r := row{
		Artifact:      resolver.ResolvedArtifact{Entry: catalog.Entry{Kind: ir.KindSkill, Name: "review"}, Source: config.Organization, IsMarketplace: true},
		EnabledGlobal: true, MarketplaceCollectionOnly: true,
		MarketplaceSelections: map[config.Source]marketplaceSelection{config.Organization: {Entry: entry, Pin: pin}},
	}
	msg := runScopedToggle(t.TempDir(), scopedToggleAction(r, scopeUserExclude))()
	if written, ok := msg.(configWrittenMsg); !ok || written.err != nil {
		t.Fatalf("Marketplace override = %#v", msg)
	}
	user, err := config.LoadConfigFromPath(userPath)
	if err != nil || user == nil || len(user.MarketplaceExclusions) != 1 || user.MarketplaceExclusions[0].Locator != "source/skill/review" {
		t.Fatalf("user Marketplace exclusion = %#v, %v", user, err)
	}
	r.ExcludedByUser = true
	msg = runScopedToggle(t.TempDir(), scopedToggleAction(r, scopeUserExclude))()
	if written, ok := msg.(configWrittenMsg); !ok || written.err != nil {
		t.Fatalf("Marketplace re-enable = %#v", msg)
	}
	user, err = config.LoadConfigFromPath(userPath)
	if err != nil || user == nil || len(user.MarketplaceExclusions) != 0 {
		t.Fatalf("user Marketplace exclusion after re-enable = %#v, %v", user, err)
	}
}

func TestRunScopedToggleStagesUserMarketplaceOverride(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	userPath, err := config.GlobalConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(userPath), 0o700); err != nil {
		t.Fatal(err)
	}
	original := []byte("apiVersion: agent-marketplace/v4\nharnesses: [factory]\n")
	if err := os.WriteFile(userPath, original, 0o600); err != nil {
		t.Fatal(err)
	}
	stageDir := t.TempDir()
	stagePath := filepath.Join(stageDir, "config.yaml")
	if err := os.WriteFile(filepath.Join(stageDir, config.UserConfigShadowMarker), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stagePath, original, 0o600); err != nil {
		t.Fatal(err)
	}
	entry := config.MarketplaceEntry{URL: "https://market.example", Source: config.Organization}
	pin := config.MarketplaceResourcePin{RegistrySlug: "tools", Kind: "skill", Name: "review"}
	r := row{Artifact: resolver.ResolvedArtifact{Entry: catalog.Entry{Kind: ir.KindSkill, Name: "review"}, Source: config.Organization, IsMarketplace: true},
		MarketplaceSelections: map[config.Source]marketplaceSelection{config.Organization: {Entry: entry, Pin: pin}}}
	msg := runScopedToggleAt(t.TempDir(), scopedToggleAction(r, scopeUserExclude), func(path string) (string, error) {
		if path != userPath {
			t.Fatalf("unexpected mapped path: %s", path)
		}
		return stagePath, nil
	})()
	if written, ok := msg.(configWrittenMsg); !ok || written.err != nil {
		t.Fatalf("staged user override = %#v", msg)
	}
	data, err := os.ReadFile(userPath)
	if err != nil || string(data) != string(original) {
		t.Fatalf("user config changed before commit: %s, %v", data, err)
	}
	data, err = os.ReadFile(stagePath)
	if err != nil || !strings.Contains(string(data), "tools/skill/review") {
		t.Fatalf("staged config missing user override: %s, %v", data, err)
	}
}

func TestRunScopedToggleCopiesExactMarketplacePinToLocalScope(t *testing.T) {
	repoRoot := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	userPath, err := config.GlobalConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(userPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userPath, []byte("apiVersion: agent-marketplace/v4\nharnesses: [factory]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repoRoot, ".agents"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.LocalConfigPath(repoRoot), []byte("apiVersion: agent-marketplace/v4\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	digest := "sha256:" + strings.Repeat("b", 64)
	pin := config.MarketplaceResourcePin{
		RegistryID: "source-id", RegistrySlug: "source", Kind: "skill", Name: "review", Revision: "v2", Digest: digest,
		Acquisition: config.MarketplaceAcquisitionMirror, InstalledName: "team-review", Direct: true,
		SelectedBy: config.MarketplaceSelectionsFrom([]config.MarketplaceSelection{{RegistryID: "collections", Name: "bundle", Revision: "v1"}}),
	}
	entry := config.MarketplaceEntry{URL: "https://market.example", InstanceID: "market-id", Alias: "public", Source: config.RepoCommitted}
	pin.Digest = warmMarketplaceSkillPin(t, entry, pin)
	pin.Revision = pin.Digest
	r := row{
		Artifact:       resolver.ResolvedArtifact{Entry: catalog.Entry{Kind: ir.KindSkill, Name: "team-review"}, IsMarketplace: true, Source: config.RepoCommitted},
		EnabledProject: true,
		MarketplaceSelections: map[config.Source]marketplaceSelection{
			config.RepoCommitted: {Entry: entry, Pin: pin},
		},
	}

	msg := runScopedToggle(repoRoot, scopedToggleAction(r, scopeLocal))()

	if written, ok := msg.(configWrittenMsg); !ok || written.err != nil {
		t.Fatalf("Marketplace toggle = %#v", msg)
	}
	loaded, err := config.LoadLocalConfigFromPath(config.LocalConfigPath(repoRoot))
	if err != nil {
		t.Fatal(err)
	}
	if loaded == nil || len(loaded.Marketplaces) != 1 || len(loaded.Marketplaces[0].Resources) != 1 {
		t.Fatalf("local Marketplace config = %#v", loaded)
	}
	got := loaded.Marketplaces[0].Resources[0]
	if got.RegistryID != pin.RegistryID || got.Name != pin.Name || got.InstalledName != pin.InstalledName || got.Revision != pin.Revision || got.Digest != pin.Digest || !got.Direct {
		t.Fatalf("copied Marketplace pin = %#v, want %#v", got, pin)
	}
	if len(got.SelectedBy.List()) != 0 {
		t.Fatalf("copied direct pin retained foreign collection selectors: %#v", got.SelectedBy.List())
	}
	if len(loaded.Registries) != 0 {
		t.Fatalf("registries mutated by Marketplace enable: %#v", loaded.Registries)
	}
	parentBefore, err := os.ReadFile(config.LocalConfigPath(repoRoot))
	if err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(repoRoot, "component")
	childPath := config.LocalConfigPath(child)
	if err := os.MkdirAll(filepath.Dir(childPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(childPath, []byte("apiVersion: agent-marketplace/v4\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(child)
	msg = runScopedToggle(repoRoot, scopedToggleAction(r, scopeLocal))()
	if written, ok := msg.(configWrittenMsg); !ok || written.err != nil {
		t.Fatalf("subdirectory Marketplace toggle = %#v", msg)
	}
	childConfig, err := config.LoadLocalConfigFromPath(childPath)
	if err != nil || childConfig == nil || len(childConfig.Marketplaces) != 1 || len(childConfig.Marketplaces[0].Resources) != 1 {
		t.Fatalf("subdirectory local Marketplace pin = %#v, %v", childConfig, err)
	}
	parentAfter, err := os.ReadFile(config.LocalConfigPath(repoRoot))
	if err != nil || string(parentAfter) != string(parentBefore) {
		t.Fatalf("parent local config changed: %v", err)
	}
}

func TestRunScopedToggleRejectsDuplicateMarketplaceSourceWithoutMutation(t *testing.T) {
	repoRoot := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Chdir(repoRoot)
	localPath := config.LocalConfigPath(repoRoot)
	digest := "sha256:" + strings.Repeat("f", 64)
	if err := os.MkdirAll(filepath.Dir(localPath), 0o700); err != nil {
		t.Fatal(err)
	}
	mustWriteFile(t, localPath, []byte("apiVersion: agent-marketplace/v4\nsources:\n  public: {marketplace: https://other-market.example}\n  public: {marketplace: https://market.example}\nresources:\n  public: [source/skill/existing]\n"))
	before, err := os.ReadFile(localPath)
	if err != nil {
		t.Fatal(err)
	}
	pin := config.MarketplaceResourcePin{
		RegistryID: "source-id", Kind: "skill", Name: "review", Revision: "v1", Digest: digest,
		Acquisition: config.MarketplaceAcquisitionMirror, Direct: true,
	}
	entry := config.MarketplaceEntry{URL: "https://market.example", InstanceID: "market-id", Alias: "public", Source: config.RepoCommitted}
	r := row{
		Artifact: resolver.ResolvedArtifact{Entry: catalog.Entry{Kind: ir.KindSkill, Name: "review"}, IsMarketplace: true, Source: config.RepoCommitted},
		MarketplaceSelections: map[config.Source]marketplaceSelection{
			config.RepoCommitted: {Entry: entry, Pin: pin},
		},
	}

	msg := runScopedToggle(repoRoot, scopedToggleAction(r, scopeLocal))()

	written, ok := msg.(configWrittenMsg)
	var validation *config.V4ValidationError
	if !ok || !errors.As(written.err, &validation) || validation.Code != "v4.duplicate-key" {
		t.Fatalf("duplicate Marketplace source toggle = %#v", msg)
	}
	after, err := os.ReadFile(localPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("alias conflict mutated config:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func TestRunScopedToggleProjectScopeAutoEnsuresRegistry(t *testing.T) {
	repoRoot := t.TempDir()
	agentsDir := filepath.Join(repoRoot, ".agents")
	if err := os.MkdirAll(agentsDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	// Project config has NO registry matching the global-only URL.
	projectConfig := `apiVersion: agent-marketplace/v4
sources:
  local: {directory: ./local/skills}
`
	if err := os.WriteFile(filepath.Join(agentsDir, "config.yaml"), []byte(projectConfig), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	// Toggle a skill from a global-only registry at project scope.
	act := toggleAction{
		skillName:    "audit",
		scope:        scopeProject,
		enable:       true,
		registryURL:  "git@example.com:global-skills.git",
		registryRef:  "main",
		registryPath: "skills",
	}

	cmd := runScopedToggle(repoRoot, act)
	msg := cmd()
	cw, ok := msg.(configWrittenMsg)
	if !ok {
		t.Fatalf("expected configWrittenMsg, got %T", msg)
	}
	if cw.err != nil {
		t.Fatalf("project-scope toggle should succeed with auto-ensure, got error: %v", cw.err)
	}
	if !cw.enabled {
		t.Fatalf("expected enabled=true")
	}

	// Verify the project config now has the global registry entry.
	cfg, err := config.LoadConfigFromPath(filepath.Join(agentsDir, "config.yaml"))
	if err != nil {
		t.Fatalf("load config: %v", err)
	}

	found := false
	for _, reg := range cfg.Registries {
		if reg.URL == "git@example.com:global-skills.git" {
			found = true
			if reg.Ref != "main" {
				t.Fatalf("expected ref=main, got %q", reg.Ref)
			}
			if reg.Path != "skills" {
				t.Fatalf("expected path=skills, got %q", reg.Path)
			}
			// The skill should be in the registry's skills list.
			hasAudit := false
			for _, s := range reg.Skills.Include {
				if s == "audit" {
					hasAudit = true
				}
			}
			if !hasAudit {
				t.Fatalf("expected audit in registry skills list, got %v", reg.Skills)
			}
		}
	}
	if !found {
		t.Fatalf("expected global-skills.git registry to be added to project config")
	}
}

// TestRunScopedToggleLocalScopeWritesRegistryScoped verifies that enabling a
// skill at local scope writes a registry-scoped include into config.local.yaml
// (creating the registry entry), NOT a top-level skills.include. Previously the
// local branch wrote to the top-level selector, which was inconsistent with the
// project/global scopes.
func TestRunScopedToggleLocalScopeWritesRegistryScoped(t *testing.T) {
	repoRoot := t.TempDir()
	agentsDir := filepath.Join(repoRoot, ".agents")
	if err := os.MkdirAll(agentsDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	act := toggleAction{
		skillName:    "audit",
		scope:        scopeLocal,
		enable:       true,
		registryURL:  "git@example.com:global-skills.git",
		registryRef:  "main",
		registryPath: "skills",
	}

	cmd := runScopedToggle(repoRoot, act)
	msg := cmd()
	cw, ok := msg.(configWrittenMsg)
	if !ok {
		t.Fatalf("expected configWrittenMsg, got %T", msg)
	}
	if cw.err != nil {
		t.Fatalf("local-scope toggle should succeed, got error: %v", cw.err)
	}

	localCfg, err := config.LoadLocalConfigFromPath(filepath.Join(agentsDir, "config.local.yaml"))
	if err != nil {
		t.Fatalf("load local config: %v", err)
	}
	// Local config must exist and must NOT use the top-level selector.
	if localCfg == nil || len(localCfg.Skills.Include) != 0 {
		t.Fatalf("expected local config written with no top-level skills.include, got %#v", localCfg)
	}
	// Must be registry-scoped under the matching entry.
	found := false
	for _, reg := range localCfg.Registries {
		if reg.URL == "git@example.com:global-skills.git" {
			found = true
			// The ensured local shadow entry must preserve the exact-entry
			// identity fields (ref + path), not just the URL-scoped include.
			if reg.Ref != "main" {
				t.Fatalf("expected ref=main on local registry entry, got %q", reg.Ref)
			}
			if reg.Path != "skills" {
				t.Fatalf("expected path=skills on local registry entry, got %q", reg.Path)
			}
			if !containsString(reg.Skills.Include, "audit") {
				t.Fatalf("expected audit in registry skills.include, got %v", reg.Skills.Include)
			}
		}
	}
	if !found {
		t.Fatalf("expected global-skills.git registry entry in local config, got %#v", localCfg.Registries)
	}
}

// TestRunScopedToggleLocalExcludeIsRegistryScoped reproduces the bug where
// applying a local exclude to a skill that was locally enabled wrote a
// top-level skills.exclude AND left the registry-scoped include in place,
// producing a contradictory include+exclude pair. The exclude must now be
// registry-scoped and must remove the include.
func TestRunScopedToggleLocalExcludeIsRegistryScoped(t *testing.T) {
	repoRoot := t.TempDir()
	agentsDir := filepath.Join(repoRoot, ".agents")
	if err := os.MkdirAll(agentsDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	// Local config already has a registry-scoped include (from a prior [l] enable).
	localPath := filepath.Join(agentsDir, "config.local.yaml")
	if err := os.WriteFile(localPath, []byte(`apiVersion: agent-marketplace/v4
sources:
  local: {directory: ./plugins/terminals}
resources:
  local: {include: [skill/adding-terminal-analytics-events]}
`), 0o644); err != nil {
		t.Fatalf("write local config: %v", err)
	}

	act := toggleAction{
		skillName:    "adding-terminal-analytics-events",
		kind:         ir.KindSkill,
		scope:        scopeLocalExclude,
		enable:       true,
		registryURL:  filepath.Join(canonicalWorkspacePath(t, repoRoot), "plugins", "terminals"),
		registryKind: config.V4SourceDirectory,
	}
	msg := runScopedToggle(repoRoot, act)()
	if cw, ok := msg.(configWrittenMsg); !ok || cw.err != nil {
		t.Fatalf("expected successful configWrittenMsg, got %#v", msg)
	}

	localCfg, err := config.LoadLocalConfigFromPath(localPath)
	if err != nil {
		t.Fatalf("load local config: %v", err)
	}
	// No top-level exclude.
	if len(localCfg.Skills.Exclude) != 0 {
		t.Fatalf("expected no top-level skills.exclude, got %v", localCfg.Skills.Exclude)
	}
	if len(localCfg.Registries) != 1 {
		t.Fatalf("expected one registry entry, got %#v", localCfg.Registries)
	}
	entry := localCfg.Registries[0]
	// Registry-scoped exclude present; the contradictory include removed.
	if !containsString(entry.Skills.Exclude, "adding-terminal-analytics-events") {
		t.Fatalf("expected registry-scoped exclude, got %#v", entry.Skills)
	}
	if containsString(entry.Skills.Include, "adding-terminal-analytics-events") {
		t.Fatalf("expected the contradictory include to be removed, got %#v", entry.Skills.Include)
	}
}

func TestHasCollisionErrorDetectsCollision(t *testing.T) {
	errs := []error{
		fmt.Errorf(`skill "smith" is provided by multiple registries: global.git, project.git`),
	}
	if !hasCollisionError(errs, ir.KindSkill, "smith") {
		t.Fatalf("expected collision to be detected for smith")
	}
	if hasCollisionError(errs, ir.KindSkill, "other") {
		t.Fatalf("expected no collision for other")
	}
	if hasCollisionError(nil, ir.KindSkill, "smith") {
		t.Fatalf("expected no collision with nil errs")
	}
	if hasCollisionError([]error{fmt.Errorf("some other error")}, ir.KindSkill, "smith") {
		t.Fatalf("expected no collision for unrelated error")
	}
	// Different kind with same name should not match.
	if hasCollisionError(errs, ir.KindCommand, "smith") {
		t.Fatalf("expected no collision for command smith when error is about skill")
	}
}

func TestCompetingRegistryURLsFindsOtherSources(t *testing.T) {
	rows := []row{
		{Artifact: resolver.ResolvedArtifact{Entry: catalog.Entry{Name: "smith", Kind: ir.KindSkill}}, RegistryURL: "git@a.com:global.git"},
		{Artifact: resolver.ResolvedArtifact{Entry: catalog.Entry{Name: "smith", Kind: ir.KindSkill}}, RegistryURL: "git@b.com:project.git"},
		{Artifact: resolver.ResolvedArtifact{Entry: catalog.Entry{Name: "other", Kind: ir.KindSkill}}, RegistryURL: "git@a.com:global.git"},
		{Artifact: resolver.ResolvedArtifact{Entry: catalog.Entry{Name: "smith", Kind: ir.KindCommand}}, RegistryURL: "git@c.com:cmd.git"},
	}

	competing := competingRegistryURLs(rows, ir.KindSkill, "smith", "git@a.com:global.git")
	if len(competing) != 1 || competing[0] != "git@b.com:project.git" {
		t.Fatalf("expected competing=[git@b.com:project.git], got %v", competing)
	}

	// No competing sources.
	competing = competingRegistryURLs(rows, ir.KindSkill, "other", "git@a.com:global.git")
	if len(competing) != 0 {
		t.Fatalf("expected no competing URLs, got %v", competing)
	}

	// Same name but different kind should not be competing.
	competing = competingRegistryURLs(rows, ir.KindCommand, "smith", "git@c.com:cmd.git")
	if len(competing) != 0 {
		t.Fatalf("expected no competing URLs across different kinds, got %v", competing)
	}
}

func TestRenderToggleModalShowsCollisionWarning(t *testing.T) {
	r := mkRow("smith", withAvailable, withRegistry("global.git", "global"))
	m := NewModel("/repo", "/home")
	m.pane = paneToggleModal
	m.modalSkill = r
	m.errs = []error{
		fmt.Errorf(`skill "smith" is provided by multiple registries: global.git, project.git`),
	}

	out := renderToggleModal(m)
	if !contains(out, "Name collision") {
		t.Fatalf("expected collision warning in modal output, got:\n%s", out)
	}
}

func TestRenderToggleModalNoCollisionWarningWithoutError(t *testing.T) {
	r := mkRow("smith", withAvailable, withRegistry("global.git", "global"))
	m := NewModel("/repo", "/home")
	m.pane = paneToggleModal
	m.modalSkill = r
	// No errors — no collision warning.

	out := renderToggleModal(m)
	if contains(out, "Name collision") {
		t.Fatalf("did not expect collision warning without error, got:\n%s", out)
	}
}

func TestCompactToggleModalDoesNotAdvertiseMachineExclude(t *testing.T) {
	r := mkRow("required", withGlobal)
	r.Artifact.Source = config.Organization
	m := NewModel("/repo", "/home")
	m.width = 50
	m.height = 12
	m.pane = paneToggleModal
	m.modalSkill = r

	out := renderToggleModal(m)
	if !contains(out, "[l]") || contains(out, "[e]") {
		t.Fatalf("machine-scoped compact actions are misleading:\n%s", out)
	}
}

// TestRunScopedToggleGlobalRejectsRepoRelativeRegistry verifies that enabling a
// skill globally from a repo-relative local registry is refused, and that no
// global config file is written.
func TestRunScopedToggleGlobalRejectsRepoRelativeRegistry(t *testing.T) {
	repoRoot := t.TempDir()
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	act := toggleAction{
		skillName:   "audit",
		scope:       scopeGlobal,
		enable:      true,
		registryURL: "./plugins/gitlab-mr",
	}

	msg := runScopedToggle(repoRoot, act)()
	cw, ok := msg.(configWrittenMsg)
	if !ok {
		t.Fatalf("expected configWrittenMsg, got %T", msg)
	}
	if cw.err == nil {
		t.Fatalf("expected error for global toggle of repo-relative registry")
	}
	var gre *config.GlobalRelativeRegistryError
	if !errors.As(cw.err, &gre) {
		t.Fatalf("expected GlobalRelativeRegistryError, got %T: %v", cw.err, cw.err)
	}
	if gre.URL != act.registryURL {
		t.Fatalf("expected error URL %q, got %q", act.registryURL, gre.URL)
	}

	// The registry entry must not have been written, and no global config may
	// have been created.
	globalConfig := filepath.Join(homeDir, ".agents", "config.yaml")
	if _, err := os.Stat(globalConfig); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no global config after rejected toggle, got err=%v", err)
	}
}

// TestRunScopedToggleGlobalDisablesRepoRelativeRegistry verifies that disabling
// an existing repo-relative selection in the user config is allowed, so a user
// can clean up an entry the global layer would refuse to create.
func TestRunScopedToggleGlobalDisablesRepoRelativeRegistry(t *testing.T) {
	repoRoot := t.TempDir()
	homeDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve home: %v", err)
	}
	t.Setenv("HOME", homeDir)

	globalConfig := filepath.Join(homeDir, ".agents", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(globalConfig), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	fixture := "apiVersion: agent-marketplace/v4\nharnesses: [factory]\n" +
		"sources:\n  local: {directory: ./plugins/gitlab-mr}\n" +
		"resources:\n  local: {include: [skill/audit]}\n"
	if err := os.WriteFile(globalConfig, []byte(fixture), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	act := toggleAction{
		skillName:   "audit",
		kind:        ir.KindSkill,
		scope:       scopeGlobal,
		registryURL: "./plugins/gitlab-mr",
	}

	if err := runToggleAndErr(t, repoRoot, act); err != nil {
		t.Fatalf("disabling an existing repo-relative global selection: %v", err)
	}
	cfg, loadErr := config.LoadRootConfigFromPath(globalConfig)
	if loadErr != nil {
		t.Fatalf("reload config: %v", loadErr)
	}
	if registrySelectorIncludes(cfg, ir.KindSkill, "audit") {
		t.Fatalf("audit still selected after disable: %#v", cfg.Registries)
	}
}

// TestRunScopedToggleProjectAllowsRepoRelativeRegistry verifies that enabling a
// skill at project scope from a repo-relative registry still works; only the
// global layer refuses the write.
func TestRunScopedToggleProjectAllowsRepoRelativeRegistry(t *testing.T) {
	repoRoot := t.TempDir()
	agentsDir := filepath.Join(repoRoot, ".agents")
	if err := os.MkdirAll(agentsDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	// Create a local registry under the repo.
	regDir := filepath.Join(repoRoot, "plugins", "gitlab-mr")
	if err := os.MkdirAll(filepath.Join(regDir, "skills", "audit"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(regDir, "skills", "audit", "SKILL.md"), []byte("---\nname: audit\n---\n"), 0o644); err != nil {
		t.Fatalf("write skill: %v", err)
	}

	act := toggleAction{
		skillName:   "audit",
		scope:       scopeProject,
		enable:      true,
		registryURL: "./plugins/gitlab-mr",
	}

	msg := runScopedToggle(repoRoot, act)()
	cw, ok := msg.(configWrittenMsg)
	if !ok {
		t.Fatalf("expected configWrittenMsg, got %T", msg)
	}
	if cw.err != nil {
		t.Fatalf("project-scope toggle of repo-relative registry should succeed: %v", cw.err)
	}
}
