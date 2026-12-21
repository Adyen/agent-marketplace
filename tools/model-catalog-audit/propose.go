package main

import (
	"fmt"
	"html"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

var reviewOnlyCodes = []string{"catalog.model-not-observed", "catalog.reasoning-not-observed", "catalog.family-pin-review"}

type evidenceChange struct {
	name, oldSHA, newSHA, url string
}

type stub struct {
	harness, key, model, url string
	reasoning                []string
}

type proposal struct {
	evidence    []evidenceChange
	skipped     []string
	stubs       []stub
	manual      []string
	unconfirmed []string
	collisions  []string
}

type keyIndex struct {
	byID      map[string]string
	providers map[string]map[string]bool
}

func proposeChanges(root string, r report, out io.Writer) error {
	if _, err := time.Parse(time.RFC3339, r.CheckedAt); err != nil {
		return fmt.Errorf("invalid report checked_at: %w", err)
	}
	repo, err := os.OpenRoot(root)
	if err != nil {
		return fmt.Errorf("open repository root: %w", err)
	}
	defer func() { _ = repo.Close() }()
	var p proposal
	p.collectEvidence(r)
	cs, err := loadCatalogs(repo.FS())
	if err != nil {
		return err
	}
	p.planStubs(r, cs)
	if p.empty() {
		return nil
	}
	planned := map[string][]byte{}
	if err := planStubFiles(repo.FS(), p.stubs, planned); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(planned)) {
		if err := repo.WriteFile(name, planned[name], 0o644); err != nil {
			return err
		}
	}
	return writeProposal(out, r, p)
}

func (p proposal) empty() bool {
	return len(p.evidence)+len(p.skipped)+len(p.stubs)+len(p.manual)+len(p.unconfirmed)+len(p.collisions) == 0
}

func (p *proposal) collectEvidence(r report) {
	for _, s := range r.Sources {
		if s.Status == "unknown" || !hasFinding(s, "source.evidence-changed") {
			continue
		}
		if !validDigest(s.ObservedSHA256) {
			p.skipped = append(p.skipped, s.Name)
			continue
		}
		p.evidence = append(p.evidence, evidenceChange{s.Name, s.Baseline.SHA256, s.ObservedSHA256, s.URL})
	}
}

func (p *proposal) planStubs(r report, cs []catalog) {
	idx := newKeyIndex(cs)
	existing := map[string]map[string]bool{}
	for _, c := range cs {
		existing[c.Harness] = catalogKeys(c)
	}
	seen := map[string]bool{}
	for _, s := range r.Sources {
		if s.CatalogDomain != "" {
			continue
		}
		for _, f := range s.Findings {
			if s.Harness == "devin" {
				if !devinFamily.MatchString(f.Model) {
					continue
				}
				switch f.Code {
				case "devin.release":
					p.manual = append(p.manual, fmt.Sprintf("Devin `%s` ([proxy family](%s), [Devin CLI release](%s)): verify native selectors and reasoning.", f.Model, devinListing, devinBlog+f.Model))
				case "devin.unconfirmed":
					p.unconfirmed = append(p.unconfirmed, "`"+f.Model+"`")
				}
				continue
			}
			if s.Status == "unknown" || s.Harness == "" {
				continue
			}
			if f.Code != "catalog.model-missing" || seen[s.Harness+" "+f.Model] {
				continue
			}
			seen[s.Harness+" "+f.Model] = true
			key, ok := idx.resolve(f.Model)
			if !modelID.MatchString(f.Model) || !ok {
				p.manual = append(p.manual, fmt.Sprintf("%s `%s`", html.EscapeString(s.Harness), html.EscapeString(f.Model)))
				continue
			}
			if existing[s.Harness][key] {
				p.collisions = append(p.collisions, fmt.Sprintf("%s `%s`", html.EscapeString(s.Harness), html.EscapeString(key)))
				continue
			}
			st := stub{harness: s.Harness, key: key, model: f.Model, url: s.URL}
			if s.Harness == "factory" {
				st.reasoning = reasoningLevels(observedEfforts(s, f.Model))
			}
			p.stubs = append(p.stubs, st)
		}
	}
}

func hasFinding(s sourceReport, code string) bool {
	return slices.ContainsFunc(s.Findings, func(f finding) bool { return f.Code == code })
}

