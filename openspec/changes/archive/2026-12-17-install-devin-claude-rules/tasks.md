# Tasks

## 1. Compile rules

- [x] 1.1 Emit Devin CLI rules with `trigger` frontmatter at repository scope and keep the `rule.devin.unsupported` warning at machine scope, with tests annotated for each Devin scenario.
- [x] 1.2 Emit Claude Code rules with `paths` frontmatter and the `rule.claude.metadata-dropped` warning, with tests annotated for each Claude Code scenario.
- [x] 1.3 Declare the rule path in the Devin CLI and Claude Code native layouts.
- [x] 1.4 Split rule globs only at top-level commas, and report a Claude Code rule body that opens with a frontmatter block, with annotated tests.
- [x] 1.5 Keep `diag.CodeRuleClaudeNoPrimitive` and its catalog entry as deprecated.

## 2. Install rules

- [x] 2.1 Add end-to-end cases for repository and machine scope sync, drift check, removal and handwritten file preservation.
- [x] 2.2 Update the harness compatibility rule check for the two harness targets.

## 3. Document and verify

- [x] 3.1 Update the diagnostic catalog, field matrix, changelog, harness fixture and reference pages.
- [x] 3.2 Check a synced repository with a real `devin rules list`.
- [x] 3.3 Run `make validate`, `make validate-e2e` and `make spec-check`.
- [x] 3.4 Run `openspec archive install-devin-claude-rules --yes` in the same pull request as the implementation.
