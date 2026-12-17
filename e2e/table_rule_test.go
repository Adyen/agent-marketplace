package e2e_test

func init() {
	ruleFiles := map[string]string{
		"skills/rule-companion/SKILL.md": "---\nname: rule-companion\ndescription: Skill beside the rules\n---\n# Companion\n",
		"rules/plain-rule.md":            "# Plain rule\n\nKeep answers short.\n",
		"rules/scoped-rule.mdc":          "---\nglobs: \"src/**/*.{ts,tsx}, **/*.go\"\n---\n# Scoped rule\n\nRun gofmt.\n",
		"rules/always-rule.mdc":          "---\nalwaysApply: true\nglobs: \"**/*.go\"\n---\n# Always rule\n\nRun the tests.\n",
		"rules/described-rule.mdc":       "---\ndescription: Use for migrations\n---\n# Described rule\n\nMigrations only move forward.\n",
	}

	// spec: harness-compilation/repository-sync-installs-rules-for-devin-cli-and-claude-code
	// spec: harness-compilation/unselected-rules-are-removed-and-handwritten-rules-are-kept
	testTable = append(testTable, TestCase{
		Name: "rule/repo_devin_claude_install_and_remove",
		Registries: []RegistryDef{
			{Name: "rule-repo", Files: ruleFiles},
		},
		GlobalCfg: v4(
			"harnesses:",
			"  - devin",
			"  - claude",
			"sources: {}",
		),
		RepoCfg: v4(
			"sources: {team: {git: '{{REG:rule-repo}}', ref: main, source_harness: factory}}",
			"resources: {team: {all: true}}",
		),
		Steps: []Step{
			writeFile("./.devin/rules/handwritten.md", "---\ntrigger: always_on\n---\n# Mine\n"),
			writeFile("./.claude/rules/handwritten.md", "# Mine\n"),
			ok("sync").
				out("rule.claude.metadata-dropped").
				notOut("rule.devin.unsupported").
				has("./.devin/rules/plain-rule.md", "---\ntrigger: manual\n---\n# Plain rule\n\nKeep answers short.\n").
				has("./.devin/rules/scoped-rule.md", "---\ntrigger: glob\nglobs:\n  - src/**/*.{ts,tsx}\n  - '**/*.go'\n---\n# Scoped rule\n").
				has("./.devin/rules/always-rule.md", "---\ntrigger: always_on\n---\n# Always rule\n").
				has("./.devin/rules/described-rule.md", "---\ntrigger: model_decision\ndescription: Use for migrations\n---\n# Described rule\n").
				has("./.claude/rules/scoped-rule.md", "---\npaths:\n  - src/**/*.{ts,tsx}\n  - '**/*.go'\n---\n# Scoped rule\n").
				lacks("./.claude/rules/plain-rule.md", "---").
				has("./.claude/rules/plain-rule.md", "# Plain rule\n\nKeep answers short.\n").
				lacks("./.claude/rules/always-rule.md", "---").
				has("./.claude/rules/always-rule.md", "# Always rule\n\nRun the tests.\n").
				lacks("./.claude/rules/described-rule.md", "---").
				has("./.claude/rules/described-rule.md", "# Described rule\n\nMigrations only move forward.\n"),
			// A step keeps one absent substring per path, so the description
			// is checked here and the frontmatter delimiter in the step above.
			exits(0, "sync", "--check").
				lacks("./.claude/rules/described-rule.md", "Use for migrations").
				unchanged("./.devin/rules/plain-rule.md", "./.devin/rules/scoped-rule.md", "./.claude/rules/plain-rule.md", "./.claude/rules/scoped-rule.md"),
			writeRepoCfg(v4("sources: {}")),
			ok("sync").
				absent(
					"./.devin/rules/plain-rule.md", "./.devin/rules/scoped-rule.md", "./.devin/rules/always-rule.md", "./.devin/rules/described-rule.md",
					"./.claude/rules/plain-rule.md", "./.claude/rules/scoped-rule.md", "./.claude/rules/always-rule.md", "./.claude/rules/described-rule.md",
				).
				has("./.devin/rules/handwritten.md", "---\ntrigger: always_on\n---\n# Mine\n").
				has("./.claude/rules/handwritten.md", "# Mine\n"),
		},
	})

	// spec: harness-compilation/machine-sync-installs-rules-for-claude-code-only
	testTable = append(testTable, TestCase{
		Name: "rule/machine_claude_installs_devin_warns",
		Registries: []RegistryDef{
			{Name: "rule-machine", Files: ruleFiles},
		},
		GlobalCfg: v4(
			"harnesses:",
			"  - devin",
			"  - claude",
			"sources: {team: {git: '{{REG:rule-machine}}', ref: main, source_harness: factory}}",
			"resources: {team: {all: true}}",
		),
		Steps: []Step{
			ok("sync").
				out("rule.devin.unsupported").
				has("~/.claude/rules/scoped-rule.md", "---\npaths:\n  - src/**/*.{ts,tsx}\n  - '**/*.go'\n---\n# Scoped rule\n").
				lacks("~/.claude/rules/plain-rule.md", "---").
				has("~/.claude/rules/plain-rule.md", "# Plain rule\n\nKeep answers short.\n").
				lacks("~/.claude/rules/always-rule.md", "---").
				has("~/.claude/rules/always-rule.md", "# Always rule\n\nRun the tests.\n").
				exists("~/.config/devin/skills/rule-companion/SKILL.md").
				absent("~/.config/devin/rules", "~/.devin/rules", "./.devin/rules", "./.claude/rules"),
			exits(0, "sync", "--check").
				unchanged("~/.claude/rules/plain-rule.md", "~/.claude/rules/scoped-rule.md").
				absent("~/.config/devin/rules", "~/.devin/rules"),
		},
	})
}
