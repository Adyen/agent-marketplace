# Proposal

## Why

A source selected with `all: true` installs its rules for Factory Droid, but the Devin CLI and Claude Code harness targets drop every rule with a warning. Both harnesses document a one-rule-per-file directory (`.devin/rules/*.md` with `trigger` frontmatter, `.claude/rules/*.md` with optional `paths`), so a team that ships a rule cannot reach its Devin CLI and Claude Code users without copying files by hand.

## What Changes

- Devin CLI: a rule compiles to `rules/<name>.md` at repository scope with `trigger` frontmatter. `alwaysApply` becomes `always_on`, globs become `glob`, a description alone becomes `model_decision`, and a rule with none of them is `manual`.
- Devin CLI at machine scope still emits nothing and reports `rule.devin.unsupported`: Devin CLI reads user rules from `~/.devin/rules`, outside the `~/.config/devin` machine root.
- Claude Code: a rule compiles to `rules/<name>.md` at both scopes. Globs become the `paths` list unless the rule always applies. A description is omitted with the new warning `rule.claude.metadata-dropped`.
- `rule.claude.no-primitive` is removed. `rule.devin.unsupported` now means the machine-scope case only.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `harness-compilation`: add rule compilation and installation for the Devin CLI and Claude Code harness targets.

## Impact

The Devin CLI and Claude Code compilers, their native layouts, the diagnostic catalog and the harness documentation change. Rule selection is unchanged: rules are still installed only through `all: true`, are not named by `include` or `--kind`, and are not recorded in the acquisition lock.

`rules` becomes an output directory of the Devin CLI and Claude Code harness targets, so the existing refusal of linked output directories applies to it. A repository whose `.devin/rules` or `.claude/rules` is a symbolic link to another directory now fails `sync` for that harness target with `materialize.destination.error`, whether or not a rule is selected. Replace the link with a real directory. Linked files inside a real `rules` directory are not affected.

Factory Droid is unchanged, including its existing gap: it does not declare `rules` as an output directory, so its last installed rule is not removed when no rule remains selected.

A plain rule is `manual` in Devin CLI but loads in every session in Claude Code, which has no manual activation.

## Release note

Breaking: Rules from a source selected with `all: true` now install for Devin CLI (`.devin/rules/<name>.md`, repository scope only) and Claude Code (`.claude/rules/<name>.md`). A rule without `alwaysApply`, globs or a description is `manual` in Devin CLI and loads in every session in Claude Code. If `.devin/rules` or `.claude/rules` is a symbolic link, `sync` now fails for that harness with `materialize.destination.error`: replace the link with a real directory before upgrading. The `rule.claude.no-primitive` warning no longer exists.
