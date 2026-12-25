package retailnetwork

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/claudioed/returns-processing/internal/application/errdesc"
)

// Not parallel: it swaps the global provider.
func TestNetworkCallsHaveClientSpansAndLogReasonsDropTheBody(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter)))
	t.Cleanup(func() { otel.SetTracerProvider(noop.NewTracerProvider()) })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "jane@example.com", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	c, err := newReturnsClient(srv.URL, "vendor-1", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.pollAdvices(context.Background(), time.Time{})
	if err == nil || strings.Contains(errdesc.Describe(err), "jane") {
		t.Errorf("log reason = %q", errdesc.Describe(err))
	}
	if len(exporter.GetSpans()) != 1 {
		t.Errorf("spans = %d, want one client span", len(exporter.GetSpans()))
	}
}
