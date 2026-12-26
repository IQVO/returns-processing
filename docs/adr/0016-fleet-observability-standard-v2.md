# ADR 0016: Adopt fleet observability standard v2

## Status

Accepted (2026-12-25). Supersedes in part [ADR 0011](0011-adopt-the-fleet-observability-standard.md): its
"Trace context across Kafka: not done" paragraph no longer holds.

## Context

ADR 0011 brought telemetry setup, the HTTP chain and one business counter. It left no database spans,
no client span for the retail-network calls, no Kafka spans, no MCP tool spans, `/readyz` in traces,
and error texts from Postgres and the CloudEvents decoder, which quote the offending values, in logs,
spans and the `x-dlq-error` header.

## Decision

- Every pool is opened by `outbound/pgtrace` (otelpgx plus pool stats). Server error text is replaced
  by `redacted` before it reaches a span; the SQLSTATE stays.
- The retail-network client uses `otelhttp`.
- The outbox table has no `headers` column, so the write stores the W3C trace context in the payload
  envelope (`trace`, omitted when there is none). The relay sends it as headers under one producer span
  per message. No migration; an older binary ignores the member.
- Every consumed message has a consumer span; dead-letter publishes have a producer span.
- One span per MCP tool call and per A2A skill, with client-chosen names mapped to `unknown`.
- Probes (`/healthz`, `/readyz`) get no span, metric or log line.
- Errors are described through `application/errdesc` before they are logged or put on a span. A decode
  failure names the field and JSON kind only; events that can never be applied log a fixed reason.

## Consequences

- Published messages may carry `traceparent` and `tracestate` headers. Payloads and schemas are unchanged.
- `x-dlq-error` no longer contains the payload for decode failures; the dead letter's value still does.
- Nginx frontends have no browser RUM.
