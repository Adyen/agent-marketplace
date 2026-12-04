## Context

Startup intentionally falls back to defaults for both unreadable and invalid preferences. A confirmed save needs a different policy: unknown bytes must not be replaced after a read failure, while readable invalid preferences remain repairable by explicit confirmation.

## Decisions

- Share decoding between startup and save-time reads, but keep read errors distinct from decode warnings. Only a missing-file error allows saving without existing bytes.
- Merge the other preference from freshly read valid preferences. For missing/invalid files, use confirmed in-memory values; while grouping is previewed, its modal original is the confirmed value.
- Keep each requested change active even when saving fails. Use the existing visible toast, activity-history entry, and structured warning log.
- Preserve the existing bounded regular-file read and private atomic replacement. This does not add cross-process locking or promise simultaneous-writer serialization.

## Risks

Malformed files can no longer supply a trustworthy other setting; repair deliberately uses the confirmed session setting. Read failures refuse saving rather than guessing unknown values. Existing independently loaded model tests retain the sequential fresh-merge contract.
