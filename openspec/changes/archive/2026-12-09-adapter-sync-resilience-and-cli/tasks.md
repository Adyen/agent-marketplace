# Tasks

- [x] Bootstrap or tolerate absent state root during fresh-machine `sync` while preserving strict containment checks (`internal/targetprofile/`, `internal/pipeline/`).
- [x] Isolate per-resource unowned collisions so clean siblings place and appear in `DeployedPlaceView` (`internal/pipeline/`).
- [x] Include local-directory and Git adapters in `adapter list` and adapter resources in `list` (`cmd/agent-marketplace/`).
- [x] Update `status` drift summary, default verbosity, and remaining `PLACE PACKAGES` / `Place delivery` labels (`cmd/agent-marketplace/status.go`, `cmd/agent-marketplace/sync.go`).
- [x] Add unit and E2E tests covering all scenarios.