func observedEfforts(s sourceReport, id string) []string {
	for _, m := range s.Observed.Models {
		if m.ID == id {
			return m.Efforts
		}
	}
	return nil
}

func reasoningLevels(efforts []string) []string {
	var levels []string
	for _, level := range []string{"low", "medium", "high"} {
		if slices.Contains(efforts, level) {
			levels = append(levels, level)
		}
	}
	return levels
}

func catalogKeys(c catalog) map[string]bool {
	keys := map[string]bool{}
	for key := range c.Models {
		keys[key] = true
	}
	for key := range c.Families {
		keys[key] = true
	}
	return keys
}

func firstSegment(id string) string {
	first, _, _ := strings.Cut(id, "-")
	return first
}

func newKeyIndex(cs []catalog) keyIndex {
	idx := keyIndex{byID: map[string]string{}, providers: map[string]map[string]bool{}}
	for _, c := range cs {
		for key := range catalogKeys(c) {
			if _, id, ok := strings.Cut(key, "/"); ok {
				if prev, seen := idx.byID[id]; !seen {
					idx.byID[id] = key
				} else if prev != key {
					idx.byID[id] = ""
				}
			}
		}
		for key := range c.Models {
			provider, id, ok := strings.Cut(key, "/")
			if !ok {
				continue
			}
			first := firstSegment(id)
			if idx.providers[first] == nil {
				idx.providers[first] = map[string]bool{}
			}
			idx.providers[first][provider] = true
		}
	}
	return idx
}

func (idx keyIndex) resolve(id string) (string, bool) {
	if key, ok := idx.byID[id]; ok {
		return key, key != ""
	}
	providers := idx.providers[firstSegment(id)]
	if len(providers) != 1 {
		return "", false
	}
	for provider := range providers {
		return provider + "/" + id, true
	}
	return "", false
}

func loadCatalogs(files fs.FS) ([]catalog, error) {
	names, err := fs.Glob(files, catalogDir+"/*.yaml")
	if err != nil {
		return nil, err
	}
	var cs []catalog
	for _, name := range names {
		body, err := readBounded(files, name)
		if err != nil {
			return nil, err
		}
		var c catalog
		if err := yaml.Unmarshal(body, &c); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		cs = append(cs, c)
	}
	return cs, nil
}

func planStubFiles(files fs.FS, stubs []stub, planned map[string][]byte) error {
	byHarness := map[string][]stub{}
	for _, s := range stubs {
		byHarness[s.harness] = append(byHarness[s.harness], s)
	}
	for _, harness := range slices.Sorted(maps.Keys(byHarness)) {
		name := catalogPath(harness)
		body, err := readBounded(files, name)
		if err != nil {
			return err
		}
		group := byHarness[harness]
		updated, err := insertStubs(body, group)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		var c catalog
		if err := yaml.Unmarshal(updated, &c); err != nil {
			return fmt.Errorf("%s: stubs do not parse: %w", name, err)
		}
		for _, s := range group {
			if _, ok := c.Models[s.key]; !ok {
				return fmt.Errorf("%s: stub %s missing after insertion", name, s.key)
			}
		}
		planned[name] = updated
	}
	return nil
}

func insertStubs(body []byte, stubs []stub) ([]byte, error) {
	lines := strings.Split(string(body), "\n")
	start := slices.Index(lines, "models:")
	if start < 0 {
		return nil, fmt.Errorf("no top-level models: block")
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if l := lines[i]; l != "" && l[0] != ' ' && l[0] != '#' {
			end = i
			break
		}
	}
	for end > start+1 && (strings.TrimSpace(lines[end-1]) == "" || strings.HasPrefix(lines[end-1], "#")) {
		end--
	}
	slices.SortFunc(stubs, func(a, b stub) int { return strings.Compare(a.key, b.key) })
	var added []string
	for _, s := range stubs {
		added = append(added, stubLines(s)...)
	}
	updated := slices.Concat(lines[:end], added, lines[end:])
	return []byte(strings.Join(updated, "\n")), nil
}

func stubLines(s stub) []string {
	lines := []string{
		"  " + s.key + ":",
		"    model: " + s.model,
	}
	if len(s.reasoning) > 0 {
		var levels []string
		for _, level := range s.reasoning {
			levels = append(levels, fmt.Sprintf("%s: {effort: %s}", level, level))
		}
		lines = append(lines, "    reasoning: {"+strings.Join(levels, ", ")+"}")
	}
	return lines
}

