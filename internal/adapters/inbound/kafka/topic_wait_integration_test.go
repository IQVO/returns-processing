//go:build integration

package kafka_test

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"testing"
	"time"

	kafkago "github.com/segmentio/kafka-go"
	tckafka "github.com/testcontainers/testcontainers-go/modules/kafka"

	"github.com/claudioed/returns-processing/internal/adapters/inbound/kafka"
	"github.com/claudioed/returns-processing/internal/adapters/kafka/cloudevents"
	"github.com/claudioed/returns-processing/internal/adapters/outbound/postgres"
	"github.com/claudioed/returns-processing/internal/analytics/report"
	"github.com/claudioed/returns-processing/internal/application/usecases"
	"github.com/claudioed/returns-processing/internal/testing/kafkatest"
	"github.com/claudioed/returns-processing/internal/testing/pgtest"
)

// ADR 0015: a consumer group that joins while its topic does not exist yet
// must pick the topic up once it appears, without a restart. Each of the four
// group consumers of this service (order lines, manifests, product
// classifications, analytics) starts BEFORE its topic exists; the topic (and
// one valid event) appear afterwards; the effect must land and the offset must
// be committed.
//
// The shared test broker (internal/testing/kafkatest) has topic
// auto-creation OFF, and the group coordinator is bootstrapped BEFORE the
// consumer starts. Both matter:
//
//   - A broker that auto-creates topics creates the topic from the consumer's
//     own metadata round trips, so the missing-topic window never exists.
//   - On a fresh cluster the FIRST group join fails for several seconds with
//     Group Coordinator Not Available (the internal offsets topic is still
//     bootstrapping); a topic appearing inside that window beats the first
//     successful join and masks the defect. A throwaway group bootstraps the
//     coordinator first, so the consumer's join succeeds immediately while its
//     topic is still missing: kafka-go's leader then assigns no partitions
//     and, with WatchPartitionChanges off (the default, and this repo's
//     reader), nothing ever triggers the rebalance when the topic appears.

// The broker itself is booted by internal/testing/kafkatest (testcontainers);
// the module is referenced here so the import stays reachable from this
// Kafka-touching file (the fleet's TestKafkaIntegrationTestsUseTestcontainers
// reads exactly that).
var _ = tckafka.Run

// recordingProjection counts the events the analytics consumer projects.
type recordingProjection struct {
	mu      sync.Mutex
	applied []report.Event
}

func (p *recordingProjection) Apply(_ context.Context, e report.Event) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.applied = append(p.applied, e)
	return true, nil
}

func (p *recordingProjection) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.applied)
}

// lateCase is one group consumer of this service: how to build and run it
// against a topic that does not exist yet, one valid event for it, and how to
// see the effect.
type lateCase struct {
	name  string
	base  string
	start func(t *testing.T, topic, group string) (landed func() bool)
	event func(t *testing.T) kafkatest.Message
}

func lateCases() []lateCase {
	return []lateCase{
		{"order-lines", kafka.OrderManagementTopic, startLateAllocations, func(t *testing.T) kafkatest.Message {
			return kafkatest.Message{Key: "ord-late", Value: envelope(t, kafka.TypeOrderAllocated, "/warehouse/order-management", "ord-late", "evt-late",
				map[string]any{"order_id": "ord-late", "promise_date": "2026-09-09T10:01:00Z",
					"lines": []map[string]any{{"line_no": 1, "sku": "SKU-LATE", "path_id": "pick"}}})}
		}},
		{"manifests", kafka.FulfillmentTopic, startLateManifests, func(t *testing.T) kafkatest.Message {
			return kafkatest.Message{Key: "ord-late-line-1", Value: envelope(t, kafka.TypePackageManifested, "/warehouse/fulfillment-execution",
				"ord-late-line-1", "evt-late", map[string]any{"package_id": "pkg-late", "order_ref": "ord-late-line-1"})}
		}},
		{"product-classes", kafka.ProductMasterTopic, startLateClasses, func(t *testing.T) kafkatest.Message {
			return kafkatest.Message{Key: "SKU-LATE", Value: envelope(t, kafka.TypeProductClassified, "/warehouse/product-master", "SKU-LATE", "evt-late",
				map[string]any{"sku": "SKU-LATE", "handling_tags": []string{"class:Standard"}, "temperature_class": "Ambient",
					"dot_hazard_class": 3, "classification_source": "native", "version": 1})}
		}},
		{"analytics", "warehouse.returns-processing.analytics", startLateAnalytics, func(t *testing.T) kafkatest.Message {
			at := time.Date(2026, 10, 21, 10, 0, 0, 0, time.UTC)
			value, err := cloudevents.New(cloudevents.Spec{
				ID: "evt-late", Entity: "returnreceipt", EventName: "ReturnReceiptOpened", Subject: "rcpt-late", Time: at,
				Stream: cloudevents.StreamAnalytics, Version: 1,
				Data: map[string]any{"receipt_id": "rcpt-late", "rma_id": nil, "site_id": "SITE-1", "opened_at": at.Format(time.RFC3339),
					"lines": []map[string]any{{"line_no": 1, "sku": "SKU-1", "quantity": 2, "rma_id": "rma-1"}}},
			})
			if err != nil {
				t.Fatal(err)
			}
			return kafkatest.Message{Key: "rcpt-late", Value: value}
		}},
	}
}

