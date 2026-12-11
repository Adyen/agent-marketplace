package resolver

const (
	monorepoURL     = "git@gitlab.example.com:org/shared-ai"
	collectionsHost = "git@example.com:agent-marketplace.git"
)

func findResolved(resolved []ResolvedArtifact, name string) *ResolvedArtifact {
	for i := range resolved {
		if resolved[i].Name == name {
			return &resolved[i]
		}
	}
	return nil
}
