package resolver

import (
	"github.com/Adyen/agent-marketplace/internal/skill"
)

// malformedFixture builds a per-catalog malformed set for one registry key.
func malformedFixture(catalogKey string, entries ...skill.MalformedSkill) map[string][]skill.MalformedSkill {
	return map[string][]skill.MalformedSkill{catalogKey: entries}
}
