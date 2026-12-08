## REMOVED Requirements

### Requirement: Tagged releases publish GUI packages

**Reason**: Tagged releases defer public GUI distribution until signing is ready. GUI packages remain available as selected CI workflow artifacts and through local packaging targets.

**Migration**: Install tagged releases with one of the CLI methods. Use selected pull-request or merge-queue workflow artifacts, or local package targets, when GUI packages are needed.

### Requirement: CLI release artifacts remain unchanged

**Reason**: The previous requirement described CLI artifacts alongside GUI packages in tagged releases; tagged releases now publish only the CLI payload.

**Migration**: The release job publishes the CLI build output directly, after the payload guard checks the approved filenames and their `SHA256SUMS`.

## ADDED Requirements

### Requirement: Tagged releases publish only CLI artifacts

Tagged stable releases SHALL publish the existing statically linked CLI binaries for macOS and Linux on amd64 and arm64, with their existing names and `SHA256SUMS`. A tagged release workflow SHALL NOT build or publish GUI packages or depend on GUI packaging checks. Publication SHALL refuse unauthorized files or checksum entries.

#### Scenario: Tagged release publishes only the CLI payload

- **WHEN** CI builds a tagged stable release
- **THEN** it SHALL publish only the four CLI binaries and their `SHA256SUMS`
- **AND** it SHALL NOT run or wait for GUI packaging, package smoke, signability, or packaged update jobs
- **AND** it SHALL refuse a payload that also includes GUI packages, even when their checksums match

## MODIFIED Requirements

### Requirement: macOS app is ad-hoc signed with the hardened runtime

The macOS `.app` built by pull-request and merge-queue workflows SHALL be ad-hoc signed with the hardened runtime and its declared entitlements. Release and pull-request workflows SHALL NOT reference a signing identity, Apple team ID, signing-key location, or signing secret.

#### Scenario: CI app launches without a signing identity

- **WHEN** CI inspects and launches a built `.app`
- **THEN** its signature SHALL be ad-hoc with the hardened runtime flag set
- **AND** it SHALL launch under the hardened runtime and reach the GUI workspace

#### Scenario: Workflows contain no signing material

- **WHEN** release and pull-request workflows are configured
- **THEN** they SHALL NOT reference a signing identity, Apple team ID, signing-key location, or signing secret

### Requirement: Published GUI packages are downstream-signable

The macOS app and RPM workflow artifacts SHALL support re-signing without rebuilding. Every selected pull-request and merge-queue build SHALL prove this on copies of its artifacts: it SHALL re-sign a copy of the `.app` with the hardened runtime and pass `codesign --verify --strict --deep`, and SHALL generate a throwaway GPG key, sign a copy of each `.rpm` with `rpm --addsign`, and pass `rpm -K`. The throwaway key SHALL NOT be retained after the job, and the workflow artifacts SHALL NOT be modified by these checks.

#### Scenario: CI re-signs copies of the app and RPMs

- **WHEN** a selected pull-request or merge-queue build completes package creation
- **THEN** a re-signed copy of the `.app` SHALL pass `codesign --verify --strict --deep`
- **AND** a copy of each `.rpm` signed with a throwaway key SHALL pass `rpm -K`
- **AND** the throwaway key SHALL NOT be retained after the job
- **AND** the workflow artifacts SHALL be byte-identical to those before the checks

### Requirement: Pull-request builds produce and smoke-test the GUI packages

Selected pull-request and merge-queue builds that change the GUI, its packaging, or release wiring SHALL upload the GUI package matrix as workflow artifacts. The matrix SHALL include universal macOS `.dmg` and `.zip` files with the same `.app`, plus Linux `.rpm` and `.deb` files for `amd64` and `arm64`. The app SHALL declare the build version and bundle identifier. Linux packages SHALL install the GUI executable, a desktop entry, and an icon, SHALL declare their WebKitGTK 4.1 and GTK 3 runtime dependencies, and SHALL NOT install the CLI.

#### Scenario: Pull request builds and launches every package

- **WHEN** a pull request or merge-queue build changes the GUI, its packaging, or release wiring
- **THEN** CI SHALL produce the complete GUI package matrix as workflow artifacts
- **AND** the `.app` in the `.dmg` and `.zip` SHALL be identical, contain both macOS architectures, and declare the build version and bundle identifier `io.agent-marketplace.gui`
- **AND** CI SHALL launch the `.app` and install and launch the `.rpm` on Fedora and the `.deb` on Ubuntu 22.04, Ubuntu 24.04, and Debian 12

#### Scenario: Linux package installs a launchable desktop application

- **WHEN** CI installs a `.rpm` workflow artifact on a supported Fedora release or a `.deb` workflow artifact on Ubuntu 22.04, Ubuntu 24.04, or Debian 12
- **THEN** the package manager SHALL resolve its WebKitGTK and GTK dependencies
- **AND** a desktop entry and icon SHALL make the GUI appear in the desktop's application launcher
- **AND** no `agent-marketplace` CLI executable SHALL be installed by the package

#### Scenario: Incomplete GUI matrix fails the pull-request check

- **WHEN** a selected pull-request package build omits an expected GUI package
- **THEN** the GUI package matrix check SHALL fail
