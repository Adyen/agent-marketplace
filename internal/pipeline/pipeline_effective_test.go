package pipeline

import (
	"github.com/Adyen/agent-marketplace/internal/resolver"
)

func hasResolvedSkill(resolved []resolver.ResolvedArtifact, name string) bool {
	for _, r := range resolved {
		if r.Name == name {
			return true
		}
	}
	return false
}
