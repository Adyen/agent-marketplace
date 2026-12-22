## Why

A Factory package can silently replace an existing standalone selection when its root comes first.

## What Changes

Give independent resources priority over same-name resources discovered in packages.

## Capabilities

### Modified Capabilities

- `marketplace-publication`: preserve standalone coordinates across registry roots.

## Impact

Only hosted refreshes with conflicting coordinates change. Package contents and consumer formats stay unchanged.

## Release note

When a Factory plugin and an independent resource share a kind and name, the standalone selection keeps installing the independent resource regardless of registry root order.
