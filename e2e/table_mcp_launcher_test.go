package e2e_test

func init() {
	launcherServer := func(body string) []RegistryDef {
		return []RegistryDef{{Name: "launcher", Files: map[string]string{
			".mcp.json":                          `{"mcpServers":{"demo":{"type":"http","url":"https://gateway.example/demo/mcp"` + body + `}}}`,
			"collections/bundle/COLLECTION.yaml": "name: bundle\nresources:\n  - {kind: mcp, name: demo}\n",
		}}}
	}
	selected := v4(
		"harnesses: [factory]",
		"sources: {team: {git: '{{REG:launcher}}', ref: main}}",
		"resources: {team: {include: [mcp/demo]}}",
	)

	// spec: mcp-launchers/launcher-output-is-independent-of-header-order
	testTable = append(testTable, TestCase{
		Name:       "mcp_launcher/header_order",
		Registries: launcherServer(`,"headers":{"X-Two":"${TWO}","x-one":"${ONE}"}`),
		OrgCfg:     v4(launcherPolicy),
		GlobalCfg:  selected,
		Steps: []Step{
			ok("sync").has("~/.factory/mcp.json", "x-one=ONE"),
			push("launcher", launcherServer(`,"headers":{"x-one":"${ONE}","X-Two":"${TWO}"}`)[0].Files),
			ok("update").unchanged("~/.factory/mcp.json"),
			ok("sync", "--check").unchanged("~/.factory/mcp.json"),
		},
	})

	// spec: mcp-launchers/collection-members-use-the-launcher
	testTable = append(testTable, TestCase{
		Name:       "mcp_launcher/collection_member",
		Registries: launcherServer(""),
		OrgCfg:     v4("mcp_launchers: [{origin: 'https://gateway.example:0443', command: /opt/bin/launch}]"),
		GlobalCfg: v4(
			"harnesses: [factory]",
			"sources: {team: {git: '{{REG:launcher}}', ref: main}}",
			"resources: {team: {include: [collection/bundle]}}",
		),
		Steps: []Step{
			ok("sync").has("~/.factory/mcp.json", `"command": "/opt/bin/launch"`).lacks("~/.factory/mcp.json", `"type"`),
			ok("sync", "--check"),
		},
	})

	// spec: mcp-launchers/unsupported-server-configuration-stays-remote-with-a-warning
	testTable = append(testTable, TestCase{
		Name:       "mcp_launcher/literal_header_stays_remote",
		Registries: launcherServer(`,"headers":{"X-Key":"literal-value"}`),
		OrgCfg:     v4(launcherPolicy),
		GlobalCfg:  selected,
		Steps: []Step{
			ok("sync").out("mcp.launcher-not-applied", "mcp/demo").notOut("literal-value").
				has("~/.factory/mcp.json", `"type": "http"`).lacks("~/.factory/mcp.json", "/opt/bin/launch"),
			ok("sync", "--check").out("mcp.launcher-not-applied").notOut("literal-value"),
			ok("status").out("mcp.launcher-not-applied").notOut("literal-value"),
			ok("list").out("mcp.launcher-not-applied").notOut("literal-value"),
		},
	})

	// spec: mcp-launchers/invalid-launcher-entries-are-refused
	testTable = append(testTable, TestCase{
		Name:       "mcp_launcher/invalid_policy",
		Registries: launcherServer(""),
		OrgCfg:     v4("mcp_launchers: [{origin: 'https://gateway.example/mcp', command: launch}]"),
		GlobalCfg:  selected,
		Steps: []Step{
			exits(1, "sync").out("v4.auxiliary", "mcp_launchers[0].origin").absent("~/.factory/mcp.json", "~/.agents/lock.yaml"),
		},
	})

	// spec: mcp-launchers/launcher-policy-is-refused-outside-the-organization-layer
	testTable = append(testTable, TestCase{
		Name:       "mcp_launcher/outside_organization",
		Registries: launcherServer(""),
		GlobalCfg:  selected,
		Steps: []Step{
			writeRepoCfg(v4("mcp_launchers: []")).then("sync").exit(1).out("v4.layer-field", "mcp_launchers").absent("~/.factory/mcp.json"),
			writeRepoCfg(v4()).then("sync").pass().exists("~/.factory/mcp.json"),
			writeLocalCfg(v4("mcp_launchers:")).then("sync").exit(1).out("v4.layer-field", "mcp_launchers").unchanged("~/.factory/mcp.json"),
		},
	})
}
