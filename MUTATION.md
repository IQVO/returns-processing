# Mutation testing (gremlins)

Settings: `.gremlins.yaml` (gremlins v0.6.0, workers 1, timeout coefficient 30, efficacy 99 and mutant-coverage 99,
both plain numbers: gremlins fails at `<=` the threshold, so 99 holds a package at 100%).

## What runs where

| Gate | Target | Packages |
|---|---|---|
| PR, blocking: CI job `mutation-fast` (`ulimit -v 4000000; make mutation`, 30 min) | `make mutation` | `MUTATION_FAST_PKGS`: every class-A domain package of PBT.md "Model-based coverage" (`returnauthorization`, `returnreceipt`, `disposition`) plus `shared`, one `gremlins unleash` each (`|| exit 1`) |
| weekly / dispatch: CI job `mutation` | `make mutation-full` | `./internal/domain` as one run |

Wave 2 changed the `mutation-fast` job from its own hard-coded loop to `make mutation`, so the Makefile's
`MUTATION_FAST_PKGS` is the only list (the two had the same four packages; nothing was dropped). The job timeout went
from 15 to 30 minutes and `ulimit -v 4000000` caps a runaway loop mutant (under the cap it counts KILLED; macOS cannot
set the cap). Thresholds are unchanged.

## Per package, before and after wave 2

Measured locally with a private GOCACHE and `go clean -testcache` first, `gremlins unleash ./internal/domain/<pkg>`
with the repo's `.gremlins.yaml` (`returns-processing-mutloop.sh`), "before" on an rsync copy of origin/develop
(9fb2689), "after" on this branch. Killed / lived / not covered, timed out 0 everywhere.

| Package | Before | After | Efficacy / mutant coverage after | Gate (99/99) |
|---|---|---|---|---|
| `internal/domain/returnauthorization` | 41 / 0 / 0 | 41 / 0 / 0 | 100.00% / 100.00% | pass |
| `internal/domain/returnreceipt` | 51 / 0 / 0 | 51 / 0 / 0 | 100.00% / 100.00% | pass |
| `internal/domain/disposition` | 57 / 0 / 0 | 57 / 0 / 0 | 100.00% / 100.00% | pass |
| `internal/domain/shared` | 25 / 0 / 0 | 25 / 0 / 0 | 100.00% / 100.00% | pass |

Every package was already at 100% before wave 2 (the `.gremlins.yaml` comment from 2026-11-15 said disposition 54;
it has 57 mutants today). The wave-2 model tests therefore add no gremlins kills; what they add is shown by the hand
mutations in PBT.md (25 of 25 killed, mostly mutants gremlins' operators cannot generate: dropped UTC conversions,
slice aliasing, wrong event fields, inverted seams). The `returnreceipt` fix (`Restore` keeps `InspectedAt` in UTC,
copies the reason-code slices) changed no mutant count.

No package is left out of the PR loop, and there are no equivalent mutants to record.
