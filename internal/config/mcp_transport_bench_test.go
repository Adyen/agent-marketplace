package config

import "testing"

func BenchmarkParseV4MCPTransport(b *testing.B) {
	data := []byte(v4Header + transportRule + `  - match: {transport: http, origin: https://two.example:8443, path: '/tools/{server}/mcp'}
    use: {transport: stdio, command: /opt/bin/bridge, args: [connect, '{server}']}
`)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := ParseV4Config(data, "config.yaml", true); err != nil {
			b.Fatal(err)
		}
	}
}
