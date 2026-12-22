package targetprofile

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
)

const herdrDevelopmentNames = `["test_*", "*.d.ts", jsconfig.json, __pycache__, node_modules, .DS_Store]`

const herdrAppProfileYAML = `apiVersion: agent-marketplace.io/adapter/v1
id: herdr-app
label: Herdr App
platforms: [macos, linux]
roots:
  user:
    override: HERDR_APP_HOME
    default:
      macos: {base: home, path: .config/herdr-app}
      linux: {base: xdg-config, path: herdr-app}
    allowed_bases: [home, xdg-config]
host:
  executable: herdr-app
  version_probe: {argv: [--version], pattern: '(\d+\.\d+\.\d+)'}
  verified: [{range: ">=1.0.0 <2.0.0", date: 2026-11-28, evidence: published-release-notes}]
  shipped:
    mod: [built-in-manager]
    layout: [default]
checks:
  initial-load: {scope: eager-package-load, argv: [check, "{subject}"], subject: {under: mods, component: package-name}}
aggregates:
  keys: {file: keys.json, format: json, fragment: keys.json, containers: [global, terminal, "layout:*", "mod:*"], on_edit: cede}
  programs: {file: programs.json, format: json, fragment: programs.json, containers: [programs], on_edit: restore}
kinds:
  mod:
    deliver: place
    into: [mods/]
    verify: initial-load
    aggregates: [keys]
    ingest:
      - marker: plugins/*/*/mods/*/mod.json
        name: directory
        into: mods/{name}/
        metadata: plugin.json
        owner_up: 2
        display: [README.md, RECIPE.md, preview.png]
        exclude_names: ` + herdrDevelopmentNames + `
        exclude: [skills, .agents]
        fragments: {keys: keys.json}
      - marker: mods/*/mod.json
        name: directory
        into: mods/{name}/
        metadata: plugin.json
        display: [README.md, RECIPE.md, preview.png]
        exclude_names: ` + herdrDevelopmentNames + `
        exclude: [skills, .agents]
        fragments: {keys: keys.json}
      - marker: mod.json
        name: manifest
        into: mods/{name}/
        metadata: plugin.json
        display: [README.md, RECIPE.md, preview.png]
        exclude_names: ` + herdrDevelopmentNames + `
        exclude: [.agents, mods, plugins, skills, resources, install.sh]
        fragments: {keys: keys.json}
  layout: {deliver: place, into: [layouts/, mods/], support_files: [review-prompt.md], aggregates: [keys]}
  theme: {deliver: place, into: [themes/]}
  icons: {deliver: place, into: [icons/], aggregates: [programs]}
  shortcuts: {deliver: place, aggregates: [keys]}
`

type builtinProfileEntry struct {
	targetID string
	yaml     string
}

var builtinProfileLookup = map[string]builtinProfileEntry{
	"herdr-app": {targetID: "herdr-app", yaml: herdrAppProfileYAML},
}

func BuiltinProfileIDs() []string {
	ids := make([]string, 0, len(builtinProfileLookup))
	for id := range builtinProfileLookup {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// BuiltinProfile returns the exact bytes and identity of a shipped target profile.
func BuiltinProfile(targetID string) ([]byte, Identity, error) {
	entry, ok := builtinProfileLookup[targetID]
	if !ok {
		return nil, Identity{}, fmt.Errorf("marketplace.profile.unavailable: no built-in profile for target %s", targetID)
	}
	raw := []byte(entry.yaml)
	digest := sha256.Sum256(raw)
	identity := Identity{
		TargetID: entry.targetID, SourceID: "builtin:agent-marketplace",
		RevisionDigest: "sha256:" + hex.EncodeToString(digest[:]),
	}
	if _, err := Parse(raw, identity); err != nil {
		return nil, Identity{}, fmt.Errorf("validate built-in profile %s: %w", entry.targetID, err)
	}
	return raw, identity, nil
}
