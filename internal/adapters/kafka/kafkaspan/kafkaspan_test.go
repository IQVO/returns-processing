package kafkaspan_test

import (
	"context"
	"testing"

	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/claudioed/returns-processing/internal/adapters/kafka/kafkaspan"
)

const stored = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"

func record(t *testing.T) *tracetest.InMemoryExporter {
	t.Helper()
	exporter := tracetest.NewInMemoryExporter()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter)))
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() {
		otel.SetTracerProvider(noop.NewTracerProvider())
		otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator())
	})
	return exporter
}

func value(headers []kafkago.Header, key string) string {
	for _, h := range headers {
		if h.Key == key {
			return string(h.Value)
		}
	}
	return ""
}

func TestProducerAndConsumerContinueTheStoredTrace(t *testing.T) {
	exporter := record(t)
	_, producer, headers := kafkaspan.Produce(context.Background(), "t.events",
		[]kafkago.Header{{Key: "content-type", Value: []byte("x")}, {Key: "traceparent", Value: []byte(stored)}}, false)
	producer.End()
	_, consumer := kafkaspan.Consume(context.Background(), kafkago.Message{Topic: "t.events", Headers: headers})
	consumer.End()

	spans := exporter.GetSpans()
	if len(spans) != 2 {
		t.Fatalf("spans = %d, want 2", len(spans))
	}
	sent, got := spans[0], spans[1]
	if sent.SpanKind != trace.SpanKindProducer || sent.Name != "publish t.events" || sent.Parent.SpanID().String() != "b7ad6b7169203331" {
		t.Errorf("producer span = %s %v parent %s", sent.Name, sent.SpanKind, sent.Parent.SpanID())
	}
	if got.SpanKind != trace.SpanKindConsumer || got.Parent.SpanID() != sent.SpanContext.SpanID() {
		t.Errorf("consumer span is not the child of the producer span: %v", got.Parent.SpanID())
	}
	if len(headers) != 2 || value(headers, "traceparent") == stored {
		t.Errorf("headers = %v, want content-type and the producer's traceparent", headers)
	}
}

func TestProduceLeavesAnUntracedRowsHeadersAlone(t *testing.T) {
	record(t)
	_, span, headers := kafkaspan.Produce(context.Background(), "t.events",
		[]kafkago.Header{{Key: "content-type", Value: []byte("x")}}, false)
	span.End()
	if len(headers) != 1 {
		t.Errorf("headers = %v, want them unchanged", headers)
	}
}
