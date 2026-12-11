// Command govulnfix turns a govulncheck -json stream into deterministic
// remediation updates for Go patch releases and Go module vulnerabilities.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"

	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

const (
	resultClean      = "clean"
	resultManualOnly = "manual-only"
	resultApplied    = "applied"
)

type govulnMessage struct {
	Config  *govulnConfig  `json:"config,omitempty"`
	SBOM    *govulnSBOM    `json:"SBOM,omitempty"`
	OSV     *osvEntry      `json:"osv,omitempty"`
	Finding *govulnFinding `json:"finding,omitempty"`
}

type govulnSBOM struct {
	Modules []govulnSBOMModule `json:"modules,omitempty"`
}

type govulnSBOMModule struct {
	Path    string `json:"path,omitempty"`
	Version string `json:"version,omitempty"`
}

type govulnConfig struct {
	ProtocolVersion string `json:"protocol_version"`
	GoVersion       string `json:"go_version,omitempty"`
	ScanLevel       string `json:"scan_level,omitempty"`
	ScanMode        string `json:"scan_mode,omitempty"`
}

type osvEntry struct {
	ID      string   `json:"id"`
	Aliases []string `json:"aliases,omitempty"`
	Summary string   `json:"summary,omitempty"`
}

type govulnFinding struct {
	OSV          string        `json:"osv,omitempty"`
	FixedVersion string        `json:"fixed_version,omitempty"`
	Trace        []govulnFrame `json:"trace,omitempty"`
}

type govulnFrame struct {
	Module   string `json:"module"`
	Version  string `json:"version,omitempty"`
	Package  string `json:"package,omitempty"`
	Function string `json:"function,omitempty"`
}

type goBumpPlan struct {
	From string
	To   string
	OSVs []string
}

type moduleBumpPlan struct {
	Path string
	From string
	To   string
	OSVs []string
}

type manualItem struct {
	OSV    string
	Module string
	From   string
	Fixed  string
	Reason string
}

type remediationPlan struct {
	CurrentGo   string
	TargetGo    string
	GoBump      *goBumpPlan
	ModuleBumps []moduleBumpPlan
	ManualItems []manualItem
	OSVMeta     map[string]osvEntry
}

func (p remediationPlan) result() string {
	if p.GoBump != nil || len(p.ModuleBumps) > 0 {
		return resultApplied
	}
	if len(p.ManualItems) > 0 {
		return resultManualOnly
	}
	return resultClean
}

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "govulnfix: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) (retErr error) {
	fs := flag.NewFlagSet("govulnfix", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "repository root")
	inputPath := fs.String("input", "", "govulncheck -json input file (defaults to stdin)")
	goGetOut := fs.String("go-get-out", "", "optional path for newline-separated go get module@version targets")
	titleOut := fs.String("title-out", "", "optional path for the PR title")
	bodyOut := fs.String("body-out", "", "optional path for the PR body Markdown")
	commitMsgOut := fs.String("commit-msg-out", "", "optional path for the commit message")
	statusOut := fs.String("status-out", "", "optional path for key=value workflow status output")
	blockedPath := fs.String("blocked-modules", "", "optional path to newline-separated module@version targets whose go get failed")
	currentGoOverride := fs.String("current-go", "", "optional Go version override when re-rendering after go.mod was bumped")
	dryRun := fs.Bool("dry-run", false, "plan and render outputs without modifying repository files")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %v", fs.Args())
	}

	mainModule, currentGo, err := readGoModInfo(*root)
	if err != nil {
		return err
	}
	if *currentGoOverride != "" {
		currentGo = *currentGoOverride
	}

	in := stdin
	if *inputPath != "" {
		f, err := os.Open(*inputPath)
		if err != nil {
			return fmt.Errorf("open input %s: %w", *inputPath, err)
		}
		defer func() {
			if closeErr := f.Close(); closeErr != nil {
				retErr = errors.Join(retErr, fmt.Errorf("close input %s: %w", *inputPath, closeErr))
			}
		}()
		in = f
	}

	plan, err := buildPlan(in, mainModule, currentGo)
	if err != nil {
		return err
	}
	if *blockedPath != "" {
		if err := markBlockedModules(&plan, *blockedPath); err != nil {
			return err
		}
	}

	if !*dryRun && plan.GoBump != nil {
		if _, err := applyGoPatchBump(*root, plan.GoBump.From, plan.GoBump.To); err != nil {
			return fmt.Errorf("apply Go patch bump: %w", err)
		}
	}

	if *goGetOut != "" {
		if err := writeTextFile(*goGetOut, renderGoGetTargets(plan.ModuleBumps)); err != nil {
			return err
		}
	}
	if *titleOut != "" {
		if err := writeTextFile(*titleOut, renderPRTitle(plan)+"\n"); err != nil {
			return err
		}
	}
	if *bodyOut != "" {
		if err := writeTextFile(*bodyOut, renderPRBody(plan)); err != nil {
			return err
		}
	}
	if *commitMsgOut != "" {
		if err := writeTextFile(*commitMsgOut, renderCommitMessage(plan)); err != nil {
			return err
		}
	}
	if *statusOut != "" {
		if err := writeTextFile(*statusOut, renderStatusEnv(plan)); err != nil {
			return err
		}
	}

	_, err = fmt.Fprintf(stdout, "govulnfix: result=%s go_bump=%t module_bumps=%d manual_review=%d\n",
		plan.result(), plan.GoBump != nil, len(plan.ModuleBumps), len(plan.ManualItems))
	return err
}

