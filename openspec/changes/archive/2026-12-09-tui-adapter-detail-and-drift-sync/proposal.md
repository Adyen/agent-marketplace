# Change: TUI full-width adapter detail view, drift-aware sync bar, and trust remediation

## Why

Pressing `Enter` on an adapter or adapter resource in the TUI currently renders a 40% empty `No bundle tree available` left split, hard-wraps values mid-word, and drops `esc/q back` at 80×24. In addition, adapter file drift and pending adapter changes are omitted from `driftReport` (so the footer reports `~ in sync` and `s` toasts `already in sync`), Warnings (`e`) for untrusted adapters show generic `doctor` advice instead of `adapter trust`, and child rows under adapter subgroups repeat the adapter ID prefix.

## What Changes

- Render full detail (`Enter`) for adapters and adapter resources full-width without the empty bundle-tree split, using word wrapping and keeping `esc/q back` visible at 80×24.
- Include adapter drift and pending adapter changes in TUI drift assessment so the footer reflects out-of-sync adapters and `s` syncs them (without auto-trusting untrusted adapters or overwriting drifted files).
- Show actionable `agent-marketplace adapter trust <id> --enable` remediation in Warnings (`e`) for untrusted adapters.
- Trim redundant `<adapter-id>/` prefixes in child rows nested beneath an adapter subgroup header.

## Release note

Render adapter full detail at full width with word wrapping and visible back hints, surface adapter drift in the TUI sync bar so `s` syncs adapters, and show direct `adapter trust` remediation in warnings.
