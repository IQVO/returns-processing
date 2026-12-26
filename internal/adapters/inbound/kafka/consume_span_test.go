package kafka

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	ce "github.com/cloudevents/sdk-go/v2/event"
	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
)

// Not parallel: it swaps the global provider.
func TestConsumeSpanRecordsTheFailureAndParentsTheDeadLetter(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter)))
	t.Cleanup(func() { otel.SetTracerProvider(noop.NewTracerProvider()) })

	dlq := &fakeDLQ{}
	l := &consumeLoop{
		reader: &fakeReader{}, logger: defaultLogger(nil), name: "test",
		handle: func(context.Context, kafkago.Message) error {
			return errors.Join(errPoison, errBadPayload, errors.New("jane@example.com"))
		},
		maxAttempts: 1,
		deadLetter: func(ctx context.Context, m kafkago.Message, cause error) error {
			return publishDeadLetter(ctx, dlq, m.Topic+DLQSuffix, m, cause)
		},
	}
	if err := l.process(context.Background(), RetryPolicy{}.withDefaults(), sleepCtx, kafkago.Message{Topic: "t"}); err != nil {
		t.Fatal(err)
	}

	spans := exporter.GetSpans()
	if len(spans) != 2 {
		t.Fatalf("spans = %d, want the publish and the process span", len(spans))
	}
	publish, process := spans[0], spans[1]
	if process.SpanKind != trace.SpanKindConsumer || process.Status.Code != codes.Error || process.Status.Description != errBadPayload.Error() {
		t.Errorf("consume span = %v %+v", process.SpanKind, process.Status)
	}
	if publish.SpanKind != trace.SpanKindProducer || publish.Parent.SpanID() != process.SpanContext.SpanID() {
		t.Errorf("dead-letter span is not a child of the consume span")
	}
}

func TestDecodeFailureNeverQuotesThePayload(t *testing.T) {
	e := ce.New()
	if err := e.SetData(ce.ApplicationJSON, json.RawMessage(`{"sku":"jane@example.com","version":"x"}`)); err != nil {
		t.Fatal(err)
	}
	_, err := decodeData[productClassifiedData](e)
	if !errors.Is(err, errBadPayload) {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "jane") {
		t.Errorf("the decode error quotes the payload: %v", err)
	}
}