func markBlockedModules(plan *remediationPlan, filePath string) error {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("read blocked modules %s: %w", filePath, err)
	}
	blocked := make(map[string]struct{})
	for line := range strings.SplitSeq(string(data), "\n") {
		spec := strings.TrimSpace(line)
		if spec == "" {
			continue
		}
		if modPath, _, ok := strings.Cut(spec, "@"); ok {
			blocked[modPath] = struct{}{}
		} else {
			blocked[spec] = struct{}{}
		}
	}
	if len(blocked) == 0 {
		return nil
	}

	kept := make([]moduleBumpPlan, 0, len(plan.ModuleBumps))
	for _, m := range plan.ModuleBumps {
		if _, isBlocked := blocked[m.Path]; !isBlocked {
			kept = append(kept, m)
			continue
		}
		reason := fmt.Sprintf("go get failed under Go %s", plan.TargetGo)
		for _, osv := range m.OSVs {
			plan.ManualItems = append(plan.ManualItems, manualItem{
				OSV:    osv,
				Module: m.Path,
				From:   m.From,
				Fixed:  m.To,
				Reason: reason,
			})
		}
	}
	plan.ModuleBumps = kept
	slices.SortFunc(plan.ManualItems, func(a, b manualItem) int {
		if c := strings.Compare(a.OSV, b.OSV); c != 0 {
			return c
		}
		if c := strings.Compare(a.Module, b.Module); c != 0 {
			return c
		}
		return strings.Compare(a.Reason, b.Reason)
	})
	return nil
}

func writeTextFile(filePath, content string) error {
	if err := os.WriteFile(filePath, []byte(content), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", filePath, err)
	}
	return nil
}

