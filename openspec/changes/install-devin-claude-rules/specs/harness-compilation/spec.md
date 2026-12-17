# Spec Delta

## ADDED Requirements

### Requirement: Rules compile to Devin CLI rule files at repository scope

Harness Compilation SHALL compile a rule for the Devin CLI harness target at repository scope to `rules/<name>.md`: YAML frontmatter followed by the rule body unchanged. The frontmatter SHALL declare the rule's activation in `trigger`. The value SHALL be `always_on` when the rule always applies, otherwise `glob` when the rule has globs, otherwise `model_decision` when the rule has a description, otherwise `manual`. A `glob` rule SHALL carry its globs as the `globs` list, and a rule that always applies MUST NOT carry `globs`. A description SHALL be emitted as `description` whenever the rule has one. Extension fields preserved on the rule MUST NOT be emitted or change the activation. At machine scope the Devin CLI harness target MUST emit no rule artifact and MUST report the warning `rule.devin.unsupported`, because Devin CLI reads user rules from `~/.devin/rules`, outside the machine root this harness target writes.

#### Scenario: A rule without metadata is a manual Devin rule

- **WHEN** a rule with no description, no globs and `alwaysApply` unset is compiled for Devin CLI at repository scope, with and without an extension field named `trigger`
- **THEN** the only artifact MUST be `rules/<name>.md` holding `trigger: manual` frontmatter followed by the body, with no diagnostic

#### Scenario: An always-applied rule is always on in Devin

- **WHEN** a rule with `alwaysApply: true` and globs is compiled for Devin CLI at repository scope
- **THEN** the artifact frontmatter MUST declare `trigger: always_on` and MUST NOT carry `globs`

#### Scenario: A glob-scoped rule keeps its globs in Devin

- **WHEN** a rule with globs and a description, and `alwaysApply` unset, is compiled for Devin CLI at repository scope
- **THEN** the artifact frontmatter MUST declare `trigger: glob`, the description, and every glob as one `globs` list entry

#### Scenario: A described rule is applied by model decision in Devin

- **WHEN** a rule with a description, no globs and `alwaysApply` unset is compiled for Devin CLI at repository scope
- **THEN** the artifact frontmatter MUST declare `trigger: model_decision` and a `description` that reads back as the source description, including YAML-significant characters

#### Scenario: A Devin rule at machine scope is not emitted

- **WHEN** a rule is compiled for Devin CLI at machine scope
- **THEN** no artifact MUST be emitted and the only diagnostic MUST be the warning `rule.devin.unsupported` naming the rule

### Requirement: Rules compile to Claude Code rule files

Harness Compilation SHALL compile a rule for the Claude Code harness target to `rules/<name>.md` at repository and machine scope. A rule that has globs and does not always apply SHALL carry the globs as the `paths` list in YAML frontmatter, followed by the rule body unchanged. Every other rule SHALL be emitted as its body alone, without frontmatter, which Claude Code loads in every session. A rule description has no Claude Code representation: it MUST be omitted and reported with the warning `rule.claude.metadata-dropped`. Extension fields preserved on the rule MUST NOT be emitted. Claude Code reads a `---`-delimited block on the first lines of a rule file as frontmatter, so a body emitted alone that opens with such a block can scope or hide the rule: the body MUST still be emitted unchanged, and the warning `rule.claude.body-frontmatter` MUST be reported.

#### Scenario: A glob-scoped rule is path-scoped in Claude Code

- **WHEN** a rule with globs and `alwaysApply` unset is compiled for Claude Code
- **THEN** the only artifact MUST be `rules/<name>.md` holding a `paths` list with every glob as one entry, followed by the body, with no diagnostic

#### Scenario: A rule without path scope is emitted as its body for Claude Code

- **WHEN** a rule with no metadata, a rule with `alwaysApply: true` and globs, and a rule whose only metadata is an extension field named `paths` are compiled for Claude Code
- **THEN** each artifact MUST be exactly the rule body, with no diagnostic

#### Scenario: A rule description is dropped for Claude Code with a warning

- **WHEN** a rule with a description is compiled for Claude Code
- **THEN** the artifact MUST NOT contain the description and the only diagnostic MUST be the warning `rule.claude.metadata-dropped` naming the rule

#### Scenario: A leading frontmatter block in a Claude Code rule body is reported

- **WHEN** a rule without metadata whose body opens with a `---` line, a `paths` entry and a closing `---` line is compiled for Claude Code, alongside a body that opens with a lone `---` line and the same block behind emitted `paths` frontmatter
- **THEN** the first artifact MUST be exactly the rule body and its only diagnostic MUST be the warning `rule.claude.body-frontmatter` naming the rule, and the other two rules MUST compile with no diagnostic

### Requirement: Rule globs written as one string split at top-level commas

Rule ingestion SHALL read a `globs` value written as one string as a comma-separated list of patterns, splitting only at commas outside braces, so a brace alternation such as `*.{ts,tsx}` stays one pattern. Whitespace around every comma SHALL be removed and empty entries dropped, so joining the patterns with commas gives the same text as before. Every brace counts, escaped or not. A string whose braces do not balance, or close before they open, MUST be split at every comma. A `globs` value written as a list MUST keep each entry as one pattern.

#### Scenario: A brace glob keeps its commas

- **WHEN** a rule declares `globs` as the string `src/**/*.{ts,tsx}, docs/**/*.md`, as a string with nested braces, as a string with whitespace around a comma inside braces, as strings whose braces are unclosed or close before they open, and as a list holding an entry with a comma
- **THEN** the first rule MUST have exactly the globs `src/**/*.{ts,tsx}` and `docs/**/*.md`, nested braces MUST stay inside one pattern, the whitespace MUST be removed, each unbalanced string MUST be split at every comma, each list entry MUST stay one pattern unchanged, and the comma-joined patterns of every string MUST equal the comma-joined result of splitting it at every comma

### Requirement: Sync installs rules for Devin CLI and Claude Code

`sync` SHALL install each rule of a source selected with `all: true` for the Devin CLI and Claude Code harness targets at the paths their compiled artifacts name: `.devin/rules/<name>.md` and `.claude/rules/<name>.md` at repository scope, and `rules/<name>.md` under the Claude Code machine root at machine scope. An installed rule MUST be removed when it is no longer selected, and a rule file `sync` did not install MUST be kept.

#### Scenario: Repository sync installs rules for Devin CLI and Claude Code

- **WHEN** a source that contains rules, one of them scoped by a brace glob, is selected with `all: true` in the repository configuration, the harness targets are Devin CLI and Claude Code, and `sync` runs
- **THEN** `.devin/rules/<name>.md` MUST hold each rule with its `trigger` frontmatter, `.claude/rules/<name>.md` MUST hold each rule with its `paths` frontmatter or body alone, the brace glob MUST be one `globs` entry and one `paths` entry, and `sync --check` MUST report no drift

#### Scenario: Unselected rules are removed and handwritten rules are kept

- **WHEN** rules were installed for Devin CLI and Claude Code at repository scope, a handwritten rule file exists beside them, the selection is removed, and `sync` runs
- **THEN** every installed rule file MUST be gone and each handwritten rule file MUST be unchanged

#### Scenario: Machine sync installs rules for Claude Code only

- **WHEN** a source that contains a rule is selected with `all: true` in the user configuration, the harness targets are Devin CLI and Claude Code, and `sync` runs
- **THEN** the rule MUST be installed under `rules/` in the Claude Code machine root, no rule file MUST be written under the Devin CLI machine root, and `sync` MUST succeed while reporting `rule.devin.unsupported`
