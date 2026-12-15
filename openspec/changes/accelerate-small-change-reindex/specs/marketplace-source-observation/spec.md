# Spec Delta

## ADDED Requirements

### Requirement: Manual refresh performance after a single skill edit

On the reference workload, `serve reindex` SHALL finish in at most one hundredth of the baseline wall time in each of five paired trials. The baseline is the unmodified CLI at revision `3f1e9fa301c28ecd973b96ee8f5a55ff0a6ea467`. Each pair runs on the same machine from identical copies of the indexed SQLite database and local blob store, with matching Git sources, operator configuration and toolchain. Time each fresh process from launch through exit, including the first invocation.

#### Scenario: One edited skill in ten indexed registries
- **GIVEN** ten Git registries with 1,000 distinct skills each have been indexed and one skill body in one registry has since changed
- **WHEN** the operator runs `serve reindex` without a registry argument in each paired trial
- **THEN** each candidate run meets the time limit, exits successfully after all ten refreshes complete and exposes the edited skill
- **AND** published catalog entries and downloadable content match the successful baseline for all 10,000 skills
