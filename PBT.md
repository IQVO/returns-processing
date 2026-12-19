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
| `TestRMALifecycleModelProp` | `internal/domain/returnauthorization` | TestRMALifecycleModelProp: random commands, with facts that pass and fail every invariant, keep the RMA equal to the reference state machine: right error on refusal and nothing changed, right state, version and events on success,  |
| `TestRestoreRejectsInconsistentSnapshotsProp` | `internal/domain/returnauthorization` | TestRestoreRejectsInconsistentSnapshotsProp: Restore refuses a snapshot whose rejection code does not match its status, whose version does not match decided-ness, or whose status is unknown; whatever it accepts snapshots back to i |
| `TestRejectionCodeForMapsEveryRejectionProp` | `internal/domain/returnauthorization` | TestRejectionCodeForMapsEveryRejectionProp: the code published for an Authorize error is the one of its sentinel, whatever wrapping; a non-rejection maps to "". |
| `TestWorkUnitRoundTripProp` | `internal/domain/shared` | TestWorkUnitRoundTripProp: for any valid order id (even one that itself contains "-line-") and any line number >= 1, ParseWorkUnit(ref.WorkUnit()) is the same reference. |
| `TestParseWorkUnitAcceptsOnlyTheFormulaProp` | `internal/domain/shared` | TestParseWorkUnitAcceptsOnlyTheFormulaProp: whatever the input, ParseWorkUnit never panics and an accepted one is `{valid order id}-line-{n >= 1}` with the id being everything before the LAST separator. |
| `TestIDValidityProp` | `internal/domain/shared` | TestIDValidityProp: an id is valid exactly when it is not blank (ECMA-262 white space) and holds no NUL; a valid one reads back unchanged, an invalid one gives the matching sentinel, for every kind of id. |
| `TestIsBlankIsAllSpaceProp` | `internal/domain/shared` | TestIsBlankIsAllSpaceProp: IsBlank(s) iff every rune is ECMA-262 white space (the empty string included). |
| `TestQuantityAndLineNoFloorProp` | `internal/domain/shared` | TestQuantityAndLineNoFloorProp: a quantity is valid exactly from 1 up, and reads back; a line number likewise. |
| `TestReceiptInspectionModelProp` | `internal/domain/returnreceipt` | TestReceiptInspectionModelProp: inspecting random lines with good and bad arguments matches the reference model: each line is inspected at most once, never above what arrived, the version counts inspections, the events are the ope |
| `TestOpenRefusesMalformedLineSetsProp` | `internal/domain/returnreceipt` | TestOpenRefusesMalformedLineSetsProp: Open accepts a line set exactly when line numbers are unique and every line is built by a constructor (a zero Line is the refused third state); the opening raises one UnexpectedReturnReceived  |

## Not covered, and why

- Postgres/Kafka-backed behaviour (repositories, outbox relay, run loop, DLQ publishing): the integration tests (testcontainers) cover it. The consumer fuzz uses the memory doubles and a never-failing projection/DLQ, so a transient error cannot occur there by construction.
- The REST handlers end to end and the idempotency middleware's replay path: example tests cover them; only their parsers (path ids, `lineNo`, `version`, `orderRef`, `Idempotency-Key`, NUL guard) and body decoders are fuzzed.
- `Disposition` has no lifecycle (immutable): it gets decision/override/staging properties, not a state-machine model. The model test is on `RMA` (five states, four commands); `ReturnReceipt` has its own inspection model.
- MCP is fuzzed at the handler level (unexported `getReturn`, `listReturnsByOrder`, `getDispositionPolicy`) in-package; the wire protocol is the SDK's.

## Findings

- Fixed (pure bug fix, kit): the A2A `decodeStrict` and the REST `decodeJSON` used `dec.More()` to reject trailing data, which is false before a closing bracket, so a document like `{}}` was accepted; the second token must now be EOF (pinned by `FuzzDecodeStrictAcceptsOnlyOneJSONValue` and the decodeJSON fuzz).
- No other fuzz crash in the local smoke runs (10 s per target) or in the Kafka consumer fuzz: with never-failing fakes every message of every consumed/projected type, valid envelope with arbitrary `data` or arbitrary bytes, ends as `nil` (or, for the three local-copy consumers, `errPoison`, which the run loop dead-letters); never a retryable error and never a panic.

## Observations (behaviour unchanged; owner decision)

- **O1: an override can RESTOCK anything.** `Disposition.Override` and `OverrideDisposition` accept `RESTOCK` for any grade and product class (probe: a SCRAP, unrated-hazmat line decided DISPOSE was overridden to RESTOCK and staged, raising `ReturnLineStaged`). `Decide` demotes such a RESTOCK to the veto outcome, but the override path does not apply the guardrails. CLAUDE.md rule 5 says "RESTOCK only for grade A or B" and `.claude/rules/domain-model.md` says "never for a DISPOSE-classified SKU"; ADR 0002 describes an override as an explained operator decision. If the guardrails are meant to bind overrides too, `Override` needs the grade/classification and a new error; that is a contract change, so the property `TestDecideMatchesTheDocumentedRuleProp` covers `Decide` only.
- **O2: `ParseWorkUnit` is not canonical.** It accepts `+5` and `007` as line numbers (`strconv.ParseInt`), so `ParseWorkUnit(s).WorkUnit()` can differ from `s`; the copy is keyed by the parsed number, so the effect is benign. The round-trip property is stated for the canonical rendering (`Parse(WorkUnit(x)) == x`), and `FuzzParseWorkUnit` pins that the canonical form re-parses to the same reference.
- **O3: id shape differs by surface.** The MCP tools trim white space around `rma_id` / `order_id` before the shape check (`" rma-1 "` is looked up as `rma-1`); the A2A skill and the REST path/query parameters do not trim (a space is a 400). Both fuzz oracles pin the current behaviour of their own surface.
- **O4: `lineNo` / `version` path parameters accept `+3` and `007`** (`strconv.ParseInt` base 10); `FuzzNumericPathParams` pins "accepted exactly when `ParseInt` succeeds and the value is >= 1".

- cloudevents.Decode tolerates member order and numbers beyond float64 inside `data` (harness-template decision 0003): the SDK failed the envelope, dropped the members after `data` or cut `data` short, so a valid event was rejected as not-a-CloudEvent. `cloudevents_order_test.go` pins it.
