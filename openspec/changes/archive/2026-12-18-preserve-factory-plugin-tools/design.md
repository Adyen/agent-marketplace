# Factory droid tool handling

## Context

The Factory catalog already lists ten explicit droid tools. The generic plugin member reader loses the distinction between Factory names and canonical names. Adding global aliases would change other source layouts and would not preserve a category restriction.

## Goals / Non-Goals

Make direct and catalog-backed Factory plugin droids agree on tool semantics. Do not relax unknown-tool handling, redefine Devin capabilities, edit upstream packages or change hosted discovery.

## Decisions

- Reuse Factory-specific parsing and the catalog for Factory droid members. Keep all existing package validation and preserve the distinction between absent tools, an empty list, explicit names and a scalar category.
- Validate explicit IDs before any native pass-through. Setting the source alone is insufficient: the same-target translator can pass through unknown spellings. Do not promote hook-only names to explicit droid tools.
- Apply the existing harness-compilation restriction rules. An explicit list containing `LS` is not the `read-only` category. Devin still warns and omits an unmappable allowlist, whereas a read-only restriction must block delivery to Devin.
- Keep the generated reference catalog-driven. Explain categories separately using the [Factory subagent reference](https://docs.factory.com/harness/subagents#tool-categories). A runtime tool inventory is not a droid allowlist.

## Risks / Trade-offs

Protect existing locked package inputs and non-Factory formats against unrelated parsing changes. Use isolated fixtures to check emitted frontmatter and refused outputs, not just exit status: inspection can report blockers while returning success.
