package main

import (
	"fmt"
	"testing"

	"github.com/Adyen/agent-marketplace/internal/config"
)

func BenchmarkUpdateLocalGitDiskIONoNetwork(b *testing.B) {
	for _, count := range []int{1, 4} {
		b.Run(fmt.Sprintf("warm=true/registries=%d", count), func(b *testing.B) {
			setupLocalGitSyncBenchmark(b, count)
			runSyncBenchmark(b)
			b.ReportAllocs()
			b.ResetTimer()
			b.StartTimer()
			for b.Loop() {
				config.ResetRepoRootCache()
				if output, err := executeCommand("update"); err != nil {
					b.Fatalf("update: %v\n%s", err, output)
				}
			}
		})
	}
}
