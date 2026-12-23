package e2e_test

func init() {
	standalone := hostedFactoryFixture()
	standalone.Files["teams/.factory-plugin/marketplace.json"] = `{"name":"team","plugins":[{"name":"golden-path","source":"./development/plugins/golden-path"},{"name":"tools","source":"./tools"}]}`
	standalone.Files["teams/tools/.factory-plugin/plugin.json"] = `{"name":"tools","license":"MIT"}`
	standalone.Files["teams/tools/mcp.json"] = `{"mcpServers":{"docs":{"command":"fixture-server"}}}`
	standalone.Files[hostedFactoryPackage+"collections/onboarding/COLLECTION.yaml"] = "name: onboarding\nversion: 1.0.0\nresources:\n  - kind: mcp\n    name: docs\n"
	// spec: marketplace-publication/standalone-selection-from-a-factory-package
	testTable = append(testTable, TestCase{
		Name:         "marketplace/hosted_factory_standalone",
		Marketplaces: []MarketplaceDef{{Name: "awesome-ai", Registry: standalone}},
		RepoCfg: v4(
			"harnesses: [factory]",
			"sources: {marketplace: {marketplace: '{{MKT:awesome-ai}}'}}",
			"resources: {marketplace: {include: [awesome-ai/collection/onboarding, awesome-ai/skill/package-member]}}",
		),
		Steps: []Step{
			ok("update"),
			ok("sync", "--locked").has("./.factory/skills/package-member/SKILL.md", "First package revision").
				has("./.factory/mcp.json", "fixture-server").
				absent("./.factory/skills/golden-path-package-member"),
		},
	})

	// spec: plugin-packages/remove-without-taking-ownership
	// spec: plugin-packages/install-and-update-one-hosted-package
	testTable = append(testTable, TestCase{
		Name:         "marketplace/hosted_factory_plugin_lifecycle",
		Marketplaces: []MarketplaceDef{{Name: "awesome-ai", Registry: hostedFactoryFixture()}},
		RepoCfg: v4(
			"harnesses: [factory]",
			"sources: {marketplace: {marketplace: '{{MKT:awesome-ai}}'}}",
			"resources: {marketplace: {include: [awesome-ai/skill/golden-path]}}",
		),
		LocalCfg: v4(
			"sources: {local-kit: {directory: ./vendor/local-kit, format: factory-plugin}}",
			"resources: {local-kit: {include: [plugin/local-kit]}}",
		),
		Steps: []Step{
			writeFile("./vendor/local-kit/.factory-plugin/plugin.json", `{"name":"local-kit"}`),
			writeFile("./vendor/local-kit/skills/local-member/SKILL.md", "---\nname: local-member\ndescription: Local member\n---\nExisting local plugin\n"),
			writeFile("./.factory/skills/handwritten/SKILL.md", "Handwritten file\n"),
			ok("sync").has("./.factory/skills/golden-path/SKILL.md", "Independent skill"),
			ok("search", "--marketplace", "marketplace", "--kind", "plugin", "--output", "json", "golden-path").
				out(`"kind": "plugin"`, `"name": "golden-path"`).notOut(`"kind": "skill"`, "package-member"),
			ok("install", "--scope", "repo", "marketplace:awesome-ai/plugin/golden-path", "--yes").
				absent("./.factory/skills/package-member").
				has("./.agents/config.yaml", "awesome-ai/plugin/golden-path").
				has("./.agents/lock.yaml", "kind: plugin").
				has("./.factory/skills/golden-path-package-member/SKILL.md", "First package revision"),
			push("awesome-ai", map[string]string{
				"teams/development/plugins/golden-path/skills/package-member/SKILL.md": "---\nname: package-member\ndescription: Member one\n---\nSecond package revision\n",
				"teams/development/plugins/golden-path/skills/added-member/SKILL.md":   "---\nname: added-member\ndescription: Member two\n---\nAdded on explicit update\n",
			}),
			reindex("awesome-ai"),
			ok("sync", "--locked").unchanged("./.agents/lock.yaml", "./.agents/config.yaml").
				has("./.factory/skills/golden-path-package-member/SKILL.md", "First package revision").
				absent("./.factory/skills/golden-path-added-member"),
			ok("update").
				has("./.factory/skills/golden-path-package-member/SKILL.md", "Second package revision").
				has("./.factory/skills/golden-path-added-member/SKILL.md", "Added on explicit update"),
			writeFile("./.factory/skills/golden-path-package-member/user-notes.md", "User notes alongside the package output\n"),
			ok("remove", "--scope", "repo", "--kind", "plugin", "golden-path").
				absent("./.factory/skills/golden-path-package-member/SKILL.md", "./.factory/skills/golden-path-added-member/SKILL.md").
				has("./.factory/skills/golden-path/SKILL.md", "Independent skill").
				has("./.factory/skills/local-kit-local-member/SKILL.md", "Existing local plugin").
				unchanged("./.factory/skills/handwritten/SKILL.md", "./.factory/skills/golden-path-package-member/user-notes.md", "./.agents/config.local.yaml"),
		},
	})

	hostedPluginConfig := func(options string) string {
		return v4(
			"harnesses: [cursor]",
			"sources: {marketplace: {marketplace: '{{MKT:awesome-ai}}'}}",
			"resources: {marketplace: {include: [{awesome-ai/plugin/golden-path: "+options+"}]}}",
		)
	}
	hostedPlugin := hostedFactoryFixture()
	hostedPlugin.Files[hostedFactoryPackage+"skills/retained-member/SKILL.md"] = "---\nname: retained-member\ndescription: Retained member\n---\nKeep this member\n"
	// spec: plugin-packages/install-and-update-one-hosted-package
	// spec: plugin-delivery/native-delivery-never-falls-back-to-decomposed-output
	// spec: plugin-packages/exclusion-of-an-unknown-member-is-refused
	testTable = append(testTable, TestCase{
		Name:         "marketplace/hosted_factory_plugin_options",
		Marketplaces: []MarketplaceDef{{Name: "awesome-ai", Registry: hostedPlugin}},
		RepoCfg:      hostedPluginConfig("{delivery: native}"),
		Steps: []Step{
			exits(1, "sync").out("plugin.delivery.native-unverified").
				absent("./.cursor/skills/golden-path-package-member", "./.cursor/skills/golden-path-retained-member"),
			writeRepoCfg(hostedPluginConfig("{delivery: decompose}")),
			ok("sync").has("./.cursor/skills/golden-path-package-member/SKILL.md", "First package revision").
				has("./.cursor/skills/golden-path-retained-member/SKILL.md", "Keep this member"),
			writeRepoCfg(hostedPluginConfig("{delivery: decompose, exclude: [skill/package-member]}")),
			ok("sync").absent("./.cursor/skills/golden-path-package-member/SKILL.md").
				has("./.cursor/skills/golden-path-retained-member/SKILL.md", "Keep this member"),
			writeRepoCfg(hostedPluginConfig("{exclude: [skill/not-a-member]}")),
			exits(1, "sync").out("plugin.member.unknown-exclusion").
				unchanged("./.agents/config.yaml", "./.agents/lock.yaml", "./.cursor/skills"),
		},
	})

	// spec: deployed-acquisition-locks/check-reports-every-selected-unrecorded-registration-scope
	testTable = append(testTable, TestCase{
		Name: "lock/check_all_unrecorded_registration_scopes",
		GlobalCfg: v4(
			"harnesses: [factory]",
			"sources: {hosted: {marketplace: https://unrecorded.invalid}}",
		),
		RepoCfg:  v4("sources: {hosted: {marketplace: https://unrecorded.invalid}}"),
		LocalCfg: v4("sources: {hosted: {marketplace: https://unrecorded.invalid}}"),
		Steps: []Step{
			exits(1, "lock", "--check").
				out(`lock.change-required: user lock "`, `lock.change-required: repo lock "`, `lock.change-required: local lock "`, "https://unrecorded.invalid").
				absent("~/.agents/lock.yaml", "./.agents/lock.yaml", "./.agents/lock.local.yaml").
				unchanged("~/.agents", "./.agents"),
			exits(1, "lock", "--check", "--scope", "repo").
				out(`lock.change-required: repo lock "`).
				notOut(`lock.change-required: user lock "`, `lock.change-required: local lock "`).
				absent("~/.agents/lock.yaml", "./.agents/lock.yaml", "./.agents/lock.local.yaml").
				unchanged("~/.agents", "./.agents"),
		},
	})

	testTable = append(testTable, TestCase{
		Name:       "locks/unlocked_organization_sync_parity",
		Desc:       "Given an organization registry without a lock, when syncing and checking repeatedly, then resources stay synced without creating an organization lock.",
		Registries: []RegistryDef{{Name: "org-parity", Skills: []Skill{{Name: "review"}}}},
		OrgCfg: v4(
			"harnesses: [factory]",
			"sources: {team: {git: '{{REG:org-parity}}', ref: main}}",
			"resources: {team: {all: true, required: true}}",
		),
		Steps: []Step{
			ok("sync").symlinks("~/.factory/skills/review"),
			ok("sync", "--check").unchanged("~/.factory/skills"),
			ok("status").unchanged("~/.factory/skills"),
			ok("sync", "--locked").unchanged("~/.factory/skills"),
			ok("sync", "--offline").unchanged("~/.factory/skills"),
			ok("sync").absent("/etc/agent-marketplace/lock.yaml").unchanged("~/.factory/skills"),
		},
	})

	testTable = append(testTable, TestCase{
		Name:       "locks/equivalent_auto_explicit_inspection",
		Desc:       "Given equivalent auto and explicit registry roots, When lock check, list and status run in either entry order, Then inspection agrees with reconciliation without changing config or locks",
		Registries: []RegistryDef{{Name: "equivalent-roots", Skills: []Skill{{Name: "review", Description: "Review changes"}}, Files: map[string]string{".claude-plugin/plugin.json": `{"name":"equivalent-roots"}`}}},
		RepoCfg: v4(
			"harnesses: [factory]",
			"sources:",
			"  auto: {git: '{{REG:equivalent-roots}}', ref: main}",
			"  explicit: {git: '{{REG:equivalent-roots}}', ref: main, source_harness: claude}",
		),
		Steps: []Step{
			ok("lock", "--scope", "repo"),
			ok("lock", "--check", "--scope", "repo").unchanged("./.agents/config.yaml", "./.agents/lock.yaml"),
			ok("list").out("review").unchanged("./.agents/config.yaml", "./.agents/lock.yaml"),
			ok("status").out("EXACT REGISTRY LOCKS", "available").unchanged("./.agents/config.yaml", "./.agents/lock.yaml"),
			writeRepoCfg(v4(
				"harnesses: [factory]",
				"sources:",
				"  explicit: {git: '{{REG:equivalent-roots}}', ref: main, source_harness: claude}",
				"  auto: {git: '{{REG:equivalent-roots}}', ref: main}",
			)),
			ok("lock", "--check", "--scope", "repo").unchanged("./.agents/config.yaml", "./.agents/lock.yaml"),
			ok("list").out("review").unchanged("./.agents/config.yaml", "./.agents/lock.yaml"),
			ok("status").out("EXACT REGISTRY LOCKS", "available").unchanged("./.agents/config.yaml", "./.agents/lock.yaml"),
		},
	})

	testTable = append(testTable, TestCase{
		Name:       "update/verbose_registry_summary_repo_only",
		Desc:       "Given an unchanged Git registry selected only by repository config, When updating with verbose output, Then the CLI reports the configured entry without claiming its revision changed",
		Registries: []RegistryDef{{Name: "update-output", Skills: []Skill{{Name: "review"}}}},
		RepoCfg: v4(
			"harnesses: [factory]",
			"sources: {team: {git: '{{REG:update-output}}', ref: main}}",
			"resources: {team: {include: [skill/review]}}",
		),
		Steps: []Step{
			ok("sync").symlinks("./.factory/skills/review"),
			ok("update", "--verbose").
				out("Configured registry entries: 1", "Marketplace pins updated: 0").
				notOut("Organization-managed Marketplace pins:").
				symlinks("./.factory/skills/review"),
		},
	})

	testTable = append(testTable, TestCase{
		Name:       "update/verbose_registry_summary_user_and_repo",
		Desc:       "Given v4 user config with a harness target and v4 repository config with an unchanged Git source, When updating with verbose output, Then the CLI reports the configured entry without claiming its revision changed",
		Registries: []RegistryDef{{Name: "update-output-v4", Skills: []Skill{{Name: "review"}}}},
		RepoCfg: v4(
			"sources:",
			"  tools: {git: '{{REG:update-output-v4}}', ref: main}",
			"resources:",
			"  tools: {include: [skill/review]}",
		),
		Steps: []Step{
			ok("sync").symlinks("./.factory/skills/review"),
			ok("update", "--verbose").
				out("Configured registry entries: 1", "Marketplace pins updated: 0").
				notOut("Organization-managed Marketplace pins:").
				symlinks("./.factory/skills/review"),
		},
	})

	// spec: status-reporting/synced-marketplace-selection-appears-in-synced-resources
	testTable = append(testTable, TestCase{
		Name:         "marketplace/install_sync_status",
		Marketplaces: []MarketplaceDef{{Name: "hub", Registry: tableMarketplaceRegistry(Skill{Name: "selected", Description: "Selected Marketplace skill"})}},
		RepoCfg: v4(
			"harnesses: [factory]",
			"sources: {hub: {marketplace: '{{MKT:hub}}'}}",
		),
		Steps: []Step{
			ok("install", "--scope", "repo", "hub:hub/skill/selected", "--yes"),
			ok("sync").exists("./.factory/skills/selected/SKILL.md"),
			ok("sync", "--check"),
			ok("status").out("SYNCED RESOURCES", "selected").notOut("orphan", "pending removal"),
		},
	})

	// spec: deployed-acquisition-locks/strict-sync-reports-optional-removed-selection-after-installing-remaining
	testTable = append(testTable, TestCase{
		Name: "marketplace/strict_sync_after_optional_unrecorded_404",
		Marketplaces: []MarketplaceDef{{Name: "hub", Registry: tableMarketplaceRegistry(
			Skill{Name: "keep", Description: "Available Marketplace skill"},
		)}},
		RepoCfg: v4(
			"harnesses: [factory]",
			"sources: {hub: {marketplace: '{{MKT:hub}}'}}",
			"resources: {hub: {include: [hub/skill/gone, hub/skill/keep]}}",
		),
		Steps: []Step{
			exits(1, "sync", "--strict").
				out("marketplace resource hub/skill/gone", "agent-marketplace remove gone").
				unchanged("./.agents/config.yaml").
				has("./.agents/lock.yaml", "name: keep").
				lacks("./.agents/lock.yaml", "name: gone").
				has("./.factory/skills/keep/SKILL.md", "Available Marketplace skill").
				absent("./.factory/skills/gone/SKILL.md"),
			exits(1, "sync", "--strict").
				out("marketplace resource hub/skill/gone", "agent-marketplace remove gone").
				unchanged("./.agents/config.yaml", "./.agents/lock.yaml").
				has("./.factory/skills/keep/SKILL.md", "Available Marketplace skill").
				absent("./.factory/skills/gone/SKILL.md"),
		},
	})

	// spec: resource-removal/organization-member-opt-out-disambiguates-kind-and-scope
	testTable = append(testTable, TestCase{
		Name: "marketplace/remove_repo_selection_ambiguous_with_org_collection_member",
		Marketplaces: []MarketplaceDef{{Name: "hub", Registry: RegistryDef{Files: map[string]string{
			"skills/review/SKILL.md":           "---\nname: review\ndescription: Review skill\nlicense: MIT\n---\nReview skill body\n",
			"collections/team/COLLECTION.yaml": "name: team\nversion: \"1.0\"\ndescription: Organization team\nresources:\n  - name: review\n    kind: skill\n",
		}}}},
		OrgCfg: v4(
			"harnesses: [factory]",
			"sources: {org: {marketplace: '{{MKT:hub}}'}}",
			"resources: {org: {include: [hub/collection/team]}}",
		),
		RepoCfg: v4("harnesses: [factory]"),
		Steps: []Step{
			ok("sync").
				has("~/.factory/skills/review/SKILL.md", "Review skill body").
				absent("./.agents/lock.yaml", "./.factory/skills/review/SKILL.md", "/etc/agent-marketplace/lock.yaml"),
			writeRepoCfg(v4(
				"harnesses: [factory]",
				"sources: {repo: {marketplace: '{{MKT:hub}}'}}",
				"resources: {repo: {include: [hub/skill/review]}}",
			)).absent("./.agents/lock.yaml"),
			exits(1, "remove", "review").
				out("--scope").
				unchanged("./.agents/config.yaml", "/etc/agent-marketplace/config.yaml", "~/.factory/skills/review/SKILL.md").
				absent("./.agents/lock.yaml", "/etc/agent-marketplace/lock.yaml", "./.factory/skills/review/SKILL.md"),
			ok("remove", "review", "--scope", "repo").
				lacks("./.agents/config.yaml", "hub/skill/review").
				absent("./.factory/skills/review/SKILL.md", "/etc/agent-marketplace/lock.yaml").
				unchanged("/etc/agent-marketplace/config.yaml", "~/.agents/config.yaml", "~/.factory/skills/review/SKILL.md"),
		},
	})

	// spec: marketplace-analysis/rejected-non-utf-8-support-cannot-be-installed
	testTable = append(testTable, TestCase{
		Name: "marketplace/reject_non_utf8_support",
		Marketplaces: []MarketplaceDef{{Name: "hub", Registry: RegistryDef{
			Files: map[string]string{
				"skills/clean/SKILL.md":    "---\nname: clean\ndescription: Clean control\nlicense: MIT\n---\nReview carefully.\n",
				"skills/rejected/SKILL.md": "---\nname: rejected\ndescription: Invalid support\nlicense: MIT\n---\nRun bash run.\n",
				"skills/rejected/run":      "# \x1b[31m reviewed \u202e\n# \xff\necho ok\n",
			},
		}}},
		RepoCfg: v4(
			"harnesses: [factory]",
			"sources: {hub: {marketplace: '{{MKT:hub}}'}}",
		),
		Steps: []Step{
			ok("install", "--scope", "repo", "hub:hub/skill/clean", "--yes").
				exists("./.factory/skills/clean/SKILL.md"),
			exits(1, "install", "--scope", "repo", "hub:hub/skill/rejected", "--yes").
				out("assessment rejected").
				unchanged("./.agents/config.yaml", "./.agents/lock.yaml", "./.factory").
				absent("./.factory/skills/rejected"),
		},
	})

	// spec: update-output/default-organization-pin-output-omits-owner-guidance
	testTable = append(testTable, TestCase{
		Name: "marketplace/push_reindex_updates_consumer",
		Marketplaces: []MarketplaceDef{{Name: "hub", Registry: tableMarketplaceRegistry(
			Skill{Name: "current", Description: "User-managed pin"},
			Skill{Name: "organization", Description: "Organization-managed pin"},
			Skill{Name: "git-http", Description: "Git-over-HTTP source"},
		)}},
		RepoCfg: v4(
			"harnesses: [factory]",
			"sources:",
			"  hub: {marketplace: '{{MKT:hub}}'}",
			"  git-origin: {git: '{{GITHTTP:hub}}', ref: main}",
			"resources:",
			"  git-origin: {include: [skill/git-http]}",
		),
		OrgCfg: v4(
			"harnesses: [factory]",
			"sources:",
			"  organization: {marketplace: '{{MKT:hub}}'}",
			"resources:",
			"  organization: {include: [hub/skill/organization]}",
		),
		Steps: []Step{
			ok("sync").has("./.factory/skills/git-http/SKILL.md", "# git-http").has("~/.factory/skills/organization/SKILL.md", "# organization"),
			ok("install", "--scope", "repo", "hub:hub/skill/current", "--yes").has("./.factory/skills/current/SKILL.md", "# current"),
			push("hub", map[string]string{
				"skills/current/SKILL.md":      "---\nname: current\ndescription: User-managed pin\nlicense: MIT\n---\nRepository update\n",
				"skills/organization/SKILL.md": "---\nname: organization\ndescription: Organization-managed pin\nlicense: MIT\n---\nOrganization update\n",
			}),
			reindex("hub"),
			ok("update").
				out("Organization-managed Marketplace pins: 1 (not checked for newer revisions; pins unchanged)", "Use `agent-marketplace update --verbose` to list organization-managed pins.").
				notOut("Ask your organization config owner").
				absent("/etc/agent-marketplace/lock.yaml").
				unchanged("/etc/agent-marketplace/config.yaml").
				has("./.factory/skills/current/SKILL.md", "Repository update"),
			ok("sync", "--check"),
		},
	})

	// spec: resource-removal/remove-a-marketplace-pin-by-its-endpoint
	testTable = append(testTable, TestCase{
		Name:         "marketplace/remove_pin_by_endpoint_after_ambiguity",
		Marketplaces: []MarketplaceDef{{Name: "hub", Registry: tableMarketplaceRegistry(Skill{Name: "shared", Description: "Marketplace pin"})}},
		RepoCfg: v4(
			"harnesses: [factory]",
			"sources:",
			"  hub: {marketplace: '{{MKT:hub}}'}",
			"  missing: {directory: ./missing, source_harness: factory}",
			"resources:",
			"  missing: {include: [skill/shared, skill/keep]}",
		),
		Steps: []Step{
			writeFile("./missing/skills/keep/SKILL.md", "---\nname: keep\ndescription: Healthy sibling\n---\nKeep selected\n"),
			ok("sync").
				out(`skill "shared" was selected but not found`).
				absent("./.factory/skills/shared/SKILL.md").
				lacks("./.agents/config.yaml", "hub/skill/shared").
				lacks("./.agents/lock.yaml", "name: shared"),
			ok("sync", "--check"),
			ok("install", "--scope", "repo", "hub:hub/skill/shared", "--yes").
				unchanged("~/.agents/config.yaml").
				has("./.agents/config.yaml", "hub/skill/shared").
				has("./.agents/lock.yaml", "name: shared").
				has("./.factory/skills/shared/SKILL.md", "Marketplace pin"),
			ok("sync", "--check").exists("./.factory/skills/shared/SKILL.md"),
			exits(1, "remove", "shared").
				out(`--scope repo --from "{{MKT:hub}}"   (REPO)`).
				unchanged("./.agents/config.yaml", "./.agents/lock.yaml", "./.factory/skills/shared/SKILL.md"),
			ok("remove", "shared", "--scope", "repo", "--from", "{{MKT:hub}}").
				absent("./.factory/skills/shared/SKILL.md", "/etc/agent-marketplace/config.yaml", "/etc/agent-marketplace/lock.yaml").
				unchanged("~/.agents/config.yaml").
				has("./.agents/config.yaml", "skill/shared").
				has("./.agents/lock.yaml", "instance_id: hub-marketplace").
				lacks("./.agents/config.yaml", "hub/skill/shared").
				lacks("./.agents/lock.yaml", "name: shared"),
			ok("sync", "--check").absent("./.factory/skills/shared/SKILL.md"),
		},
	})

	// spec: resource-listing/selected-marketplace-collection-listed-enabled
	testTable = append(testTable, TestCase{
		Name: "marketplace/install_list_remove_collection",
		Marketplaces: []MarketplaceDef{{Name: "hub", Registry: RegistryDef{Files: map[string]string{
			"skills/member-skill/SKILL.md":            "---\nname: member-skill\ndescription: Collection skill\nlicense: MIT\n---\nCollection skill body\n",
			"commands/member-command.md":              "---\nname: member-command\ndescription: Collection command\n---\necho collection\n",
			"collections/team-bundle/COLLECTION.yaml": "name: team-bundle\nversion: \"1.0\"\ndescription: Marketplace collection\nresources:\n  - name: member-skill\n    kind: skill\n  - name: member-command\n    kind: command\n",
		}}}},
		RepoCfg: v4(
			"harnesses: [factory]",
			"sources: {hub: {marketplace: '{{MKT:hub}}'}}",
		),
		Steps: []Step{
			ok("install", "--scope", "repo", "hub:hub/collection/team-bundle", "--yes").
				exists("./.factory/commands/member-command.md").
				has("./.agents/config.yaml", "hub/collection/team-bundle").
				has("./.factory/skills/member-skill/SKILL.md", "Collection skill body"),
			ok("sync", "--check"),
			ok("list", "--kind", "collection").out("team-bundle", "enabled").notOut("available"),
			ok("remove", "team-bundle", "--kind", "collection").
				absent("./.factory/skills/member-skill", "./.factory/commands/member-command.md").
				lacks("./.agents/config.yaml", "hub/collection/team-bundle"),
			ok("sync", "--check"),
		},
	})

	// spec: deployed-acquisition-locks/existing-lock-gains-only-the-missing-registration-identity
	testTable = append(testTable, TestCase{
		Name: "marketplace/append_resource_free_registration_identity",
		Marketplaces: []MarketplaceDef{
			{Name: "first", Registry: tableMarketplaceRegistry(Skill{Name: "pinned", Description: "Original locked Marketplace skill"})},
			{Name: "second", Registry: tableMarketplaceRegistry(Skill{Name: "unselected", Description: "Unselected Marketplace skill"})},
		},
		RepoCfg: v4(
			"harnesses: [factory]",
			"sources:",
			"  first: {marketplace: '{{MKT:first}}'}",
			"resources:",
			"  first: {include: [first/skill/pinned]}",
		),
		Steps: []Step{
			ok("sync").has("./.agents/lock.yaml", "instance_id: first-marketplace"),
			Step{}.has("./.agents/lock.yaml", "name: pinned"),
			writeRepoCfg(v4(
				"harnesses: [factory]",
				"sources:",
				"  first: {marketplace: '{{MKT:first}}'}",
				"  second: {marketplace: '{{MKT:second}}'}",
				"resources:",
				"  first: {include: [first/skill/pinned]}",
			)).
				then("lock").
				pass().
				unchanged("./.agents/config.yaml").
				has("./.agents/lock.yaml", "instance_id: first-marketplace"),
			Step{}.has("./.agents/lock.yaml", "instance_id: second-marketplace"),
			Step{}.has("./.agents/lock.yaml", "name: pinned"),
			Step{}.lacks("./.agents/lock.yaml", "name: unselected"),
			ok("lock").unchanged("./.agents/lock.yaml", "./.agents/config.yaml"),
			ok("sync").unchanged("./.agents/lock.yaml", "./.agents/config.yaml"),
			ok("sync", "--locked").unchanged("./.agents/lock.yaml", "./.agents/config.yaml"),
			ok("sync", "--check").unchanged("./.agents/lock.yaml", "./.agents/config.yaml"),
		},
	})

	// spec: update-output/missing-resource-is-kept-while-other-pins-update
	// spec: update-output/lock-and-outputs-agree-after-a-partial-update
	testTable = append(testTable, TestCase{
		Name: "marketplace/update_other_pin_when_coordinate_disappears",
		Marketplaces: []MarketplaceDef{
			{Name: "changed-hub", Registry: tableMarketplaceRegistry(Skill{Name: "current", Description: "Current pin"})},
			{Name: "gone-hub", Registry: tableMarketplaceRegistry(Skill{Name: "gone", Description: "Missing pin"}, Skill{Name: "survivor", Description: "Keep registry indexed"})},
		},
		RepoCfg: v4(
			"harnesses: [factory]",
			"sources: {changed: {marketplace: '{{MKT:changed-hub}}'}}",
		),
		LocalCfg: v4("sources: {gone: {marketplace: '{{MKT:gone-hub}}'}}"),
		Steps: []Step{
			ok("install", "changed:changed-hub/skill/current", "--scope", "repo", "--yes").has("./.factory/skills/current/SKILL.md", "# current"),
			ok("install", "gone:gone-hub/skill/gone", "--scope", "local", "--yes").
				has("./.factory/skills/gone/SKILL.md", "# gone").
				has("./.agents/lock.local.yaml", "name: gone"),
			push("changed-hub", map[string]string{
				"skills/current/SKILL.md": "---\nname: current\ndescription: Changed current pin\nlicense: MIT\n---\nChanged pin content\n",
			}),
			push("gone-hub", map[string]string{
				"skills/gone/SKILL.md": "---\nname: renamed\ndescription: Renamed resource\nlicense: MIT\n---\nRenamed resource content\n",
			}),
			reindex("changed-hub"),
			reindex("gone-hub"),
			ok("sync").
				unchanged("./.agents/lock.local.yaml").
				has("./.factory/skills/current/SKILL.md", "# current").
				has("./.factory/skills/gone/SKILL.md", "# gone"),
			ok("update").
				out("Marketplace pins updated: 1", "{{MKT:gone-hub}}", "gone-hub-id/skill/gone", "pinned revision kept", "agent-marketplace remove gone").
				unchanged("./.agents/lock.local.yaml", "./.agents/config.local.yaml", "./.agents/config.yaml").
				has("./.factory/skills/current/SKILL.md", "Changed pin content").
				has("./.factory/skills/gone/SKILL.md", "# gone").
				has("./.agents/lock.local.yaml", "name: gone").
				has("./.agents/lock.yaml", "name: current").
				lacks("./.factory/skills/current/SKILL.md", "Current pin"),
			ok("sync", "--check").
				unchanged("./.agents/lock.local.yaml").
				has("./.factory/skills/current/SKILL.md", "Changed pin content").
				has("./.factory/skills/gone/SKILL.md", "# gone"),
		},
	})

	// spec: resource-selection/explicit-empty-user-target-list-selects-no-machine-targets
	testTable = append(testTable, TestCase{
		Name:         "marketplace/organization_pin_empty_machine_targets",
		Marketplaces: []MarketplaceDef{{Name: "hub", Registry: tableMarketplaceRegistry(Skill{Name: "org-skill", Description: "Organization skill"})}},
		OrgCfg: v4(
			"harnesses: [factory]",
			"sources: {organization: {marketplace: '{{MKT:hub}}'}}",
			"resources: {organization: {include: [hub/skill/org-skill]}}",
		),
		RepoCfg: v4("targets: [claude]"),
		Steps: []Step{
			writeFile("~/.agents/config.yaml", v4("targets: []")).then("sync").pass().
				absent("~/.factory/skills/org-skill", "~/.claude/skills/org-skill", "./.claude/skills/org-skill"),
			writeFile("~/.agents/config.yaml", v4()).then("sync").pass().
				exists("~/.factory/skills/org-skill/SKILL.md").absent("~/.claude/skills/org-skill", "./.claude/skills/org-skill"),
		},
	})

	// spec: status-reporting/organization-collection-members-are-not-orphaned-without-an-organization-lock
	testTable = append(testTable, TestCase{
		Name: "marketplace/organization_collection_status_without_lock",
		Marketplaces: []MarketplaceDef{{Name: "org-hub", Registry: RegistryDef{Files: map[string]string{
			"skills/org-member/SKILL.md":             "---\nname: org-member\ndescription: Organization collection member\nlicense: MIT\n---\nOrganization member body\n",
			"collections/org-bundle/COLLECTION.yaml": "name: org-bundle\nversion: \"1.0\"\ndescription: Organization collection\nresources:\n  - name: org-member\n    kind: skill\n",
		}}}},
		RepoCfg: v4("harnesses: [factory]"),
		OrgCfg: v4(
			"harnesses: [factory]",
			"sources:",
			"  organization: {marketplace: '{{MKT:org-hub}}'}",
			"resources:",
			"  organization: {include: [org-hub/collection/org-bundle]}",
		),
		Steps: []Step{
			ok("sync").absent("/etc/agent-marketplace/lock.yaml").has("~/.factory/skills/org-member/SKILL.md", "Organization member body"),
			ok("sync", "--check").absent("/etc/agent-marketplace/lock.yaml"),
			ok("status").
				out("org-member").
				notOut("orphan", "pending removal").
				absent("/etc/agent-marketplace/lock.yaml").
				unchanged("~/.agents/config.yaml", "./.agents/config.yaml", "/etc/agent-marketplace/config.yaml"),
		},
	})

	// spec: deployed-acquisition-locks/git-only-lock-gains-marketplace-evidence
	testTable = append(testTable, TestCase{
		Name:         "marketplace/git_lock_gains_marketplace_evidence",
		Registries:   []RegistryDef{{Name: "git-only", Skills: []Skill{{Name: "git-skill", Description: "Existing Git record"}}}},
		Marketplaces: []MarketplaceDef{{Name: "hub", Registry: tableMarketplaceRegistry(Skill{Name: "marketplace-skill", Description: "Marketplace evidence"})}},
		RepoCfg: v4(
			"harnesses: [factory]",
			"sources:",
			"  git: {git: '{{GITHTTP:git-only}}', ref: main}",
			"resources:",
			"  git: {include: [skill/git-skill]}",
		),
		Steps: []Step{
			ok("sync").has("./.agents/lock.yaml", "git-only").lacks("./.agents/lock.yaml", "instance_id: hub-marketplace"),
			Step{}.has("./.agents/lock.yaml", "ref: main"),
			writeRepoCfg(v4(
				"harnesses: [factory]",
				"sources:",
				"  git: {git: '{{GITHTTP:git-only}}', ref: main}",
				"  hub: {marketplace: '{{MKT:hub}}'}",
				"resources:",
				"  git: {include: [skill/git-skill]}",
				"  hub: {include: [hub/skill/marketplace-skill]}",
			)).
				then("sync").
				pass().
				exists("./.factory/skills/git-skill/SKILL.md", "./.factory/skills/marketplace-skill/SKILL.md").
				has("./.agents/lock.yaml", "instance_id: hub-marketplace"),
			Step{}.has("./.agents/lock.yaml", "git-only"),
			Step{}.has("./.agents/lock.yaml", "name: marketplace-skill"),
		},
	})
}
