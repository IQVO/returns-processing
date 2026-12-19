# Property-based and fuzz tests

> Fleet rule: `.claude/rules/fleet/property-and-fuzz-testing.md`. Run: `make prop` (rapid, 1000 checks), `make fuzz-smoke` (every `Fuzz*`, 10s each).

## Fuzz targets (Go native fuzzing)

| Target | Package | Contract |
|---|---|---|
| `FuzzDecodeStrictAcceptsOnlyOneJSONValue` | `internal/adapters/inbound/a2a` | FuzzDecodeStrictAcceptsOnlyOneJSONValue: any bytes either decode or are rejected; an accepted document is one JSON value (trailing data, including a stray closing bracket, is never accepted), or empty (documented: an absent docume |
| `FuzzRunSkillArguments` | `internal/adapters/inbound/a2a` | FuzzRunSkillArguments: any skill name with any argument bytes never panics, and the answer is exactly one of a result or a 400/404 problem. Over empty repositories a read of a well-shaped id is a 404 (never 200, never 500). |
| `FuzzReturnStatusIDShape` | `internal/adapters/inbound/a2a` | FuzzReturnStatusIDShape: the rmaId and orderId a caller sends are well-shaped exactly when they reach the repository (404 on an empty one); every other shape is a 400 invalid-argument. Passing both, or neither, is always a 400. |
| `FuzzSkillRequestDecode` | `internal/adapters/inbound/a2a` | FuzzSkillRequestDecode: any bytes as the skill request document never panic, and an accepted one carries exactly the two documented keys (decodeStrict refuses the rest). |
| `FuzzToolIDArguments` | `internal/adapters/inbound/mcp` | FuzzToolIDArguments: any rma_id / order_id never panics; an ill-shaped one is the invalid-* tool error, a well-shaped one over an empty repository is rma-not-found (get) or an empty list (list), and no input ever yields internal-e |
| `FuzzToolPolicyVersion` | `internal/adapters/inbound/mcp` | FuzzToolPolicyVersion: any version never panics; over an empty repository every version (current for <=0, a given one for >0) is the policy-not-found tool error. |
| `FuzzDecodeJSONAcceptsOnlyOneJSONValue` | `internal/adapters/inbound/http` | FuzzDecodeJSONAcceptsOnlyOneJSONValue: any request body either decodes or is rejected; an accepted body is exactly one JSON value (trailing data, including a stray closing bracket, is never accepted). |
| `FuzzIDParam` | `internal/adapters/inbound/http` | FuzzIDParam: any raw path segment never panics idParam; an accepted id is the unescaped segment and satisfies the OpenAPI shape (1..64 bytes, no space, tab, slash or NUL); every refusal is the caller's error. |
| `FuzzNumericPathParams` | `internal/adapters/inbound/http` | FuzzNumericPathParams: lineNo and version are accepted exactly when they are base-10 integers >= 1 (lineNo within int32); an accepted value prints back to a number equal to the text; every refusal is errMalformedRequest. |
| `FuzzOrderRefParam` | `internal/adapters/inbound/http` | FuzzOrderRefParam: any raw query never panics orderRefParam; it accepts exactly a non-empty orderRef of at most 64 bytes and returns it unchanged. |
| `FuzzValidIdempotencyKey` | `internal/adapters/inbound/http` | FuzzValidIdempotencyKey: validKey accepts exactly 1..128 printable ASCII bytes (0x20-0x7E). |
| `FuzzRejectNULGuard` | `internal/adapters/inbound/http` | FuzzRejectNULGuard: for any path and body the guard never panics, answers 404 for a NUL in the path and 400 for a NUL in the body, and otherwise lets the request through with its body intact. |
| `FuzzDecodeCursor` | `internal/adapters/inbound/http/page` | FuzzDecodeCursor: any string is either rejected with ErrInvalidCursor or decodes to a position with a non-empty id that re-encodes to a cursor decoding to the same position. |
| `FuzzLimitAndCursorQuery` | `internal/adapters/inbound/http/page` | FuzzLimitAndCursorQuery: any raw query string never panics the query readers, and Limit only ever returns a value inside 1..MaxLimit. |
| `FuzzConsumersHandleEventData` | `internal/adapters/inbound/kafka` | FuzzConsumersHandleEventData: a well-formed CloudEvents 1.0 envelope around ANY data never panics a consumer and never produces a retryable error. |
| `FuzzConsumersHandleRawMessage` | `internal/adapters/inbound/kafka` | FuzzConsumersHandleRawMessage: any bytes on the topic never panic a consumer and never produce a retryable error (a non-CloudEvent is logged and skipped). |
| `FuzzParseWorkUnit` | `internal/domain/shared` | FuzzParseWorkUnit: any text never panics ParseWorkUnit; an accepted one is a valid order id and a line >= 1, and re-parsing its canonical rendering gives the same reference. |

## Properties (pgregory.net/rapid)

| Test | Package | Property |
|---|---|---|
| `TestCursorRoundTripProp` | `internal/adapters/inbound/http/page` | TestCursorRoundTripProp: Decode(Encode(p)) == p for every position with a non-empty id. |
| `TestPagesConcatenateToTheFullListProp` | `internal/adapters/inbound/http/page` | TestPagesConcatenateToTheFullListProp: walking a keyset-ordered collection page by page returns every row once, in order, never more than `limit` per page, and ends on a page without a cursor. |
| `TestLimitProp` | `internal/adapters/inbound/http/page` | TestLimitProp: Limit accepts exactly the integers 1..MaxLimit and rejects everything else. |
| `TestWithDotTagProp` | `internal/adapters/inbound/kafka` | TestWithDotTagProp: a rating <= 0 returns the tags untouched; a positive rating adds exactly one `dot:<n>` tag at the end unless the producer already sent a `dot:` tag, in which case nothing changes; the input is never mutated and |
| `TestApplyClassificationKeepsTheNewestVersionProp` | `internal/application/usecases` | TestApplyClassificationKeepsTheNewestVersionProp: over any stream of classification facts for one SKU, with repeated ids, versions out of order and refused payloads (version < 1, blank sku, blank id), the local copy ends at the hi |
| `TestApplyAllocationsIsAllOrNothingProp` | `internal/application/usecases` | TestApplyAllocationsIsAllOrNothingProp: an allocation fact with any ill-formed line (line number < 1, blank sku) is refused whole as ErrInvalidEvent: no line of it reaches the copy and its id is NOT claimed, so the corrected fact  |
| `TestApplyAllocationsRefusesNoLinesProp` | `internal/application/usecases` | TestApplyAllocationsRefusesNoLinesProp: a fact with no lines (nil or empty) or a blank order id is ErrInvalidEvent. |
| `TestApplyManifestKeysTheCopyByTheWorkUnitProp` | `internal/application/usecases` | TestApplyManifestKeysTheCopyByTheWorkUnitProp: a manifest whose order_ref is `{order}-line-{n}` lands under (order, n) whatever the order id (even one holding "-line-"), carries the fact's package and instant, and a malformed ref, |
| `TestDecideMatchesTheDocumentedRuleProp` | `internal/domain/disposition` | TestDecideMatchesTheDocumentedRuleProp: Decide is total and deterministic over (grade x classification x policy) and equals the documented rule; and whatever the table says, a RESTOCK never reaches a grade below B, a DISPOSE-class |
| `TestDecideRefusesBadInputsProp` | `internal/domain/disposition` | TestDecideRefusesBadInputsProp: an unknown grade, a missing policy and an unknown forced outcome are refused with their own sentinel, in that order. |
| `TestDecisionRaisesStagingOncePerRestockProp` | `internal/domain/disposition` | TestDecisionRaisesStagingOncePerRestockProp: a decision raises DispositionDecided, plus exactly one ReturnLineStaged iff the outcome is RESTOCK; staging a second time or staging a non-RESTOCK is refused and raises nothing; the rec |
| `TestOverrideSupersedesWithoutMutatingProp` | `internal/domain/disposition` | TestOverrideSupersedesWithoutMutatingProp: an override is a NEW disposition that names the original, keeps its line, grade, quantity and policy version, carries the reason and the chosen outcome, and leaves the original byte-for-b |
| `TestPolicyDeclareRestoreRoundTripProp` | `internal/domain/disposition` | TestPolicyDeclareRestoreRoundTripProp: a declared policy snapshots and restores to itself, keeps its rules in declaration order, and WindowEndsFrom is monotonic in the instant and never earlier than it. |
| `TestDeclareRefusesNonTotalOrDuplicateTablesProp` | `internal/domain/disposition` | TestDeclareRefusesNonTotalOrDuplicateTablesProp: removing the "*" row of any grade makes the policy not total, repeating any row makes it a duplicate. |
| `TestRMAModelProp` (+ `TestRMAModelPropCoverage`) | `internal/domain/returnauthorization` | (wave 2, replaces wave 1's `TestRMALifecycleModelProp`) see "Model-based coverage" below. |
| `TestRestoreRejectsInconsistentSnapshotsProp` | `internal/domain/returnauthorization` | TestRestoreRejectsInconsistentSnapshotsProp: Restore refuses a snapshot whose rejection code does not match its status, whose version does not match decided-ness, or whose status is unknown; whatever it accepts snapshots back to i |
| `TestRejectionCodeForMapsEveryRejectionProp` | `internal/domain/returnauthorization` | TestRejectionCodeForMapsEveryRejectionProp: the code published for an Authorize error is the one of its sentinel, whatever wrapping; a non-rejection maps to "". |
| `TestWorkUnitRoundTripProp` | `internal/domain/shared` | TestWorkUnitRoundTripProp: for any valid order id (even one that itself contains "-line-") and any line number >= 1, ParseWorkUnit(ref.WorkUnit()) is the same reference. |
| `TestParseWorkUnitAcceptsOnlyTheFormulaProp` | `internal/domain/shared` | TestParseWorkUnitAcceptsOnlyTheFormulaProp: whatever the input, ParseWorkUnit never panics and an accepted one is `{valid order id}-line-{n >= 1}` with the id being everything before the LAST separator. |
| `TestIDValidityProp` | `internal/domain/shared` | TestIDValidityProp: an id is valid exactly when it is not blank (ECMA-262 white space) and holds no NUL; a valid one reads back unchanged, an invalid one gives the matching sentinel, for every kind of id. |
| `TestIsBlankIsAllSpaceProp` | `internal/domain/shared` | TestIsBlankIsAllSpaceProp: IsBlank(s) iff every rune is ECMA-262 white space (the empty string included). |
| `TestQuantityAndLineNoFloorProp` | `internal/domain/shared` | TestQuantityAndLineNoFloorProp: a quantity is valid exactly from 1 up, and reads back; a line number likewise. |
| `TestReceiptModelProp` (+ `TestReceiptModelPropCoverage`) | `internal/domain/returnreceipt` | (wave 2, replaces wave 1's `TestReceiptInspectionModelProp`) see "Model-based coverage" below. |
| `TestOpenRefusesMalformedLineSetsProp` | `internal/domain/returnreceipt` | TestOpenRefusesMalformedLineSetsProp: Open accepts a line set exactly when line numbers are unique and every line is built by a constructor (a zero Line is the refused third state); the opening raises one UnexpectedReturnReceived  |
| `TestDayWindowsPartitionTheRangeProp` | `internal/analytics/report` | (wave 2) the day windows of any non-empty range are contiguous, start at From, end at To, each inside its own UTC day, one per UTC calendar day touched. |
| `TestParseRangeProp` | `internal/analytics/report` | (wave 2) any given/omitted from/to in any zone: a UTC range with From < To, at most 366 days, omitted bounds at the documented defaults, or exactly the documented refusal; 366 days accepted, one second more refused. |
| `TestPercentileAndTimingProp` | `internal/analytics/report` | (wave 2) Percentile equals a plain closest-ranks reference, stays in [min, max], is monotone in p; TimingOf is independent of input order and never reorders its input. |
| `TestMemoryProjectionReplayProp` | `internal/adapters/outbound/analyticsstore` | (wave 2, class C) any stream whose descriptive values agree per line gives the same reports in any arrival order; re-delivering every event is applied=false and changes no report. |

Wave 2 fuzz target: `FuzzParseRange` (`internal/analytics/report`): any from/to/granularity text never panics; an accepted range is UTC, non-empty and at most 366 days; every refusal is one of the four documented sentinels; `ParseGranularity` accepts exactly `""` and `day`.

## Model-based coverage

Standard: `.claude/rules/fleet/property-and-fuzz-testing.md` section 2 (Hebert's model / commands / preconditions /
postconditions; independent model; illegal commands with `errors.Is` and unchanged state + events; invariant with
`Restore(Snapshot(x))`; generator-coverage twin). Every harness is a struct with one method per action run by
`t.Repeat` through `modelCoverage.repeat` (`model_coverage_test.go` per package); every `TestXModelPropCoverage`
twin asserts that every action ran, every accepted and refused outcome happened and every non-initial state was
reached, and passes 200 runs in a row at rapid's default 100 checks (`go test -run Coverage -count=200`), which is
what gremlins runs.

| Package | Class | Why | Test |
|---|---|---|---|
| `internal/domain/returnauthorization` | A | `RMA`: REQUESTED -> AUTHORIZED / REJECTED -> RECEIVED -> CLOSED, four commands, Snapshot/Restore | `TestRMAModelProp` + `TestRMAModelPropCoverage` (upgraded from wave 1's `TestRMALifecycleModelProp`) |
| `internal/domain/returnreceipt` | A | `Receipt`: Open (factory) + Inspect per line, Snapshot/Restore | `TestReceiptModelProp` + `TestReceiptModelPropCoverage` (upgraded from wave 1's `TestReceiptInspectionModelProp`) |
| `internal/domain/disposition` | A (+ B) | `Disposition`: DecideForLine (factory), Override (a new superseding value), Stage (once, RESTOCK only), Snapshot/Restore. `Decide` / `DispositionPolicy` are pure (class B, wave-1 properties) | `TestDispositionModelProp` + `TestDispositionModelPropCoverage` (new) |
| `internal/domain/shared` | B + D | value objects (ids, quantity, grade, work-unit formula) | wave 1: `TestWorkUnitRoundTripProp`, `TestIDValidityProp`, ..., `FuzzParseWorkUnit` |
| `internal/application/usecases` | application | the four write use cases over the memory doubles | `TestReturnsServiceModelProp` + `TestReturnsServiceModelPropCoverage` (new) |
| `internal/adapters/inbound/http` (Idempotency-Key) | application | the key guard lives in the REST middleware, not in the use cases | `TestIdempotencyKeyModelProp` + `TestIdempotencyKeyModelPropCoverage` (new) |
| `internal/analytics/report` | B + D | pure range/percentile math and the query parsers | `TestDayWindowsPartitionTheRangeProp`, `TestParseRangeProp`, `TestPercentileAndTimingProp`, `FuzzParseRange` (new) |
| `internal/adapters/outbound/analyticsstore` (Memory) | C | the analytics projection | `TestMemoryProjectionReplayProp` (new) |

What each model checks:

- **RMA** (`rma_model_*_test.go`): the model keeps status, version, rejection code, every stamp and the exact
  pending events, all from the command arguments (never read back from the aggregate; the wave-1 model copied the
  version from `r.Version()` and checked event names only). Actions: `request` (the factory with one fault per
  field: blank/NUL ids, quantity and line below 1, blank reason; a valid one starts the next RMA once the current is
  terminal), `authorize` (facts that pass, break one invariant, or sit on a boundary that passes: now == window
  end, quantity == cap, a blank sibling id), `reject` (gated 1 in 3, so REJECTED does not starve the other branch),
  `received`, `close`, `reload`. Postconditions: the sentinel and nothing changed (snapshot and events) on a
  refusal; every getter as one view, the UTC stamps and `reflect.DeepEqual` of the exact events on success.
  Invariant: Open follows the status, and `Restore` of a snapshot RE-ZONED to a non-UTC zone gives the same RMA in
  UTC with no pending events.
- **Receipt** (`receipt_model_*_test.go`): `open` (1-4 lines, either kind, line numbers up to MaxInt32, one fault
  of eleven: blank id, NUL site, zero instant, no lines, a zero Line, a repeated line number, an invalid receipt
  rma, each constructor refusal), `inspect` (legal, or each documented refusal: instant, grade, quantity floor,
  unknown line, second grading, more than arrived), `reload`. Postconditions: exact opening events (one
  `UnexpectedReturnReceived` per unexpected line), every line view through `Lines()` and `Line(n)`, the UTC
  inspection stamp, version 1 + gradings, and no slice shared with the caller (the caller's line slice, its reason
  codes, a Snapshot's reason codes, the restored snapshot's reason codes).
- **Disposition** (`disposition_model_*_test.go`): the model's decision table is written out by hand per sku kind
  and grade (plain, unclassified, fragile, unrated and rated hazmat, forced RTV / DISPOSE / RESTOCK) with the veto
  outcome drawn ("" = DISPOSE, RTV, LIQUIDATE), not a re-implementation of `Decide`. Actions: `decide` (one fault of
  twelve), `override` of any kept disposition, superseded ones too (blank reason, unknown outcome, zero instant, NUL
  id), `stage` (RESTOCK-only, once), `reload`. Every kept disposition is compared after every step, so an override
  that touches its original is caught.
- **Service** (`service_model_*_test.go`): `AuthorizeReturn`, `OpenReturnReceipt` and `InspectReturnLine` with the
  ADR 0014 RMA seam wired, and `OverrideDisposition`, over the memory doubles. The model predicts each refusal in
  the documented order, RMAs that follow their goods (AUTHORIZED -> RECEIVED when a parcel names them, -> CLOSED
  once that receipt's matched lines are graded, any other status left alone, an RMA id the service never issued
  ignored), the disposition per sku and grade (sku-2 is hazmat without a DOT rating: its RESTOCK is vetoed), and
  the exact CloudEvents `type` and `subject` in order. The publisher runs every fact through the production
  `outbox.*Payload`, `kafka.Encoder.Encode` (both topics, same id) and `cloudevents.Decode`. Minted ids are asserted
  fresh, not counted: the service mints before it validates. An `advance` action runs the next happy-path command
  of a random open RMA through the same checked executors; the coverage twin pools three runs.
- **Idempotency-Key** (`idempotency_model_*_test.go`): the real router and middleware over the memory store, driven
  with `httptest.NewRecorder`. The model is key -> (request, first answer): every answer below 500 is stored once
  under its key, `retry` re-sends any earlier request with its key and body and must get the stored answer byte
  for byte with `Idempotency-Replayed: true` and no new event or stored answer (2xx and 4xx alike), `reuse` sends a
  used key with another body or another wrapped route (409 `idempotency-key-reused`), `noKey` is 400
  `idempotency-key-required`, and created ids harvested from 2xx bodies are never empty. The memory unit of work does
  not roll back; refused use cases persist nothing before they refuse, so no effect is modelled for a 4xx.

Hand mutations (`returns-processing-handmut.py`, `go test -overlay`, the worktree untouched): 25 of 25 killed, each
with a shrunk counterexample, covering a dropped UTC normalisation, a wrong terminal guard, a wrong event field,
aliasing of caller slices, a wrong override field, a lost staged flag on Restore, the RMA close guard counting
unexpected lines, unsorted RMA moves, a RESTOCK override not staged, the ADR 0014 seam inverted, the replay header,
4xx answers not stored, the fingerprint check, the 366-day bound, the default window anchor, the day-window end,
the UTC conversion of a range, the percentile's upper rank, TimingOf sorting its caller's slice, the earliest
milestone and the event-id dedupe.

## Not covered, and why

- Postgres/Kafka-backed behaviour (repositories, outbox relay, run loop, DLQ publishing): the integration tests (testcontainers) cover it. The consumer fuzz uses the memory doubles and a never-failing projection/DLQ, so a transient error cannot occur there by construction.
- The REST handlers end to end: example tests cover them; their parsers (path ids, `lineNo`, `version`, `orderRef`, `Idempotency-Key`, NUL guard) and body decoders are fuzzed, and since wave 2 the idempotency middleware's store/replay/reuse paths are modelled (`TestIdempotencyKeyModelProp`).
- `Disposition` has no status lifecycle (immutable, version 1), but it has commands (decide, override, stage), so wave 2 gives it a model of the decision/override chain (`TestDispositionModelProp`) next to the wave-1 decision/override/staging properties.
- MCP is fuzzed at the handler level (unexported `getReturn`, `listReturnsByOrder`, `getDispositionPolicy`) in-package; the wire protocol is the SDK's.

## Findings

- Fixed (pure bug fix, kit): the A2A `decodeStrict` and the REST `decodeJSON` used `dec.More()` to reject trailing data, which is false before a closing bracket, so a document like `{}}` was accepted; the second token must now be EOF (pinned by `FuzzDecodeStrictAcceptsOnlyOneJSONValue` and the decodeJSON fuzz).
- No other fuzz crash in the local smoke runs (10 s per target) or in the Kafka consumer fuzz: with never-failing fakes every message of every consumed/projected type, valid envelope with arbitrary `data` or arbitrary bytes, ends as `nil` (or, for the three local-copy consumers, `errPoison`, which the run loop dead-letters); never a retryable error and never a panic.
- Fixed (wave 2, pure, own commit with `snapshot_regression_test.go`): `TestReceiptModelProp` shrank a one-line graded receipt whose re-zoned snapshot came back from `returnreceipt.Restore` with the line's `InspectedAt` still in the snapshot's zone (Inspect and Restore's own `OpenedAt` normalise to UTC), and showed that `Snapshot` handed out, and `Restore` kept, the line's reason-code slice, so editing a snapshot changed the aggregate. Restore now stores the instant in UTC and both sides copy the slice. Instants are equal either way and both repositories already rebuilt fresh slices, so nothing visible changes.
- Wave-1 model gaps closed (tests only): the RMA model read its version back from the aggregate and checked event names only; the receipt model checked event names only, never re-zoned a snapshot and never checked slice aliasing; neither had illegal factory inputs or a coverage twin.

## Observations (behaviour unchanged; owner decision)

- **O1: an override can RESTOCK anything.** `Disposition.Override` and `OverrideDisposition` accept `RESTOCK` for any grade and product class (probe: a SCRAP, unrated-hazmat line decided DISPOSE was overridden to RESTOCK and staged, raising `ReturnLineStaged`). `Decide` demotes such a RESTOCK to the veto outcome, but the override path does not apply the guardrails. CLAUDE.md rule 5 says "RESTOCK only for grade A or B" and `.claude/rules/domain-model.md` says "never for a DISPOSE-classified SKU"; ADR 0002 describes an override as an explained operator decision. If the guardrails are meant to bind overrides too, `Override` needs the grade/classification and a new error; that is a contract change, so the property `TestDecideMatchesTheDocumentedRuleProp` covers `Decide` only.
- **O2: `ParseWorkUnit` is not canonical.** It accepts `+5` and `007` as line numbers (`strconv.ParseInt`), so `ParseWorkUnit(s).WorkUnit()` can differ from `s`; the copy is keyed by the parsed number, so the effect is benign. The round-trip property is stated for the canonical rendering (`Parse(WorkUnit(x)) == x`), and `FuzzParseWorkUnit` pins that the canonical form re-parses to the same reference.
- **O3: id shape differs by surface.** The MCP tools trim white space around `rma_id` / `order_id` before the shape check (`" rma-1 "` is looked up as `rma-1`); the A2A skill and the REST path/query parameters do not trim (a space is a 400). Both fuzz oracles pin the current behaviour of their own surface.
- **O4: `lineNo` / `version` path parameters accept `+3` and `007`** (`strconv.ParseInt` base 10); `FuzzNumericPathParams` pins "accepted exactly when `ParseInt` succeeds and the value is >= 1".
- **O5 (wave 2): restocked units in the analytics reports depend on arrival order after a short inspection.** The projection keeps the FIRST quantity it sees for a line (`firstQty`, the SQL store's `COALESCE`), and `ReturnReceiptOpened` carries the received quantity while `ReturnLineInspected` / `DispositionDecided` / `ReturnLineStaged` carry the inspected one. When fewer units are inspected than arrived (allowed: inspected qty in [1, received]), `ValueRecoveryDays.RestockedUnits` is the received quantity if the opening arrives first and the inspected one otherwise (probe: received 2, inspected and restocked 1, two orders gave 2 and 1). The milestones are order-free as documented; this descriptive value is not. Which quantity the report means (received vs restocked) is an owner decision for both stores, so `TestMemoryProjectionReplayProp` states order independence for streams whose quantities agree per line and nothing was changed.
- **O6 (wave 2): the memory unit of work never rolls back.** `memory.NewUnitOfWork` runs the function as is, so the in-memory Idempotency-Key model cannot show the rollback of a 4xx's effects; it holds here only because every use case refuses before it writes. The Postgres path is covered by `idempotency_poison_integration_test.go`.

- cloudevents.Decode tolerates member order and numbers beyond float64 inside `data` (harness-template decision 0003): the SDK failed the envelope, dropped the members after `data` or cut `data` short, so a valid event was rejected as not-a-CloudEvent. `cloudevents_order_test.go` pins it.
