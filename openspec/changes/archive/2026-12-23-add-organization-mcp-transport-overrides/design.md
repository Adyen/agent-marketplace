## Context

The same MCP resource can need different authentication on different machines. Transport is a deployment decision, not a second catalog identity.

## Goals / Non-Goals

Keep selection and acquisition independent of the machine's connection policy. Do not modify package members, repository output, handwritten servers or credentials.

## Decisions

- Only the trusted organization layer can supply the command. Match a literal HTTPS origin and path with one restricted server identifier. Substitute it as a whole argument, not shell text.
- Apply the first matching rule to a copy of the selected server after requirement expansion. The catalog and verified source remain unchanged. Ordinary compilation, drift checks and ownership reconciliation see the same desired value.
- Do not patch generated files or publish a second registry. Both approaches put the replacement outside normal reconciliation.
- Keep empty process fields on directly ingested Gemini servers for target validation. Marketplace v1 has always represented these as absent. Preserve that encoding at the artifact boundary: even an unrelated selection from an index-only registry must verify the entire original manifest.

## Risks / Trade-offs

The helper must be installed by the administrator. Deploy a supporting client before the policy because older clients reject unknown fields. Remove the policy and sync to restore HTTP.
