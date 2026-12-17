# Proposal

## Why

A source selected with `all: true` installs its rules for Factory Droid, but the Devin CLI and Claude Code harness targets drop every rule with a warning. Both harnesses document a one-rule-per-file directory (`.devin/rules/*.md` with `trigger` frontmatter, `.claude/rules/*.md` with optional `paths`), so a team that ships a rule cannot reach its Devin CLI and Claude Code users without copying files by hand.

## What Changes

- Devin CLI: a rule compiles to `rules/<name>.md` at repository scope with `trigger` frontmatter. `alwaysApply` becomes `always_on`, globs become `glob`, a description alone becomes `model_decision`, and a rule with none of them is `manual`.
- Devin CLI at machine scope still emits nothing and reports `rule.devin.unsupported`: Devin CLI reads user rules from `~/.devin/rules`, outside the `~/.config/devin` machine root.
- Claude Code: a rule compiles to `rules/<name>.md` at both scopes. Globs become the `paths` list unless the rule always applies. A description is omitted with the new warning `rule.claude.metadata-dropped`. A body emitted alone that opens with a `---` block is emitted unchanged and reported with the new warning `rule.claude.body-frontmatter`, because Claude Code reads that block as frontmatter.
- Rule ingestion splits a `globs` string only at commas outside braces, so `*.{ts,tsx}` stays one pattern. The two new outputs write each glob as a list entry, where a pattern split inside its braces would match nothing the author meant.
- `rule.claude.no-primitive` is no longer reported. `rule.devin.unsupported` now means the machine-scope case only.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `harness-compilation`: add rule compilation and installation for the Devin CLI and Claude Code harness targets, and top-level comma splitting of rule globs.

## Impact

The Devin CLI and Claude Code compilers, their native layouts, the rule loader, the diagnostic catalog and the harness documentation change. Rule selection is unchanged: rules are still installed only through `all: true`, are not named by `include` or `--kind`, and are not recorded in the acquisition lock.

Compatibility:

- An existing configuration that selects a source with `all: true` for Devin CLI or Claude Code starts installing that source's rules on the next `sync`. In Claude Code every installed rule without globs loads in each session.
- `rules` becomes an output directory of the Devin CLI and Claude Code harness targets, so the existing refusal of linked output directories applies to it. A repository whose `.devin/rules` or `.claude/rules` is a symbolic link to another directory now fails `sync` for that harness target with `materialize.destination.error`, whether or not a rule is selected. Replace the link with a real directory. Linked files inside a real `rules` directory are not affected.
- Go clients keep compiling: `diag.CodeRuleClaudeNoPrimitive` and its catalog entry remain, marked deprecated, so diagnostics recorded by earlier versions still resolve.
- A Cursor or Windsurf rule whose `globs` string holds a brace alternation compiles to the same bytes as before for Cursor and Windsurf, which join the patterns with commas again.

Which release carries the first two items is for the maintainers to decide; the release note is marked `Breaking:` so the release tooling lists it first.

Factory Droid is unchanged, including its existing gap: it does not declare `rules` as an output directory, so its last installed rule is not removed when no rule remains selected.

A plain rule is `manual` in Devin CLI but loads in every session in Claude Code, which has no manual activation.

## Release note

Breaking: Rules from a source selected with `all: true` now install for Devin CLI (`.devin/rules/<name>.md`, repository scope only) and Claude Code (`.claude/rules/<name>.md`). A rule without `alwaysApply`, globs or a description is `manual` in Devin CLI and loads in every session in Claude Code. If `.devin/rules` or `.claude/rules` is a symbolic link, `sync` now fails for that harness with `materialize.destination.error`: replace the link with a real directory before upgrading. The `rule.claude.no-primitive` warning is no longer reported.
