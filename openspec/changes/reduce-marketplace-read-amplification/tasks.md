# Tasks

## 1. Establish cost and failure evidence

- [ ] 1.1 Add failing regression witnesses and `BenchmarkMarketplaceReads` for browse, manifest and relationship paths on SQLite and isolated PostgreSQL at 50, 500 and 2000 resources. Record matched base SQL counts, work sizes, time and allocations.
- [x] 1.2 Add bounded read and pool diagnostics and distinguish search causes. Test label safety, existing status accounting, pool wait and operation outcomes. Document metrics.

## 2. Reduce repeated work

- [x] 2.1 Batch digest ownership lookups and prove shared owners, collection handling and late failures across batch boundaries.
- [x] 2.2 Prune known empty candidates, reuse lookups and batch visibility. Compare hidden, unindexed, cross-registry and root-specific cases.
- [ ] 2.3 Implement equivalent lightweight browse reads with safe fallback. Compare validation, winners, ordering and totals against full reads on both stores.
- [ ] 2.4 Enlarge only background continuations. Prove cold, warm, short, failed, cancelled and stale pages, cache and size bounds; extend the real terminal journey for progressive navigation.

## 3. Verify

- [ ] 3.1 Bind every delta scenario with `// spec:` tests. Compare candidate benchmarks and deterministic query bounds with base, report pool evidence and limitations, and run repository validation, spec, E2E and TUI QA gates.
- [ ] 3.2 `openspec archive reduce-marketplace-read-amplification --yes`
