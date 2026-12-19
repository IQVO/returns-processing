package http

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"

	"pgregory.net/rapid"

	"github.com/claudioed/returns-processing/internal/adapters/outbound/memory"
	"github.com/claudioed/returns-processing/internal/application/usecases"
	"github.com/claudioed/returns-processing/internal/application/views"
)

// idmRequest is one write request as a client sends it.
type idmRequest struct {
	method, path, body, key string
}

// idmAnswer is what the client got back the first time.
type idmAnswer struct {
	status int
	body   string
}

// idmRig is the whole service over the memory doubles behind the real router and the real
// Idempotency-Key middleware (memory store), driven with httptest.NewRecorder (no listener).
type idmRig struct {
	router http.Handler
	store  *memory.IdempotencyStore
	events *memory.Events
}

func newIdmRig(t *rapid.T) *idmRig {
	var (
		rmas, receipts, disp, policies = memory.NewRMAs(), memory.NewReceipts(), memory.NewDispositions(), memory.NewPolicies()
		events                         = &memory.Events{}
		allocated, manifested, classes = memory.NewAllocatedLines(), memory.NewManifestedUnits(), memory.NewProductClasses()
		ids, clock                     = memory.NewIDGen(), memory.Clock{T: T0}
	)
	if _, err := (&usecases.DeclareDispositionPolicy{Policies: policies, Clock: clock}).Execute(t.Context(), policyV1()); err != nil {
		t.Fatal(err)
	}
	for _, o := range []string{"ord-1", "ord-2"} {
		allocated.Put(o, 1, views.AllocatedLine{SKU: "SKU-1"})
		manifested.PutByOrderLine(o, 1, views.ManifestedUnit{PackageID: "pkg-" + o, ManifestedAt: T0})
	}
	store := memory.NewIdempotencyStore()
	srv := &Server{
		AuthorizeReturn:   &usecases.AuthorizeReturn{RMAs: rmas, Policies: policies, Allocated: allocated, Manifested: manifested, Events: events, IDs: ids, Clock: clock},
		GetReturn:         &usecases.GetReturn{RMAs: rmas},
		ListByOrder:       &usecases.ListReturnsByOrder{RMAs: rmas},
		OpenReturnReceipt: &usecases.OpenReturnReceipt{Receipts: receipts, Events: events, IDs: ids, Clock: clock, RMAs: rmas},
		InspectReturnLine: &usecases.InspectReturnLine{Receipts: receipts, Dispositions: disp, Policies: policies, Products: classes,
			Events: events, IDs: ids, Clock: clock, RMAs: rmas},
		OverrideDisposition:      &usecases.OverrideDisposition{Dispositions: disp, Events: events, IDs: ids, Clock: clock},
		DeclareDispositionPolicy: &usecases.DeclareDispositionPolicy{Policies: policies, Clock: clock},
		GetDispositionPolicy:     &usecases.GetDispositionPolicy{Policies: policies},
		Idempotency:              NewIdempotency(store, memory.NewUnitOfWork(), clock).Middleware,
		Readiness:                &Readiness{},
		Logger:                   slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	return &idmRig{router: NewRouter(srv), store: store, events: events}
}

func (r *idmRig) published() int {
	return len(r.events.RMAEventNames()) + len(r.events.ReceiptEventNames()) + len(r.events.DispositionEventNames())
}

func (r *idmRig) send(q idmRequest) *httptest.ResponseRecorder {
	req := httptest.NewRequest(q.method, q.path, strings.NewReader(q.body))
	if q.key != "" {
		req.Header.Set(IdempotencyKeyHeader, q.key)
	}
	rec := httptest.NewRecorder()
	r.router.ServeHTTP(rec, req)
	return rec
}

// idmHarness: the model is the map key -> (request, first answer). Every answer with a status below 500 is
// stored under its key (the middleware's contract); a retry with the same key and request replays it
// byte for byte with Idempotency-Replayed: true and publishes nothing; the same key on another request is
// 409 idempotency-key-reused; a missing key is 400 before any handler runs.
type idmHarness struct {
	cov     *modelCoverage
	rig     *idmRig
	n       int
	keys    []string
	sent    map[string]idmRequest
	answers map[string]idmAnswer
	rmas    []string
	rcpts   []string
	disps   []string
}

func (h *idmHarness) newKey() string {
	h.n++
	return "key-" + strconv.Itoa(h.n)
}

// fresh sends q under a new key and records the first answer; created ids are harvested from 2xx bodies
// and must not be empty.
func (h *idmHarness) fresh(t *rapid.T, name string, q idmRequest, idField string, into *[]string) {
	stored := h.rig.store.Len()
	rec := h.rig.send(q)
	if rec.Header().Get(IdempotencyReplayedHeader) != "" {
		t.Fatalf("%s: a first execution carries %s", name, IdempotencyReplayedHeader)
	}
	if rec.Code >= http.StatusInternalServerError {
		t.Fatalf("%s %s: %d %s", q.method, q.path, rec.Code, rec.Body.String())
	}
	if h.rig.store.Len() != stored+1 {
		t.Fatalf("%s: answer %d not stored under its key (store %d -> %d)", name, rec.Code, stored, h.rig.store.Len())
	}
	h.keys = append(h.keys, q.key)
	h.sent[q.key] = q
	h.answers[q.key] = idmAnswer{status: rec.Code, body: rec.Body.String()}
	if rec.Code >= http.StatusMultipleChoices {
		h.cov.ran("refused:" + name)
		return
	}
	h.cov.ran("ok:" + name)
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("%s: 2xx body %q: %v", name, rec.Body.String(), err)
	}
	id := idmField(m, idField)
	if id == "" {
		t.Fatalf("%s: 2xx without %s: %s", name, idField, rec.Body.String())
	}
	*into = append(*into, id)
}

