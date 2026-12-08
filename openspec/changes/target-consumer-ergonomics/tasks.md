## 1. Implementation

- [ ] 1.1 Advertise `adapter-place-v1` in `agent-marketplace search` and format scoped resource kinds.
- [ ] 1.2 Guide user-scope resource installation through trust, lock, enable, and sync; refuse missing or declined trust without writes.
- [ ] 1.3 Resolve the sole recorded installation for `resource verify` and `adapter retire`; refuse ambiguity with candidate IDs.
- [ ] 1.4 Support `sync` with enabled adapters and no coding-agent harnesses.

## 2. Tests and Docs

- [ ] 2.1 Add annotated command and E2E tests for all changed scenarios and failure paths.
- [ ] 2.2 Update consumer tutorial, how-to guide, and CLI reference, then run `make spec-check && make validate && make validate-e2e`.
- [ ] 2.3 Run `openspec archive target-consumer-ergonomics --yes`.