func startLateAllocations(t *testing.T, topic, group string) func() bool {
	pool := pgtest.NewPool(t)
	uc := &usecases.ApplyAllocations{
		UnitOfWork: postgres.NewUnitOfWork(pool), Processed: postgres.NewProcessedEvents(pool), Lines: postgres.NewAllocatedLines(pool),
	}
	runConsumer(t, kafka.NewAllocationsConsumerForTopic(kafkatest.Brokers(t), topic, group, uc, itLogger(t)))
	return func() bool { return pgtest.Count(t, pool, "allocated_lines") == 1 }
}

func startLateManifests(t *testing.T, topic, group string) func() bool {
	pool := pgtest.NewPool(t)
	uc := &usecases.ApplyManifest{
		UnitOfWork: postgres.NewUnitOfWork(pool), Processed: postgres.NewProcessedEvents(pool), Units: postgres.NewManifestedUnits(pool),
	}
	runConsumer(t, kafka.NewManifestsConsumerForTopic(kafkatest.Brokers(t), topic, group, uc, itLogger(t)))
	return func() bool { return pgtest.Count(t, pool, "manifested_units") == 1 }
}

func startLateClasses(t *testing.T, topic, group string) func() bool {
	pool := pgtest.NewPool(t)
	uc := &usecases.ApplyProductClassification{
		UnitOfWork: postgres.NewUnitOfWork(pool), Processed: postgres.NewProcessedEvents(pool), Classes: postgres.NewProductClasses(pool),
	}
	runConsumer(t, kafka.NewProductClassesConsumerForTopic(kafkatest.Brokers(t), topic, group, uc, itLogger(t)))
	return func() bool { return pgtest.Count(t, pool, "product_classes") == 1 }
}

func startLateAnalytics(t *testing.T, topic, group string) func() bool {
	projection := &recordingProjection{}
	c := kafka.NewAnalyticsConsumer(kafkatest.Brokers(t), topic, group, projection, slog.New(slog.NewTextHandler(testWriter{t}, nil)))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = c.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done; _ = c.Close() })
	return func() bool { return projection.count() == 1 }
}

// TestConsumersPickUpTopicCreatedAfterStart is the red-first evidence for the
// topic-existence wait (ADR 0015): every group consumer is started against a
// cluster where its topic does not exist yet (a fresh cluster before the
// producing context's first event); once the topic appears with one valid
// event, the effect must land and the offset be committed.
func TestConsumersPickUpTopicCreatedAfterStart(t *testing.T) {
	bootstrapGroupCoordinator(t)
	for _, tc := range lateCases() {
		t.Run(tc.name, func(t *testing.T) {
			// No topic creation here on purpose: the topic must NOT exist
			// when the consumer starts.
			stamp := time.Now().UnixNano()
			topic := fmt.Sprintf("%s.late-itest-%d", tc.base, stamp)
			group := groupFor("late-"+tc.name, topic)
			landed := tc.start(t, topic, group)

			// Leave the consumer alone against the missing topic for a
			// while: the group join succeeds (the coordinator is up) and
			// assigns nothing.
			time.Sleep(3 * time.Second)

			// The topic appears, with one valid event on it.
			kafkatest.CreateTopic(t, topic)
			kafkatest.CreateTopic(t, topic+kafka.DLQSuffix)
			kafkatest.Produce(t, topic, tc.event(t))

			eventually(t, "the consumer picked the topic up after it appeared", landed)
			assertCommittedPast(t, group, topic, 1)
		})
	}
}

// bootstrapGroupCoordinator joins a throwaway group on a throwaway topic and
// commits one offset, so the cluster's group coordinator (the internal
// offsets topic) is fully up before the consumer under test starts.
func bootstrapGroupCoordinator(t *testing.T) {
	t.Helper()
	topic := kafkatest.Topic(t, "bootstrap")
	kafkatest.Produce(t, topic, kafkatest.Message{Key: "boot", Value: []byte("bootstrap")})
	r := kafkago.NewReader(kafkago.ReaderConfig{Brokers: kafkatest.Brokers(t), Topic: topic, GroupID: "bootstrap-" + topic})
	defer func() { _ = r.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	m, err := r.FetchMessage(ctx)
	if err != nil {
		t.Fatalf("bootstrap reader: %v", err)
	}
	if err := r.CommitMessages(ctx, m); err != nil {
		t.Fatalf("bootstrap commit: %v", err)
	}
}
