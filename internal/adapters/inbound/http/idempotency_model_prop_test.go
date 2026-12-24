package http

import (
	"net/http"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// retry re-sends an earlier request with its key and body: the stored first answer comes back byte for
// byte, marked Idempotency-Replayed: true, and nothing is published or stored.
func (h *idmHarness) retry(t *rapid.T) {
	if len(h.keys) == 0 {
		t.Skip("no request sent yet")
	}
	key := rapid.SampledFrom(h.keys).Draw(t, "retryKey")
	events, stored := h.rig.published(), h.rig.store.Len()
	rec := h.rig.send(h.sent[key])
	want := h.answers[key]
	if rec.Code != want.status || rec.Body.String() != want.body || rec.Header().Get(IdempotencyReplayedHeader) != "true" {
		t.Fatalf("retry of %s: %d %q (replayed %q), first answer %d %q", key, rec.Code, rec.Body.String(), rec.Header().Get(IdempotencyReplayedHeader), want.status, want.body)
	}
	h.unchanged(t, "retry", events, stored)
	h.cov.ran("retry:" + idmStatus(want.status))
}

// reuse sends an earlier key with another request (a different body, or another path): 409
// idempotency-key-reused, nothing published or stored, and the first answer stays the stored one.
func (h *idmHarness) reuse(t *rapid.T) {
	if len(h.keys) == 0 {
		t.Skip("no request sent yet")
	}
	key := rapid.SampledFrom(h.keys).Draw(t, "reuseKey")
	q := h.sent[key]
	if rapid.Bool().Draw(t, "otherPath") {
		// another wrapped route (an unknown route never reaches the middleware)
		if q.path == "/returns" {
			q.path = "/dispositions/none-1/overrides"
		} else {
			q.path = "/returns"
		}
	} else {
		q.body += " "
	}
	events, stored := h.rig.published(), h.rig.store.Len()
	rec := h.rig.send(q)
	if rec.Code != http.StatusConflict || !containsSlug(rec.Body.String(), "idempotency-key-reused") {
		t.Fatalf("reuse of %s on %s: %d %s", key, q.path, rec.Code, rec.Body.String())
	}
	h.unchanged(t, "reuse", events, stored)
	h.cov.ran("ok:reuse")
}

// noKey sends a write without a key: 400 idempotency-key-required before any handler runs.
func (h *idmHarness) noKey(t *rapid.T) {
	events, stored := h.rig.published(), h.rig.store.Len()
	rec := h.rig.send(idmRequest{method: http.MethodPost, path: "/returns", body: `{"orderId":"ord-1","lineNo":1,"sku":"SKU-1","quantity":1,"siteId":"WH1","reasonCode":"DAMAGED"}`})
	if rec.Code != http.StatusBadRequest || !containsSlug(rec.Body.String(), "idempotency-key-required") {
		t.Fatalf("write without a key: %d %s", rec.Code, rec.Body.String())
	}
	h.unchanged(t, "noKey", events, stored)
	h.cov.ran("ok:noKey")
}

func (h *idmHarness) unchanged(t *rapid.T, name string, events, stored int) {
	if h.rig.published() != events || h.rig.store.Len() != stored {
		t.Fatalf("%s changed the service: events %d -> %d, stored answers %d -> %d", name, events, h.rig.published(), stored, h.rig.store.Len())
	}
}

// check: the store holds exactly one answer per key the model sent.
func (h *idmHarness) check(t *rapid.T) {
	if h.rig.store.Len() != len(h.keys) {
		t.Fatalf("store holds %d answers, model sent %d keys", h.rig.store.Len(), len(h.keys))
	}
}

func (h *idmHarness) states() []string {
	var out []string
	for _, a := range h.answers {
		out = append(out, "ANSWERED_"+idmStatus(a.status))
	}
	return out
}

// idmStatus names a status code for the coverage labels.
func idmStatus(code int) string { return http.StatusText(code) }

func containsSlug(body, slug string) bool {
	return len(body) > 0 && strings.Contains(body, problemBaseURI+slug)
}

func runIdempotencyModel(t *testing.T, cov *modelCoverage) {
	rapid.Check(t, func(rt *rapid.T) {
		h := &idmHarness{cov: cov, rig: newIdmRig(rt), sent: map[string]idmRequest{}, answers: map[string]idmAnswer{}}
		cov.repeat(rt, map[string]func(*rapid.T){
			"authorize": h.authorize, "open": h.openReceipt, "inspect": h.inspect, "override": h.override,
			"retry": h.retry, "reuse": h.reuse, "noKey": h.noKey,
		}, h.check, h.states)
	})
}

// TestIdempotencyKeyModelProp: through the real router and Idempotency-Key middleware over the memory
// doubles, any mix of authorizations, receipts, inspections and overrides (good and refused), retries,
// reused keys and missing keys behaves like the key -> first-answer model: every answer below 500 is stored
// once under its key, a retry replays it byte for byte (Idempotency-Replayed: true) and publishes no second
// event, another request on a used key is 409 idempotency-key-reused, a missing key is 400, and created ids
// are never empty.
func TestIdempotencyKeyModelProp(t *testing.T) { runIdempotencyModel(t, nil) }

// TestIdempotencyKeyModelPropCoverage: the generators create, refuse, replay a 2xx and a 4xx, and reuse
// keys (stable at rapid's default 100 checks).
func TestIdempotencyKeyModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	runIdempotencyModel(t, cov)
	t.Logf("outcomes %v states %v", cov.actions, cov.states)
	cov.require(t, "ANSWERED_Created", "ANSWERED_OK", "ANSWERED_Not Found", "ANSWERED_Conflict", "ANSWERED_Bad Request")
	for _, o := range []string{"ok:authorize", "ok:open", "ok:inspect", "ok:override", "refused:authorize", "refused:open",
		"refused:inspect", "refused:override", "retry:Created", "retry:OK", "retry:Not Found", "retry:Conflict", "ok:reuse"} {
		if cov.actions[o] == 0 {
			t.Fatalf("outcome %s never happened (%v)", o, cov.actions)
		}
	}
}
