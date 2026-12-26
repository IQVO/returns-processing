---
id: index
title: Architecture decision records
sidebar_label: ADR index
slug: /
---

# Architecture decision records

The decisions of `returns-processing`, in the order they were taken. The
ADR bodies are immutable; a changed decision gets a new ADR that supersedes
the old one. The *Status* column is copied from each ADR's own `## Status`
section.

| ADR | Title | Status |
| --- | --- | --- |
| [0001](/docs/adr/0001-returns-processing-bounded-context) | returns-processing as the owner of the reverse flow (RMA, return receipt, disposition) | Accepted (2026-10-20) |
| [0002](/docs/adr/0002-aggregates-and-policy) | the ReturnAuthorization, ReturnReceipt and Disposition aggregates, their invariants, and the DispositionPolicy as data | Accepted (2026-10-21) |
| [0003](/docs/adr/0003-local-copies-and-consumed-contracts) | event-fed local copies and the consumed contracts | Accepted (2026-10-21) |
| [0004](/docs/adr/0004-cloudevents-envelope-and-type-catalogue) | CloudEvents envelope and type catalogue | Accepted (2026-10-21) |
| [0005](/docs/adr/0005-transactional-outbox-and-relay) | the transactional outbox and its relay — events leave through the outbox only | Accepted (2026-10-21) |
| [0006](/docs/adr/0006-console-remote-web) | the console remote (returns_mfe) — a read-and-command screen over the existing REST | Accepted (2026-10-21) |
| [0007](/docs/adr/0007-analytics-read-side) | the analytics read side — own topic, own database, projector + reports | Accepted (2026-10-21) |
| [0008](/docs/adr/0008-a2a-inbound-adapter) | the A2A inbound adapter — a read-only Agent2Agent agent over the same read use cases | Accepted (2026-10-30) |
| [0009](/docs/adr/0009-adopt-the-fleet-rest-api-guideline) | adopt the fleet REST API guideline — noun routes, idempotent POSTs with a 409 on key reuse, keyset paging | Accepted (2026-11-01); superseded in part by ADR 0011 |
| [0010](/docs/adr/0010-agent-authority-levels-and-complete-mcp-surface) | agent authority levels and complete MCP surface — Agentic Standard v2 on the read-only MCP and A2A surfaces | Accepted (2026-11-02) |
| [0011](/docs/adr/0011-adopt-the-fleet-observability-standard) | adopt the fleet observability standard — OTLP traces and metrics, trace-correlated logs, one business counter | Accepted (2026-11-14) |
| [0012](/docs/adr/0012-network-return-advices-poller) | the network return-advices poller — the first vendor-connectivity seam, the advice view, receipts keyed by authorizationId, outcome submission | Accepted (2026-11-14) |
| [0013](/docs/adr/0013-retry-the-refusals-the-network-releases) | retry, under the same Idempotency-Key, the refusals the network releases (replay class RETRYABLE) — the outbound refusal table, bounded by a window | Accepted (2026-11-19) |
| [0014](/docs/adr/0014-rma-received-and-closed-by-the-receipt) | the receipt moves the RMA to RECEIVED and, once its matched lines are graded, to CLOSED — internal trigger, two new facts, no new route | Accepted (2026-12-13) |
| [0015](/docs/adr/0015-the-consumers-wait-for-their-topics-before-joining) | the consumers wait for their topics to exist before joining their groups — topic metadata poll per consumer, no upper bound, clean cancel; `/readyz` unchanged | Accepted (2026-12-15) |
| [0016](/docs/adr/0016-fleet-observability-standard-v2) | fleet observability standard v2 — database, Kafka, client and tool spans, trace context through the outbox envelope, value-free error texts | Accepted (2026-12-25) |
