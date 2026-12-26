package requestlog_test

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/claudioed/returns-processing/internal/adapters/inbound/requestlog"
)

// Not parallel: it swaps the global provider.
func TestProbesGetNoSpan(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter)))
	t.Cleanup(func() { otel.SetTracerProvider(noop.NewTracerProvider()) })

	r := chi.NewRouter()
	requestlog.UseObservability(r, slog.New(slog.DiscardHandler), "svc")
	for _, path := range []string{"/healthz", "/readyz", "/returns/{rmaId}"} {
		r.Get(path, func(http.ResponseWriter, *http.Request) {})
	}
	for _, path := range []string{"/healthz", "/readyz", "/returns/rma-1"} {
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
	}

	spans := exporter.GetSpans()
	if len(spans) != 1 || spans[0].Name != "/returns/{rmaId}" {
		t.Errorf("spans = %v, want only the /returns/{rmaId} request", spans)
	}
}