func buildPlan(r io.Reader, mainModule, currentGo string) (remediationPlan, error) {
	dec := json.NewDecoder(r)
	var (
		hasConfig    bool
		scanLevel    = "symbol"
		sbomVersions = make(map[string]string)
		osvMeta      = make(map[string]osvEntry)
		findings     []govulnFinding
	)
	for {
		var msg govulnMessage
		err := dec.Decode(&msg)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return remediationPlan{}, fmt.Errorf("decode govulncheck JSON: %w", err)
		}
		if msg.Config != nil {
			proto := strings.TrimSpace(msg.Config.ProtocolVersion)
			if !semver.IsValid(proto) || semver.Major(proto) != "v1" {
				return remediationPlan{}, fmt.Errorf("unsupported or missing govulncheck protocol_version %q", msg.Config.ProtocolVersion)
			}
			hasConfig = true
			if msg.Config.ScanLevel != "" {
				scanLevel = msg.Config.ScanLevel
			}
		}
		if msg.SBOM != nil {
			for _, mod := range msg.SBOM.Modules {
				if mod.Path != "" && mod.Version != "" {
					sbomVersions[mod.Path] = mod.Version
				}
			}
		}
		if msg.OSV != nil && msg.OSV.ID != "" {
			osvMeta[msg.OSV.ID] = *msg.OSV
		}
		if msg.Finding != nil {
			findings = append(findings, *msg.Finding)
		}
	}
	if !hasConfig {
		return remediationPlan{}, errors.New("no govulncheck config message found in input")
	}

	type findingKey struct {
		osv   string
		mod   string
		from  string
		fixed string
	}
	seen := make(map[findingKey]struct{})

	plan := remediationPlan{
		CurrentGo: currentGo,
		TargetGo:  currentGo,
		OSVMeta:   osvMeta,
	}

	var (
		goTarget      string
		goOSVs        = make(map[string]struct{})
		modTargets    = make(map[string]*moduleBumpPlan)
		modOSVSets    = make(map[string]map[string]struct{})
		manualSeen    = make(map[string]struct{})
		currentGoNorm string
		currentGoOK   bool
	)
	currentGoNorm, currentGoOK = normalizeGoVersion(currentGo)

	for _, f := range findings {
		if !findingMatchesScanLevel(f, scanLevel) {
			continue
		}
		frame := f.Trace[0]
		key := findingKey{
			osv:   f.OSV,
			mod:   frame.Module,
			from:  frame.Version,
			fixed: f.FixedVersion,
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}

		addManual := func(reason string) {
			mk := f.OSV + "\x00" + frame.Module + "\x00" + reason
			if _, ok := manualSeen[mk]; ok {
				return
			}
			manualSeen[mk] = struct{}{}
			plan.ManualItems = append(plan.ManualItems, manualItem{
				OSV:    f.OSV,
				Module: frame.Module,
				From:   frame.Version,
				Fixed:  f.FixedVersion,
				Reason: reason,
			})
		}

		if f.FixedVersion == "" {
			addManual("no fixed version published upstream")
			continue
		}

		if frame.Module == "stdlib" || frame.Module == "toolchain" {
			fixedGo, ok := normalizeGoVersion(f.FixedVersion)
			if !ok {
				addManual(fmt.Sprintf("unrecognized Go fixed version %q", f.FixedVersion))
				continue
			}
			if !currentGoOK {
				addManual(fmt.Sprintf("go.mod declares non-patch Go version %q", currentGo))
				continue
			}
			if semver.Compare("v"+fixedGo, "v"+currentGoNorm) <= 0 {
				continue
			}
			if semver.MajorMinor("v"+fixedGo) != semver.MajorMinor("v"+currentGoNorm) {
				addManual(fmt.Sprintf("requires Go minor upgrade %s -> %s", currentGoNorm, fixedGo))
				continue
			}
			if goTarget == "" || semver.Compare("v"+fixedGo, "v"+goTarget) > 0 {
				goTarget = fixedGo
			}
			goOSVs[f.OSV] = struct{}{}
			continue
		}

		if frame.Module == mainModule {
			addManual("finding is in the main module and requires a code change")
			continue
		}
		if err := module.CheckPath(frame.Module); err != nil {
			addManual(fmt.Sprintf("invalid module path %q", frame.Module))
			continue
		}
		fixedMod := normalizeSemver(f.FixedVersion)
		if !semver.IsValid(fixedMod) {
			addManual(fmt.Sprintf("invalid module fixed version %q", f.FixedVersion))
			continue
		}
		rawFrom := frame.Version
		if rawFrom == "" {
			rawFrom = sbomVersions[frame.Module]
		}
		fromMod := normalizeSemver(rawFrom)
		if fromMod == "" || !semver.IsValid(fromMod) {
			addManual(fmt.Sprintf("unknown or invalid installed module version %q", rawFrom))
			continue
		}
		if semver.Compare(fixedMod, fromMod) <= 0 {
			continue
		}
		if semver.Major(fixedMod) != semver.Major(fromMod) {
			addManual(fmt.Sprintf("requires major version upgrade %s -> %s", fromMod, fixedMod))
			continue
		}

		entry, ok := modTargets[frame.Module]
		if !ok {
			entry = &moduleBumpPlan{
				Path: frame.Module,
				From: fromMod,
				To:   fixedMod,
			}
			modTargets[frame.Module] = entry
			modOSVSets[frame.Module] = make(map[string]struct{})
		} else if semver.Compare(fixedMod, entry.To) > 0 {
			entry.To = fixedMod
		}
		modOSVSets[frame.Module][f.OSV] = struct{}{}
	}

	if goTarget != "" {
		plan.TargetGo = goTarget
		plan.GoBump = &goBumpPlan{
			From: currentGoNorm,
			To:   goTarget,
			OSVs: sortedKeys(goOSVs),
		}
	}

	modPaths := make([]string, 0, len(modTargets))
	for p := range modTargets {
		modPaths = append(modPaths, p)
	}
	slices.Sort(modPaths)
	for _, p := range modPaths {
		entry := modTargets[p]
		entry.OSVs = sortedKeys(modOSVSets[p])
		plan.ModuleBumps = append(plan.ModuleBumps, *entry)
	}

	slices.SortFunc(plan.ManualItems, func(a, b manualItem) int {
		if c := strings.Compare(a.OSV, b.OSV); c != 0 {
			return c
		}
		if c := strings.Compare(a.Module, b.Module); c != 0 {
			return c
		}
		return strings.Compare(a.Reason, b.Reason)
	})

	return plan, nil
}

