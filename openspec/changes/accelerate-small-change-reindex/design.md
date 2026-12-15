# Design

## Context

The command waits for each requested refresh, checks integrity and attempts placeholder backfill. A manual request for unchanged content is still a refresh. A matching active job can satisfy it. Counting only job submission or a worker phase would misrepresent operator wait time.

## Goals / Non-Goals

Measure the default all-registry command. Do not introduce flags, relax publication checks, change job ownership or require operators to start another worker. Cold and unchanged cases are controls, not 100x targets.

## Decisions

Build both CLIs with the same Go version and options. Freeze a deterministic fixture of valid skills with unique names and varied bodies using real Git sources served locally. Seed it with the baseline, stop writers, snapshot stores and commit a single body edit. Alternate run order, restoring identical state for each process, without external workers or candidate-only priming. Exclude builds, fixture preparation and post-run comparisons, not command work. Compare stable publication identities, content digests and retrieved bytes, ignoring run timestamps and job IDs. Reject missing trials, nonzero exits, divergent results or any ratio below 100.

Profile acquisition, discovery, archive generation, persistence, integrity and backfill separately from timed trials. Eliminate measured redundant work first, for example by reusing verified artifacts only when all relevant inputs match. Fall back to normal processing on uncertain reuse. Parallelizing ten targets alone cannot explain a 100-fold gain. Keep existing failure isolation and last-good publications.

## Risks / Trade-offs

Fixed costs may exceed the entire target budget. Pilot before the full run, record phase costs and report the limiting factor if the target cannot be met. Do not change the fixture, drop slow pairs or declare success on a partial improvement. Exercise changed indexing policy and missing artifacts to catch stale reuse.
