# Host Factory catalog plugins

## Why

A package declared in a Factory catalog can be installed from Git but cannot be found by name on the hosted Marketplace. Users must know its repository layout and edit configuration before they can inspect it.

## What Changes

- Discover Factory catalog entries during registry refresh and publish each valid package as one revision with its member inventory.
- Expose plugins in hosted search, filtering, detail and CLI installation. Preserve the existing verification, pinning and ownership rules through updates and removal.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `marketplace-api`: selectable plugin kind and hosted package details.
- `marketplace-publication`: catalog discovery, isolation and package integrity.
- `marketplace-web-ui`: searchable plugin cards, inventory and installation availability.
- `plugin-packages`: hosted selection and lifecycle alongside existing explicit Git and directory sources.

## Impact

Registry refresh, canonical API and generated clients, hosted artifacts, web catalog and CLI acquisition and delivery. No new native delivery policy or conversion of existing installations.

## Release note

Find Factory catalog plugins in Marketplace search, review their bundled resources and install the package with a single CLI command. Update or remove the plugin as one selection.