func findingMatchesScanLevel(f govulnFinding, scanLevel string) bool {
	if len(f.Trace) == 0 || f.Trace[0].Module == "" {
		return false
	}
	switch scanLevel {
	case "module":
		return true
	case "package":
		return f.Trace[0].Package != ""
	default: // "symbol"
		return f.Trace[0].Function != ""
	}
}

func normalizeSemver(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if !strings.HasPrefix(v, "v") {
		return "v" + v
	}
	return v
}

func sortedKeys(m map[string]struct{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func renderGoGetTargets(bumps []moduleBumpPlan) string {
	var b strings.Builder
	for _, m := range bumps {
		b.WriteString(m.Path)
		b.WriteByte('@')
		b.WriteString(m.To)
		b.WriteByte('\n')
	}
	return b.String()
}

func renderStatusEnv(plan remediationPlan) string {
	var b strings.Builder
	_, _ = fmt.Fprintf(&b, "RESULT=%s\n", plan.result())
	_, _ = fmt.Fprintf(&b, "HAS_GO_BUMP=%t\n", plan.GoBump != nil)
	_, _ = fmt.Fprintf(&b, "HAS_MODULE_BUMPS=%t\n", len(plan.ModuleBumps) > 0)
	_, _ = fmt.Fprintf(&b, "HAS_MANUAL_REVIEW=%t\n", len(plan.ManualItems) > 0)
	_, _ = fmt.Fprintf(&b, "CURRENT_GO=%s\n", plan.CurrentGo)
	_, _ = fmt.Fprintf(&b, "TARGET_GO=%s\n", plan.TargetGo)
	return b.String()
}

func renderPRTitle(plan remediationPlan) string {
	var parts []string
	if plan.GoBump != nil {
		parts = append(parts, "Go "+plan.GoBump.To)
	}
	for _, m := range plan.ModuleBumps {
		parts = append(parts, shortModuleName(m.Path))
	}
	if len(parts) == 0 {
		return "chore(security): review govulncheck findings"
	}
	if len(parts) > 3 {
		parts = append(parts[:3], fmt.Sprintf("+%d more", len(parts)-3))
	}
	return "chore(security): patch govulncheck findings (" + strings.Join(parts, ", ") + ")"
}

func shortModuleName(modPath string) string {
	base := path.Base(modPath)
	if strings.HasPrefix(base, "v") && len(base) > 1 && base[1] >= '0' && base[1] <= '9' {
		parent := path.Base(path.Dir(modPath))
		if parent != "." && parent != "/" {
			return parent + "/" + base
		}
	}
	if strings.HasPrefix(modPath, "golang.org/x/") {
		return "x/" + base
	}
	return base
}

func renderCommitMessage(plan remediationPlan) string {
	var b strings.Builder
	b.WriteString(renderPRTitle(plan))
	b.WriteString("\n\nAutomated remediation from govulncheck:\n")
	if plan.GoBump != nil {
		_, _ = fmt.Fprintf(&b, "- Go toolchain: %s -> %s (%s)\n",
			plan.GoBump.From, plan.GoBump.To, strings.Join(plan.GoBump.OSVs, ", "))
	}
	for _, m := range plan.ModuleBumps {
		from := m.From
		if from == "" {
			from = "current"
		}
		_, _ = fmt.Fprintf(&b, "- %s: %s -> %s (%s)\n",
			m.Path, from, m.To, strings.Join(m.OSVs, ", "))
	}
	b.WriteString("\nSpec-Impact: none — automated toolchain and dependency security updates, no behavior change\n")
	return b.String()
}

func renderPRBody(plan remediationPlan) string {
	var b strings.Builder
	b.WriteString("Automated security remediation generated from `govulncheck ./...`.\n\n")

	if plan.GoBump != nil || len(plan.ModuleBumps) > 0 {
		b.WriteString("## Applied updates\n\n")
		b.WriteString("| Component | From | To | Advisories |\n")
		b.WriteString("| --- | --- | --- | --- |\n")
		if plan.GoBump != nil {
			_, _ = fmt.Fprintf(&b, "| Go toolchain (`stdlib`) | `%s` | `%s` | %s |\n",
				plan.GoBump.From, plan.GoBump.To, formatOSVLinks(plan.GoBump.OSVs))
		}
		for _, m := range plan.ModuleBumps {
			from := m.From
			if from == "" {
				from = "unknown"
			}
			_, _ = fmt.Fprintf(&b, "| `%s` | `%s` | `%s` | %s |\n",
				m.Path, from, m.To, formatOSVLinks(m.OSVs))
		}
		b.WriteByte('\n')
	}

	if len(plan.ManualItems) > 0 {
		b.WriteString("## Needs manual review\n\n")
		b.WriteString("| Advisory | Module | Current | Fixed | Reason |\n")
		b.WriteString("| --- | --- | --- | --- | --- |\n")
		for _, item := range plan.ManualItems {
			fixed := item.Fixed
			if fixed == "" {
				fixed = "none"
			}
			from := item.From
			if from == "" {
				from = "unknown"
			}
			_, _ = fmt.Fprintf(&b, "| %s | `%s` | `%s` | `%s` | %s |\n",
				formatOSVLink(item.OSV), sanitizeMDCell(item.Module), sanitizeMDCell(from), sanitizeMDCell(fixed), sanitizeMDCell(item.Reason))
		}
		b.WriteByte('\n')
	}

	allOSVs := collectPlanOSVs(plan)
	if len(allOSVs) > 0 {
		var details []string
		for _, id := range allOSVs {
			if meta, ok := plan.OSVMeta[id]; ok && meta.Summary != "" {
				aliasText := ""
				if len(meta.Aliases) > 0 {
					aliasText = " (" + sanitizeMDInline(strings.Join(meta.Aliases, ", ")) + ")"
				}
				details = append(details, fmt.Sprintf("- %s%s: %s", formatOSVLink(id), aliasText, sanitizeMDInline(meta.Summary)))
			}
		}
		if len(details) > 0 {
			b.WriteString("## Advisory summaries\n\n")
			for _, line := range details {
				b.WriteString(line)
				b.WriteByte('\n')
			}
			b.WriteByte('\n')
		}
	}

	return b.String()
}

func collectPlanOSVs(plan remediationPlan) []string {
	set := make(map[string]struct{})
	if plan.GoBump != nil {
		for _, id := range plan.GoBump.OSVs {
			set[id] = struct{}{}
		}
	}
	for _, m := range plan.ModuleBumps {
		for _, id := range m.OSVs {
			set[id] = struct{}{}
		}
	}
	for _, item := range plan.ManualItems {
		set[item.OSV] = struct{}{}
	}
	return sortedKeys(set)
}

func formatOSVLinks(ids []string) string {
	links := make([]string, len(ids))
	for i, id := range ids {
		links[i] = formatOSVLink(id)
	}
	return strings.Join(links, ", ")
}

func formatOSVLink(id string) string {
	clean := sanitizeMDCell(id)
	return fmt.Sprintf("[%s](https://pkg.go.dev/vuln/%s)", clean, clean)
}

func sanitizeMDInline(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func sanitizeMDCell(s string) string {
	return strings.ReplaceAll(sanitizeMDInline(s), "|", `\|`)
}
