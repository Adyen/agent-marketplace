## 1. Implementation

- [x] 1.1 Discover curated target-profile packages and profile definitions from Git and local-directory registry sources.
- [x] 1.2 Allow `target approve`, `target enable`, `target disable`, `target verify`, `target retire`, and `sync` to resolve built-in profiles (e.g. `herdr-app`) and Git/local profiles alongside hosted Marketplace profiles.
- [x] 1.3 Wire Git lockfile pinning and local-directory live resolution for target-profile packages into the place delivery pipeline while preserving approval, containment, collision, and ownership guarantees.

## 2. Tests and Docs

- [x] 2.1 Add annotated command and E2E tests covering local-directory and Git-locked target-profile `approve -> enable -> sync -> verify -> retire` flows and fail-closed unapproved/collision cases.
- [x] 2.2 Update `site/docs/how-to/approve-and-deploy-a-place-target.md`, `site/docs/tutorials/validate-your-first-target-package.md`, and `site/docs/reference/cli.md`.
- [x] 2.3 Run `make spec-check && make validate && make validate-e2e`.
