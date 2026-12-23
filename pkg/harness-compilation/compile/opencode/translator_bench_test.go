package opencode

import (
	"testing"

	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

func BenchmarkRemoteMCP(b *testing.B) {
	server := ir.NewMcpServerWithOptions("docs", "", nil, nil, nil, ir.SourceRef{},
		ir.WithMcpURL("https://gateway.example/wiki/mcp"), ir.WithMcpTransport("http"))
	b.ReportAllocs()
	for b.Loop() {
		if artifacts, diagnostics, err := (Compiler{}).Translate(server); err != nil || len(artifacts) != 1 {
			b.Fatalf("translate: %v %v", diagnostics, err)
		}
	}
}
