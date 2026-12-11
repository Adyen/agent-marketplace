package materialize

const (
	// pruneWalkGood is a file the walk can prune: one marked entry to remove,
	// one handwritten entry to preserve.
	pruneWalkGood = "{\n" +
		"  \"mcpServers\": {\n" +
		"    \"managed\": {\"command\": \"m\", \"_managed_by\": \"agent-marketplace\"},\n" +
		"    \"user\": {\"command\": \"u\"}\n" +
		"  }\n" +
		"}\n"
		// pruneWalkGoodPruned is the exact expected result of pruning pruneWalkGood.
	pruneWalkGoodPruned = "{\n" +
		"  \"mcpServers\": {\n" +
		"    \"user\": {\"command\": \"u\"}\n" +
		"  }\n" +
		"}\n"
)
