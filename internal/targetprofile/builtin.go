package targetprofile

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

const herdrAppProfileYAML = `apiVersion: agent-marketplace.io/target-profile/v1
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
kinds:
  mod: {deliver: place, into: [mods/], verify: initial-load}
  layout: {deliver: place, into: [layouts/, mods/], support_files: [review-prompt.md]}
  theme: {deliver: place, into: [themes/]}
`

// BuiltinProfile returns the exact bytes and identity of a shipped target profile.
func BuiltinProfile(targetID string) ([]byte, Identity, error) {
	if targetID != "herdr-app" {
		return nil, Identity{}, fmt.Errorf("marketplace.profile.unavailable: no built-in profile for target %s", targetID)
	}
	raw := []byte(herdrAppProfileYAML)
	digest := sha256.Sum256(raw)
	identity := Identity{
		TargetID: targetID, SourceID: "builtin:agent-marketplace",
		RevisionDigest: "sha256:" + hex.EncodeToString(digest[:]),
	}
	if _, err := Parse(raw, identity); err != nil {
		return nil, Identity{}, fmt.Errorf("validate built-in profile %s: %w", targetID, err)
	}
	return raw, identity, nil
}
