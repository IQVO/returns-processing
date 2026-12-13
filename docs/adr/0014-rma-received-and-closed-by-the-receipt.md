# ADR 0014: the receipt moves the RMA to RECEIVED and, once graded, to CLOSED

## Status

Accepted (2026-12-13). Extends [ADR 0002](0002-aggregates-and-policy.md) (the RMA state machine was
declared, never driven), [ADR 0004](0004-cloudevents-envelope-and-type-catalogue.md) (two types join
the catalogue) and [ADR 0012](0012-network-return-advices-poller.md) (network receipts keep keying by
`authorizationId`, which has no local RMA).

## Context

`RMA.MarkReceived` and `RMA.Close` existed on the aggregate, were persisted by the repository
(`received_at`, `closed_at`, migration 0001 already allows `RECEIVED` and `CLOSED`) and were tested,
but nothing outside tests called them. The docs recorded this as "v1": the receipt alone carries the
arrival. The cost showed in three places:

- an RMA stayed `AUTHORIZED` for ever, so `GET /returns/{id}` never told the story of a return that
  had been received and graded;
- "open" includes `AUTHORIZED` (`RMA.Open`, the partial unique index `uq_rmas_one_open_per_order_line`),
  so a line whose goods were already back and graded could never be returned again;
- the transitions had no facts, so nobody downstream could see the RMA leave `AUTHORIZED`.

Alternatives weighed:

1. **A new write route** (`POST /returns/{id}/receive`, `/close`). Refused: the receipt IS the arrival
   and the inspection IS the completion; a second write for the same fact invites the two to disagree,
   and agents get no new write surface (CLAUDE.md rule 8, ADR 0010).
2. **Close when `sum(inspected) >= RMA.quantity`.** Refused: a short return (3 of 4 authorized units
   arrive) would pin the RMA at `RECEIVED` for ever, and with it the order line.
3. **Fail the receipt when the RMA is not AUTHORIZED** (the dead `rma-not-receivable` 409 plumbing).
   Refused: goods on the dock are never turned away, and the OpenAPI promises that an unknown `rmaId`
   is accepted.

## Decision

1. **Internal trigger only.** No REST, MCP or A2A write route is added. Existing reads show `RECEIVED`
   and `CLOSED`. No new status code.
2. **`OpenReturnReceipt` receives.** It gains an optional `RMAs ports.ReturnAuthorizationRepo` (nil =
   off, like `InspectReturnLine.Advices`). Inside the unit of work, after `Receipts.Save` and the
   receipt events, each DISTINCT `rmaId` of the receipt's MATCHED lines, in sorted order (a stable lock
   order for two parcels naming the same RMAs), is loaded: `ErrNotFound` is skipped (a network advice id
   has no local RMA, ADR 0012); an `AUTHORIZED` RMA is `MarkReceived(receipt.openedAt)`, saved and its
   fact published; any other status is a no-op. The receipt still opens and the answer is still 201.
3. **`InspectReturnLine` closes.** After the receipt save, when every MATCHED line of the receipt is
   inspected, each distinct RMA those lines name that is `RECEIVED` is `Close(now)`, saved and
   published, in the same unit of work. Unexpected lines never gate the close. Inspected quantities are
   NOT compared with the RMA quantity (alternative 2).
4. **Two new facts**, raised by the aggregate: `ReturnAuthorizationReceived {rma_id, order_id, line_no,
   sku, quantity, site_id, received_at}` and `ReturnAuthorizationClosed {…, closed_at}`, with the
   usual `Header` (RMA id, the version after the transition, occurred-at). CloudEvents types
   `com.warehouse.wms.returns-processing.returnauthorization.<Name>`, dataschema
   `urn:warehouse:returns-processing:events:<Name>:v1`, subject and key the `rmaId`. Both are mirrored
   on the analytics stream (ADR 0007); the projector acknowledges and ignores them. Both are
   `x-no-consumer-reason` messages in `apis/asyncapi.yaml`. The change is additive.
   exception-management consumes only `UnexpectedReturnReceived` and inventory-storage only
   `ReturnLineStaged`, each ignoring other types, so neither is affected.
5. **Idempotency.** Receipts and inspections sit behind `Idempotency-Key`. The status guards make a
   re-run a no-op. An `ErrConcurrentModification` on an RMA save rolls the whole unit back (receipt
   included) and answers 409 `concurrent-modification`: retry under the same key.
6. **No migration.** The columns, the check constraint and the partial index already carry the states.

## Consequences

- An RMA now tells its story, and a closed RMA frees its order line for a new return.
- **Multi-parcel gap (accepted).** The first receipt that names an RMA receives it and the first receipt
  whose matched lines are all graded closes it ("first completed receipt wins", as for the advice
  outcome in ADR 0012). A second parcel for the same RMA still opens and is graded, but moves nothing;
  a partial delivery followed by a later one is therefore closed after the first parcel is graded.
- A `RECEIVED` RMA whose receipt is never fully graded stays `RECEIVED` (and open) until it is.
- `rma-not-receivable` stays mapped in the HTTP error table but is unreachable: the use cases guard
  the status before calling the transition.
- Two more types on the events topic: consumers that dispatch on `type` and ignore unknown types are
  unaffected; the catalogue in ADR 0004 and the AsyncAPI list them.
- Left out on purpose: an operator close or cancel, a quantity-based close, reopening, and a
  per-parcel receipt ledger on the RMA.
