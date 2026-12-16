## ADDED Requirements

### Requirement: The successful index timestamp uses stored precision

The worker SHALL publish the last successful index timestamp at the precision stored in the registry observation.

#### Scenario: A source failure keeps the published index timestamp at storage precision

- **WHEN** a worker reports a successful index whose time has sub-microsecond precision and a later source failure reads the same successful index time from storage
- **THEN** the last successful index timestamp gauge MUST retain exactly the same reported value
