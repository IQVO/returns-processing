# ADR 0015: the consumers wait for their topics before joining their groups

## Status

Accepted (2026-12-15). Additive: no contract, schema, environment variable or
readiness change. Applies the fleet fix first made in inbound-receiving (its
ADR 0028) to the four group consumers of this repository. It leaves the
readiness rule exactly as it is: `/readyz` checks that a broker answers a
metadata request, never a topic.

## Context

`cmd/api` runs three read-model consumers (order lines over
`warehouse.order-management.events`, manifests over
`warehouse.fulfillment.events`, product classifications over
`warehouse.product-master.events`; ADR 0003) and `cmd/returns-projector` runs
the analytics consumer over `warehouse.returns-processing.analytics` (ADR 0007).
Three of those topics belong to other bounded contexts and the fourth is
filled by this service's own relay; none exists on a fresh cluster until its
producer publishes its first event (the broker auto-creates topics on first
write; this service never creates one). A consumer can therefore start before
its topic exists, and on kafka-go v0.4.51 that is unrecoverable without a
restart:

- `kafkago.NewReader` starts the consumer group join at **construction**,
  not at the first fetch.
- kafka-go's group leader tolerates a missing topic and returns a generation
  with **empty assignments**.
- `WatchPartitionChanges` is off (the default, and this repository's readers),
  so nothing triggers the rebalance when the topic later appears: the
  heartbeat keeps the empty generation alive and the reader stays silent.

The readers already carry an `ErrorLogger` (`readerErrorLogger`) and the
integration docs said a missing topic is retried ("logs `kafka reader error;
retrying` and keeps trying"). That holds for errors on a joined reader, not for
the group join: with a missing topic the join succeeds with an empty
assignment, so there is nothing to retry and the consumer never receives a
message. The local copies stay empty (`LINE_NOT_MANIFESTED`, no
classification) and the analytics reports answer `as_of: null` while the
producers publish happily. No older ADR
recorded this limit, so the index carries no status note; the row for this ADR
is the record.

Red-first evidence: `TestConsumersPickUpTopicCreatedAfterStart`
(`internal/adapters/inbound/kafka/topic_wait_integration_test.go`) starts each
real consumer (one subtest per consumer) against the shared testcontainers
Kafka of `internal/testing/kafkatest`
(`confluentinc/confluent-local:7.6.1`, `auto.create.topics.enable=false`)
before its topic exists, creates the topic 3 s later and publishes one valid
event for that consumer. On unmodified `develop` all four subtests fail:
`topic_wait_integration_test.go:170: timed out waiting for the consumer picked
the topic up after it appeared` (after the 90 s helper timeout each); with the
wait they pass.

Two near-misses hide the defect on other setups, and the test is built around
them:

- On a broker with `auto.create.topics.enable=true` the consumer's own
  metadata round trips create the topic, so the missing-topic window never
  exists.
- On a fresh cluster the FIRST group join fails for several seconds with
  `[15] Group Coordinator Not Available` while the internal offsets topic
  bootstraps; a topic appearing inside that window beats the first successful
  join and masks the defect. The test bootstraps the coordinator with a
  throwaway group first.

## Decision

1. `Consumer.Run` and `AnalyticsConsumer.Run` wait (`topicWait`) until the
   consumed topic exists with a leader, polling the broker metadata, and only
   then build their reader (`lazyReader`): the join starts inside
   `kafkago.NewReader`, so the reader must not exist before the wait ends. The
   constructors no longer build the reader; `Run` does, exactly once, with the
   same configuration as before (`readerConfig` plus `readerErrorLogger`). A
   `Reader` injected on the struct (unit-test fakes) is used as-is, so the
   existing unit tests are unchanged.
2. Sites covered: every group-joining `kafkago.NewReader` in the repository,
   two construction sites for four consumers:
   - `newConsumer` in `internal/adapters/inbound/kafka/consumer.go`, shared by
     the order-lines, manifests and product-classifications consumers;
   - `NewAnalyticsConsumer` in `internal/adapters/inbound/kafka/analytics_consumer.go`.

   Each consumer reads a single topic, so each waits for its own topic only,
   independently of the others. The `NewReader` call in
   `internal/testing/kafkatest` (`ReadN`) is a group-less partition reader used
   by tests: not a site, left as it is.
3. Wait semantics: capped exponential backoff (250 ms doubling to 5 s), **no
   upper bound**, one INFO log per ~10 s naming the missing topics
   (`consumed topics do not exist yet; the consumer group has not joined`), and
   a cancelled context returns the context error (a clean stop, as the
   composition roots already expect from a cancelled consumer). A probe error
   (broker down at boot) is retried exactly like a missing topic.
4. The probe never creates a topic. Each poll uses a FRESH `kafkago.Transport`
   (a shared transport serves metadata from its cached layout and would keep
   answering "does not exist" after the topic appeared); the transport's own
   discovery request asks for all topics and never names, or auto-creates, a
   missing one.
5. Topics stay OUT of `/readyz`. The wait sits in the consumer start path only.

## Consequences

- A fresh cluster converges without a pod restart: each producer's first event
  creates its topic, that consumer's wait ends, its group joins.
- A Kafka outage at boot is absorbed by the wait, which retries (logging at
  most every ~10 s). A broker going away AFTER a successful join is unchanged
  (the reader error still ends the consumer and the process).
- `Close()` before `Run`, or during the wait, releases only the DLQ writer.
- The dead-letter topics (`...events.dlq`, `...analytics.dlq`) are a writer
  concern and are untouched.
- The wait is a local copy (no shared module across repositories), as in the
  other fleet repositories that adopt it.

## Out of scope

- A `/readyz` change (rejected: readiness checks the broker, not the topics).
- kafka-go's `WatchPartitionChanges` as the alternative: a broader behavioural
  change than waiting once at startup, not verified against this defect.
- Topic creation by the service.
