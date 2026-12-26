//go:build integration

package postgres_test

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/claudioed/returns-processing/internal/adapters/outbound/postgres"
	"github.com/claudioed/returns-processing/internal/domain/returnauthorization"
	"github.com/claudioed/returns-processing/internal/testing/pgtest"
)

// Not parallel: it swaps the global provider.
func TestPoolIsTracedAndTheOutboxStoresTheTraceContext(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	otel.SetTracerProvider(provider)
	t.Cleanup(func() { otel.SetTracerProvider(noop.NewTracerProvider()) })

	pool, err := postgres.NewPool(context.Background(), pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	ctx, parent := provider.Tracer("test").Start(context.Background(), "request")
	if err := postgres.NewOutbox(pool).PublishRMAEvents(ctx, returnauthorization.ReturnAuthorizationClosed{}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "SELECT 'jane@example.com'::int"); err == nil {
		t.Fatal("want a server error")
	}
	parent.End()

	var stored string
	if err := pool.QueryRow(context.Background(), "SELECT payload->'trace'->>'traceparent' FROM outbox").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if want := parent.SpanContext().TraceID().String(); len(stored) != 55 || stored[3:35] != want {
		t.Errorf("stored traceparent = %q, want trace %s", stored, want)
	}

	children := 0
	for _, s := range exporter.GetSpans() {
		if s.Parent.TraceID() != parent.SpanContext().TraceID() {
			continue
		}
		children++
		for _, e := range s.Events {
			for _, a := range e.Attributes {
				if a.Key == "exception.message" && a.Value.AsString() != "ERROR: redacted (SQLSTATE 22P02)" {
					t.Errorf("span carries server error text: %q", a.Value.AsString())
				}
			}
		}
	}
	if children == 0 {
		t.Error("no query span under the request span")
	}
}
