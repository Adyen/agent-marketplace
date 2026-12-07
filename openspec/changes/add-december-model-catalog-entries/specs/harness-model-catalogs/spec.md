## ADDED Requirements

### Requirement: December native model additions

The shipped catalogs SHALL resolve Claude Fable 5.2 in Claude Code and Factory, GPT-6.2 Astra and Sol in Codex and Factory, and Gemma 4 26B A4B IT and 31B IT in Gemini CLI. Factory SHALL also resolve its documented GPT-6.2 Fast and Ultrafast variants, GPT-6.1 Terra, Gemini 4 Argon, Carbon, Hydrogen and Neon, Beam 1.0, Amazon Ergo 1.0, Kimi K3.1 Pro, and Muse Spark 1.2 and 1.3. Compilation SHALL preserve distinct model identities and use only the reasoning levels supported by the destination resource format and model.

#### Scenario: December additions resolve to native models

- **WHEN** a subagent selects one of the reviewed models for a catalog supporting it
- **THEN** compilation SHALL emit the corresponding native ID and any supported reasoning value

#### Scenario: December additions do not substitute models or reasoning

- **WHEN** the destination does not support the selected model variant or reasoning level
- **THEN** compilation SHALL omit the unsupported selection with the established diagnostic, without selecting another model or reasoning level