func proposalTitle(stubs []stub) string {
	if len(stubs) == 0 {
		return "Model catalog review"
	}
	models, harnesses := map[string]int{}, map[string]bool{}
	for _, s := range stubs {
		models[s.model]++
		harnesses[strings.ToUpper(s.harness[:1])+s.harness[1:]] = true
	}
	names := slices.Sorted(maps.Keys(models))
	slices.SortStableFunc(names, func(a, b string) int { return models[b] - models[a] })
	subject := names[0]
	if len(names) > 1 {
		subject += fmt.Sprintf(" and %d more", len(names)-1)
	}
	return "Add " + subject + " to " + strings.Join(slices.Sorted(maps.Keys(harnesses)), ", ")
}

func writeProposal(out io.Writer, r report, p proposal) error {
	esc := html.EscapeString
	var b strings.Builder
	fmt.Fprintf(&b, "## %s\n\nChecked: %s\n\n", esc(proposalTitle(p.stubs)), esc(r.CheckedAt))
	section := func(title string, items []string) {
		if len(items) == 0 {
			return
		}
		fmt.Fprintf(&b, "### %s\n\n", title)
		for _, item := range items {
			fmt.Fprintf(&b, "- %s\n", item)
		}
		b.WriteString("\n")
	}
	var evidenceItems, reviewItems, unknownItems, skippedItems []string
	for _, c := range p.evidence {
		evidenceItems = append(evidenceItems, fmt.Sprintf("**%s**: `%s` → `%s` ([source](%s))", esc(c.name), short(c.oldSHA), short(c.newSHA), esc(c.url)))
	}
	for _, name := range p.skipped {
		skippedItems = append(skippedItems, fmt.Sprintf("**%s**: observed digest is not a 64-character lowercase hex value; baseline unchanged", esc(name)))
	}
	if len(p.stubs) > 0 {
		b.WriteString("| Model | Harness | Reasoning | Evidence |\n|---|---|---|---|\n")
		slices.SortStableFunc(p.stubs, func(a, b stub) int { return strings.Compare(a.key, b.key) })
		for _, s := range p.stubs {
			levels := strings.Join(s.reasoning, ", ")
			if levels == "" {
				levels = "Not verified"
			}
			fmt.Fprintf(&b, "| `%s` | %s | %s | [Native ID](%s) |\n", esc(s.key), esc(s.harness), levels, esc(s.url))
		}
		b.WriteString("\nVerify native resource support and add conversion fixtures before merging. Inventory evidence alone does not prove resource support.\n\n")
	}
	for _, s := range r.Sources {
		if s.Status == "unknown" {
			unknownItems = append(unknownItems, fmt.Sprintf("**%s**: no freshness conclusion (%s)", esc(s.Name), esc(s.URL)))
		}
		for _, f := range s.Findings {
			if slices.Contains(reviewOnlyCodes, f.Code) {
				reviewItems = append(reviewItems, fmt.Sprintf("**%s** %s `%s`: %s", esc(s.Name), esc(f.Code), esc(f.Model), esc(f.Message)))
			}
		}
	}
	section("Needs a manual catalog entry", p.manual)
	if len(p.unconfirmed) != 0 {
		fmt.Fprintf(&b, "<details><summary>%d unconfirmed Devin families</summary>\n\n[Third-party listing](%s) only, not native IDs: %s.\n\n</details>\n\n", len(p.unconfirmed), devinListing, strings.Join(p.unconfirmed, ", "))
	}
	section("Collisions with existing keys (not changed)", p.collisions)
	section("Evidence drift requiring review (baselines unchanged)", evidenceItems)
	section("Sources without a freshness conclusion", unknownItems)
	section("Evidence digests skipped", skippedItems)
	if len(reviewItems) != 0 {
		fmt.Fprintf(&b, "<details><summary>%d other findings (no removals)</summary>\n\n", len(reviewItems))
		section("Review only", reviewItems)
		b.WriteString("</details>\n\n")
	}
	if len(p.stubs) == 0 {
		b.WriteString("No catalog changes proposed; no pull request will be opened. Review the audit evidence before manually updating any baseline.\n")
	}
	_, err := io.WriteString(out, b.String())
	return err
}

func short(digest string) string {
	if len(digest) > 12 {
		return digest[:12]
	}
	return digest
}
