package mcp_test

import (
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace/noop"
)

// Not parallel: it swaps the global provider.
func TestEachToolCallIsOneSpanWithABoundedName(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter)))
	t.Cleanup(func() { otel.SetTracerProvider(noop.NewTracerProvider()) })

	h := newHarness(t)
	session := h.session
	call(t, session, "list_returns_by_order", map[string]any{"order_id": "ord-1"})
	call(t, session, "get_return", map[string]any{"rma_id": "rma-unknown"})

	spans := exporter.GetSpans()
	if len(spans) != 2 {
		t.Fatalf("spans = %d, want one per call", len(spans))
	}
	for i, want := range []struct {
		name string
		code codes.Code
	}{{"mcp.tool list_returns_by_order", codes.Unset}, {"mcp.tool get_return", codes.Error}} {
		if spans[i].Name != want.name || spans[i].Status.Code != want.code {
			t.Errorf("span %d = %s %v, want %s %v", i, spans[i].Name, spans[i].Status.Code, want.name, want.code)
		}
	}
}
