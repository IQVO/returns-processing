---
id: testing
title: Testing
sidebar_label: Testing
sidebar_position: 1
---

# Testing

The gates, in the order you normally run them. `lefthook` runs `make check` on commit and on push,
so most of this is enforced before a branch can leave the machine.

## Unit and fast gates

```bash
make check        # fmt-check + vet + build + golangci-lint + go test ./... -race
make check-fast   # fmt-check + vet + arch-test only (the tight loop while coding)
make check-all    # check + coverage + arch-test + bdd — run before pushing
```

## Coverage

`make coverage` gates at **90 %** over `./internal/domain/...` and `./internal/application/...`
and writes the number into the CI step summary. The domain packages are additionally held by
mutation testing: `make mutation` (the blocking CI job `mutation-fast`) runs gremlins once per package of `MUTATION_FAST_PKGS`
(`returnauthorization`, `returnreceipt`, `disposition`, `shared` — every domain package, each
mutated on its own, thresholds in `.gremlins.yaml`); `make mutation-full` is the exhaustive
scheduled run over all of `internal/domain`. `MUTATION.md` has the per-package numbers.

## Model-based tests

`PBT.md` (section "Model-based coverage") classifies every domain package and lists its property tests, following
the fleet rule `.claude/rules/fleet/property-and-fuzz-testing.md`. The model-based rapid tests (`TestRMAModelProp`,
`TestReceiptModelProp`, `TestDispositionModelProp`, `TestIdempotencyKeyModelProp`, `TestReturnsServiceModelProp`)
each run random command sequences against an independent model and check every return, error, event and invariant,
with a `...Coverage` twin that fails when an action never ran; they are what `mutation-fast` measures. `make prop`
runs every property test at 1000 checks per property (only the packages that import rapid).

## Integration (testcontainers)

```bash
make integration   # go test -tags=integration ./... -race -count=1
```

Kafka and Postgres integration tests use **testcontainers only** — they boot their own containers
(`TestPostgresIntegrationTestsUseTestcontainers` enforces it), so no `DATABASE_URL`, no docker
compose and no skip-on-missing-env. Deliberately not part of `check` / `check-all`; CI runs it as
its own job.

## Acceptance (BDD) and architecture fitness

- `make bdd` — godog/Gherkin acceptance over `features/` (`Strict: true`): 16 feature files, 126
  `Scenario`/`Scenario Outline` definitions (`git grep -c -E "^[[:space:]]*Scenario" -- features`),
  147 executed scenarios with the Outline rows expanded and 1519 steps
  (`go test ./features -run TestFeatures -count=1 -v`). The original files are `returns.feature` (the
  authorization rule: allocated + manifested, window, cap, one open RMA per line), `receipt.feature`
  (matched / unexpected lines, inspect once), `disposition.feature` (the Decide table, guardrails,
  overrides, staging once), `consumers.feature`, `reports.feature` and `rest_edge.feature`. Nine
  `*_rules.feature` files pin the rules the documentation states, one rule per scenario title:
  `authorization_rules` (cap inclusive, window anchored to the authorization instant, one open RMA per
  line), `listing_rules` (keyset paging, no `nextCursor` after an exactly full page), `no_policy_rules`,
  `policy_rules` (invalid declarations leave the current policy untouched), `disposition_rules` (class
  fallback to `*`, DOT boundary, grade ceiling, veto outcome), `receipt_opening_rules`,
  `inspection_rules`, `consumer_rules` (last write wins, redelivery ignored, invalid facts refused
  before any claim) and `idempotency_rules` (a refusal is stored and replayed, key 128 / 129
  characters). Their steps are in `steps_rules_test.go`. No scenario is tagged `@known-bug` any more:
  `BDD_TAGS` (default `~@known-bug`) still selects scenarios, and a scenario that states a documented
  rule the code does not meet yet is tagged `@known-bug`, runs only under
  `BDD_TAGS=@known-bug go test ./features -run TestFeatures` and fails there until the defect is fixed.
- `make arch-test` — the hexagonal fitness suite in `internal/architecture`: the domain imports
  nothing internal but the domain, no shipped binary imports the in-memory outbound adapters
  (`TestRuntimeBinaryHasNoInMemoryAdapters`), the outbox relay attempt cap is wired in the
  composition root, the Kafka writer is acks-all on the right topics, no Go files at the repo
  root, and `TestEventCatalogueMatchesContract` pins the CloudEvents catalogue
  ([ADR 0004](/docs/adr/0004-cloudevents-envelope-and-type-catalogue)) against
  `apis/asyncapi.yaml`.

The MCP surface is read-only by construction: `cmd/mcp` wires no write use case, no outbox and no
relay, and its three tools (`get_return`, `list_returns_by_order`, `get_disposition_policy`) are
pinned by tests ([MCP tools](/docs/mcp/tools)).

## Contracts and supply chain

```bash
make api-lint   # spectral on apis/openapi.yaml + apis/asyncapi.yaml (fail-severity=warn)
make vuln       # govulncheck — run after any go get / go mod tidy
```

## The docs site

```bash
cd docs
npm ci
npm run gen-api-docs   # regenerate docs/docs/api-reference/rest from apis/openapi.yaml
npm run build          # what the Docs workflow runs
```

The `docs-api-drift` CI job regenerates the REST reference on every PR and fails if it differs
from what is committed — never hand-edit the generated pages.
