// Package http is the REST inbound adapter: every route of apis/openapi.yaml
// (.claude/rules/rest-api.md) on a chi router, RFC 7807 problem documents for
// every error, the Idempotency-Key middleware of the writes, the NUL-byte
// guard and the liveness/readiness endpoints. It has no auth middleware
// (fleet decision 2026-09-11;
// internal/architecture's TestNoAuthMiddlewareReintroduced).
package http

import (
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/riandyrn/otelchi"
	otelchimetric "github.com/riandyrn/otelchi/metric"

	"github.com/claudioed/returns-processing/internal/adapters/inbound/requestlog"
	"github.com/claudioed/returns-processing/internal/application/usecases"
)

// defaultServiceName names the server span and the request-duration histogram
// when a Server does not carry the service name of its binary.
const defaultServiceName = "returns-processing"

// Server holds the use cases the handlers call.
type Server struct {
	AuthorizeReturn *usecases.AuthorizeReturn
	GetReturn       *usecases.GetReturn
	ListByOrder     *usecases.ListReturnsByOrder

	OpenReturnReceipt *usecases.OpenReturnReceipt
	InspectReturnLine *usecases.InspectReturnLine

	OverrideDisposition      *usecases.OverrideDisposition
	DeclareDispositionPolicy *usecases.DeclareDispositionPolicy
	GetDispositionPolicy     *usecases.GetDispositionPolicy

	// Idempotency wraps the POSTs and the PUT (the fleet Idempotency-Key
	// middleware, Idempotency.Middleware, built by cmd/ over the Postgres
	// adapters); nil leaves the routes unwrapped (handler unit tests only:
	// cmd/ always wires it).
	Idempotency func(http.Handler) http.Handler
	// Readiness backs GET /readyz; nil means always ready.
	Readiness *Readiness

	// Logger writes the request log line (nil = slog.Default()). Hand it the
	// trace-correlating handler of the composition root so each line carries
	// the trace_id/span_id of the request's server span.
	Logger *slog.Logger
	// ServiceName is the otelchi server-span / request-duration service name
	// (the binary's OTEL_SERVICE_NAME; empty = returns-processing).
	ServiceName string
}

// observe mounts the fleet observability middleware (ADR 0011), in the
// standard order: RequestID, otelchi (server span named after the route
// pattern), the request-duration histogram, RequestLogger. telemetry.Setup
// must have run before the router is built: otelchimetric binds the global
// MeterProvider at construction.
func observe(r *chi.Mux, logger *slog.Logger, serviceName string) {
	if serviceName == "" {
		serviceName = defaultServiceName
	}
	r.Use(middleware.RequestID)
	// Probe endpoints (/healthz) fire every few seconds per pod; excluding them
	// from otelchi spans and the otelchimetric RED histogram keeps dashboards and
	// traces free of health-check noise.
	r.Use(otelchi.Middleware(serviceName, otelchi.WithChiRoutes(r),
		otelchi.WithFilter(func(r *http.Request) bool { return r.URL.Path != "/healthz" })))
	requestDuration := otelchimetric.NewServerRequestDuration(otelchimetric.NewBaseConfig(serviceName))
	r.Use(func(next http.Handler) http.Handler {
		instrumented := requestDuration(next)
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path == "/healthz" {
				next.ServeHTTP(w, req)
				return
			}
			instrumented.ServeHTTP(w, req)
		})
	})
	r.Use(requestlog.RequestLogger(logger))
}

// NewRouter builds the chi router for every endpoint of apis/openapi.yaml
// (.claude/rules/rest-api.md). rejectNUL wraps the whole tree OUTSIDE the
// idempotency group, so a NUL request is refused before idempotency records
// anything.
func NewRouter(s *Server) http.Handler {
	r := chi.NewRouter()
	observe(r, s.Logger, s.ServiceName)
	r.Use(recoverPanic)
	r.Use(rejectNUL)

	r.Get("/healthz", handleHealthz)
	r.Get("/readyz", s.handleReadyz)

	r.Get("/returns", s.handleListReturnsByOrder)
	r.Get("/returns/{rmaId}", s.handleGetReturn)

	r.Get("/disposition-policies/current", s.handleGetCurrentPolicy)

	r.Group(func(r chi.Router) {
		if s.Idempotency != nil {
			r.Use(s.Idempotency)
		}
		r.Post("/returns", s.handleAuthorizeReturn)
		r.Post("/returns/{rmaId}/receipts", s.handleOpenReturnReceipt)
		r.Post("/receipts/{receiptId}/lines/{lineNo}/inspections", s.handleInspectReturnLine)
		r.Post("/dispositions/{dispositionId}/overrides", s.handleOverrideDisposition)
		r.Put("/disposition-policies/{version}", s.handleDeclarePolicy)
	})
	return r
}