func idmPick(t *rapid.T, ids []string, label string) string {
	if len(ids) == 0 || rapid.IntRange(0, 5).Draw(t, label+"Unknown") == 0 {
		return "none-1"
	}
	return rapid.SampledFrom(ids).Draw(t, label)
}

func (h *idmHarness) authorize(t *rapid.T) {
	order := rapid.SampledFrom([]string{"ord-1", "ord-2", "ord-9"}).Draw(t, "order")
	qty := rapid.SampledFrom([]int{1, 2, 6}).Draw(t, "qty")
	body := `{"orderId":"` + order + `","lineNo":1,"sku":"SKU-1","quantity":` + strconv.Itoa(qty) + `,"siteId":"WH1","reasonCode":"DAMAGED"}`
	h.fresh(t, "authorize", idmRequest{method: http.MethodPost, path: "/returns", body: body, key: h.newKey()}, "rmaId", &h.rmas)
}

func (h *idmHarness) openReceipt(t *rapid.T) {
	rma := idmPick(t, h.rmas, "rma")
	body := `{"siteId":"WH1","lines":[{"lineNo":1,"sku":"SKU-1","quantity":` + strconv.Itoa(rapid.IntRange(0, 2).Draw(t, "rqty")) + `,"kind":"MATCHED","rmaId":"` + rma + `"}]}`
	h.fresh(t, "open", idmRequest{method: http.MethodPost, path: "/returns/" + rma + "/receipts", body: body, key: h.newKey()}, "receiptId", &h.rcpts)
}

func (h *idmHarness) inspect(t *rapid.T) {
	rcpt := idmPick(t, h.rcpts, "rcpt")
	grade := rapid.SampledFrom([]string{"A", "C", "SCRAP", "Z"}).Draw(t, "grade")
	body := `{"grade":"` + grade + `","quantity":1,"reasonCodes":["SCUFFED"]}`
	h.fresh(t, "inspect", idmRequest{method: http.MethodPost, path: "/receipts/" + rcpt + "/lines/1/inspections", body: body, key: h.newKey()}, "disposition.dispositionId", &h.disps)
}

func (h *idmHarness) override(t *rapid.T) {
	d := idmPick(t, h.disps, "disp")
	reason := rapid.SampledFrom([]string{"operator call", ""}).Draw(t, "reason")
	body := `{"outcome":"RTV","reason":"` + reason + `"}`
	h.fresh(t, "override", idmRequest{method: http.MethodPost, path: "/dispositions/" + d + "/overrides", body: body, key: h.newKey()}, "dispositionId", &h.disps)
}

// idmField digs a dotted string field ("disposition.dispositionId") out of a decoded JSON body.
func idmField(m map[string]any, path string) string {
	parts := strings.Split(path, ".")
	for _, p := range parts[:len(parts)-1] {
		inner, _ := m[p].(map[string]any)
		m = inner
	}
	s, _ := m[parts[len(parts)-1]].(string)
	return s
}
