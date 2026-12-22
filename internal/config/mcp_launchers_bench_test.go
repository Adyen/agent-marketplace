package config

import "testing"

func BenchmarkParseV4McpLaunchers(b *testing.B) {
	data := []byte(v4Header + `mcp_launchers:
  - {origin: 'https://one.example', command: /opt/bin/launch}
  - {origin: 'https://two.example:8443', command: other}
`)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := ParseV4Config(data, "config.yaml", true); err != nil {
			b.Fatal(err)
		}
	}
}
