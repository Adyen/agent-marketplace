package harnesscompile

import (
	"testing"

	"github.com/Adyen/agent-marketplace/pkg/harness-compilation/ir"
)

func BenchmarkRemoteMCP(b *testing.B) {
	server := ir.NewMcpServerWithOptions("docs", "", nil, nil, nil, ir.SourceRef{},
		ir.WithMcpURL("https://gateway.example/wiki/mcp"), ir.WithMcpTransport("http"))
	for _, target := range []Target{TargetCodex, TargetOpenCode} {
		b.Run(string(target), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				result, err := Compile(server, target)
				if err != nil || len(result.Artifacts) != 1 {
					b.Fatalf("compile: %v %v", result, err)
				}
			}
		})
	}
}
