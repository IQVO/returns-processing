// Package kafkaspan starts the producer and consumer spans of the service's
// Kafka messages and carries the W3C trace context between them (ADR 0016).
// Span names and attributes hold topics only, never keys or payloads.
package kafkaspan

import (
	"context"

	kafkago "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

const scope = "github.com/claudioed/returns-processing/internal/adapters/kafka/kafkaspan"

const traceParent = "traceparent"

// Consume starts the consumer span of msg as a child of the trace context in
// its headers, if any.
func Consume(ctx context.Context, msg kafkago.Message) (context.Context, trace.Span) {
	return start(extract(ctx, msg.Headers), "process", msg.Topic, trace.SpanKindConsumer)
}

// Produce starts the producer span of one message to topic and returns the
// headers to send. The parent is the trace context stored in headers, else the
// span in ctx. replaceParent stamps the new span's context on the headers;
// without it only an existing traceparent is replaced.
func Produce(ctx context.Context, topic string, headers []kafkago.Header, replaceParent bool) (context.Context, trace.Span, []kafkago.Header) {
	stored := has(headers, traceParent)
	if stored {
		ctx = extract(ctx, headers)
	}
	ctx, span := start(ctx, "publish", topic, trace.SpanKindProducer)
	if (!stored && !replaceParent) || !span.SpanContext().IsValid() {
		return ctx, span, headers
	}
	carrier := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(ctx, carrier)
	out := make([]kafkago.Header, 0, len(headers)+len(carrier))
	for _, h := range headers {
		if h.Key != traceParent && h.Key != "tracestate" {
			out = append(out, h)
		}
	}
	for _, key := range []string{traceParent, "tracestate"} {
		if v := carrier.Get(key); v != "" {
			out = append(out, kafkago.Header{Key: key, Value: []byte(v)})
		}
	}
	return ctx, span, out
}

func start(ctx context.Context, operation, topic string, kind trace.SpanKind) (context.Context, trace.Span) {
	return otel.Tracer(scope).Start(ctx, operation+" "+topic, trace.WithSpanKind(kind), trace.WithAttributes(
		attribute.String("messaging.system", "kafka"),
		attribute.String("messaging.operation.name", operation),
		attribute.String("messaging.destination.name", topic),
	))
}

func extract(ctx context.Context, headers []kafkago.Header) context.Context {
	carrier := propagation.MapCarrier{}
	for _, h := range headers {
		carrier[h.Key] = string(h.Value)
	}
	return otel.GetTextMapPropagator().Extract(ctx, carrier)
}

func has(headers []kafkago.Header, key string) bool {
	for _, h := range headers {
		if h.Key == key {
			return true
		}
	}
	return false
}
