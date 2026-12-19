package returnauthorization

import (
	"reflect"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/returns-processing/internal/domain/shared"
)

// request: the factory with at most one fault. A malformed request is refused with the sentinel of its
// field and builds nothing; a valid one is a REQUESTED RMA with no events, which becomes the RMA under test
// once the current one is terminal (otherwise it is checked and dropped).
func (h *rmaModelHarness) request(rt *rapid.T) {
	in := h.validRequest(rt)
	want := mbRequestFault(rt, &in)
	r, err := Request(in)
	h.expect(rt, "request", want, func() error { return err }, func() {
		if got := viewRMA(r); got != (rmaView{ID: in.RMAID, SKU: mbSKU, Site: mbSite, Reason: mbReason, Order: in.OrderID,
			Line: in.LineNo, Qty: in.Quantity, Status: StatusRequested, Open: true}) || len(r.DomainEvents()) != 0 {
			rt.Fatalf("Request(%+v) = %+v with %d events", in, got, len(r.DomainEvents()))
		}
		if h.m.terminal() {
			h.adopt(r, in)
		}
	})
	if want != nil && r != nil {
		rt.Fatalf("refused Request returned an RMA")
	}
}

// mbRequestFault breaks at most one field of in and returns the documented refusal.
func mbRequestFault(rt *rapid.T, in *RequestInput) error {
	switch rapid.IntRange(0, 13).Draw(rt, "requestFault") {
	case 0:
		in.RMAID = " \t"
		return shared.ErrBlankID
	case 1:
		in.RMAID = "rma\x00"
		return shared.ErrNULInID
	case 2:
		in.OrderID = ""
		return shared.ErrBlankID
	case 3:
		in.SKU = "\u00a0"
		return shared.ErrBlankID
	case 4:
		in.Quantity = rapid.SampledFrom([]int64{0, -1}).Draw(rt, "badQty")
		return shared.ErrQuantityBelowOne
	case 5:
		in.SiteID = "W\x00"
		return shared.ErrNULInID
	case 6:
		in.ReasonCode = "  "
		return ErrBlankReasonCode
	case 7:
		in.LineNo = rapid.SampledFrom([]int32{0, -1}).Draw(rt, "badLine")
		return shared.ErrLineNoBelowOne
	}
	return nil
}

// authorize draws facts that pass in half the draws and otherwise break one invariant (or sit exactly on a
// boundary that passes: now == window end, quantity == cap, a blank sibling id).
func (h *rmaModelHarness) authorize(rt *rapid.T) {
	now := h.at(rt, "now")
	f := Facts{ManifestedWorkUnit: h.workUnit(), PolicyMaxUnits: h.qty + rapid.SampledFrom([]int64{0, 3}).Draw(rt, "slack"), Now: now}
	f.WindowEndsAt = mbT0.AddDate(0, 0, 30).In(mbZone)
	if rapid.Bool().Draw(rt, "faulty") {
		mbAuthorizeFault(rt, &f, h)
	}
	want := h.wantAuthorize(f)
	h.expect(rt, "authorize", want, func() error { return h.r.Authorize(f) }, func() {
		h.m.status, h.m.version, h.m.window, h.m.decided = StatusAuthorized, 1, f.WindowEndsAt.UTC(), f.Now.UTC()
		h.m.events = append(h.m.events, ReturnAuthorized{
			Header: Header{RMA: h.id, Version: 1, At: f.Now}, OrderRef: h.ref(rt), SKU: mbSKU, Quantity: h.qty,
			Site: mbSite, ReasonCode: mbReason, WindowEnds: f.WindowEndsAt.UTC(), Authorized: f.Now.UTC(),
		})
	})
}

func mbAuthorizeFault(rt *rapid.T, f *Facts, h *rmaModelHarness) {
	switch rapid.IntRange(0, 10).Draw(rt, "authorizeFault") {
	case 0:
		f.ExistingOpenRMAID = "rma-other"
	case 1:
		f.ExistingOpenRMAID = " " // blank: no sibling
	case 2:
		f.ManifestedWorkUnit = ""
	case 3:
		f.ManifestedWorkUnit = h.order + "-line-" + "0"
	case 4:
		f.WindowEndsAt = time.Time{}
	case 5:
		f.Now = time.Time{}
	case 6:
		f.Now = f.WindowEndsAt // the last legal instant
	case 7:
		f.Now = f.WindowEndsAt.Add(time.Nanosecond)
	case 8:
		f.PolicyMaxUnits = rapid.SampledFrom([]int64{0, -1}).Draw(rt, "badMax")
	case 9:
		f.PolicyMaxUnits = h.qty - 1
	default:
		f.PolicyMaxUnits = h.qty
	}
}

// wantAuthorize is the documented check order: terminal -> decided -> open sibling -> not manifested -> no
// window -> no timestamp -> expired -> bad cap -> quantity over the cap.
func (h *rmaModelHarness) wantAuthorize(f Facts) error {
	switch {
	case h.m.terminal():
		return ErrTerminal
	case h.m.status != StatusRequested:
		return ErrAlreadyDecided
	case f.ExistingOpenRMAID == "rma-other":
		return ErrOpenRMAExists
	case f.ManifestedWorkUnit != h.workUnit():
		return ErrLineNotManifested
	case f.WindowEndsAt.IsZero():
		return ErrNoWindow
	case f.Now.IsZero():
		return ErrNoTimestamp
	case f.Now.After(f.WindowEndsAt):
		return ErrWindowExpired
	case f.PolicyMaxUnits < 1:
		return ErrInvalidMaxUnits
	case h.qty > f.PolicyMaxUnits:
		return ErrQuantityExceedsPolicy
	}
	return nil
}

// reject: any of the four codes, an unknown one or none, at any instant. Drawn one time in three, so the
// terminal REJECTED does not starve the AUTHORIZED branch.
func (h *rmaModelHarness) reject(rt *rapid.T) {
	if rapid.IntRange(0, 2).Draw(rt, "rejectGate") != 0 {
		return
	}
	code := rapid.SampledFrom([]RejectionCode{RejectLineNotManifested, RejectReturnWindowExpired, RejectOpenRMAExists, RejectQuantityExceedsMax, "", "BOGUS"}).Draw(rt, "code")
	at := h.at(rt, "rejectAt")
	var want error
	switch {
	case h.m.terminal():
		want = ErrTerminal
	case h.m.status != StatusRequested:
		want = ErrAlreadyDecided
	case !code.Valid():
		want = ErrInvalidRejectionCode
	case at.IsZero():
		want = ErrNoTimestamp
	}
	h.expect(rt, "reject", want, func() error { return h.r.Reject(code, at) }, func() {
		h.m.status, h.m.version, h.m.reject, h.m.decided = StatusRejected, 1, code, at.UTC()
		h.m.events = append(h.m.events, ReturnAuthorizationRejected{
			Header: Header{RMA: h.id, Version: 1, At: at}, OrderRef: h.ref(rt), SKU: mbSKU, Quantity: h.qty,
			RejectionCode: code, RejectedAt: at.UTC(),
		})
	})
}

func (h *rmaModelHarness) received(rt *rapid.T) {
	at := h.at(rt, "receivedAt")
	h.expect(rt, "received", h.wantLater(StatusAuthorized, ErrNotAuthorized, at), func() error { return h.r.MarkReceived(at) }, func() {
		h.m.status, h.m.received = StatusReceived, at.UTC()
		h.m.version++
		h.m.events = append(h.m.events, ReturnAuthorizationReceived{
			Header: Header{RMA: h.id, Version: h.m.version, At: at}, OrderRef: h.ref(rt), SKU: mbSKU, Quantity: h.qty,
			Site: mbSite, Received: at.UTC(),
		})
	})
}

func (h *rmaModelHarness) closeCmd(rt *rapid.T) {
	at := h.at(rt, "closedAt")
	h.expect(rt, "close", h.wantLater(StatusReceived, ErrNotReceived, at), func() error { return h.r.Close(at) }, func() {
		h.m.status, h.m.closed = StatusClosed, at.UTC()
		h.m.version++
		h.m.events = append(h.m.events, ReturnAuthorizationClosed{
			Header: Header{RMA: h.id, Version: h.m.version, At: at}, OrderRef: h.ref(rt), SKU: mbSKU, Quantity: h.qty,
			Site: mbSite, Closed: at.UTC(),
		})
	})
}

// wantLater is the refusal order of MarkReceived and Close: terminal -> wrong state -> no timestamp.
func (h *rmaModelHarness) wantLater(from Status, wrong error, at time.Time) error {
	switch {
	case h.m.terminal():
		return ErrTerminal
	case h.m.status != from:
		return wrong
	case at.IsZero():
		return ErrNoTimestamp
	}
	return nil
}

// reload: the repository round trip. The snapshot is re-zoned (a database hands instants back in its own
// zone) before Restore; the restored RMA must be the same RMA in UTC with no pending events.
func (h *rmaModelHarness) reload(rt *rapid.T) {
	back := h.restoreRezoned(rt)
	h.r = back
	h.m.events = nil
	h.cov.ran("ok:reload")
}

func (h *rmaModelHarness) restoreRezoned(rt *rapid.T) *RMA {
	snap := h.r.Snapshot()
	zoned := snap
	for _, p := range []*time.Time{&zoned.WindowEndsAt, &zoned.DecidedAt, &zoned.ReceivedAt, &zoned.ClosedAt} {
		if !p.IsZero() {
			*p = p.In(mbZone)
		}
	}
	back, err := Restore(zoned)
	if err != nil {
		rt.Fatalf("Restore(Snapshot()) of a live %s RMA: %v", h.m.status, err)
	}
	if !reflect.DeepEqual(back.Snapshot(), snap) || len(back.DomainEvents()) != 0 {
		rt.Fatalf("snapshot round trip changed the RMA:\n%+v\n->\n%+v", snap, back.Snapshot())
	}
	return back
}

// check: every getter, the snapshot stamps and the pending events equal the model; Open follows the
// status; a terminal state has no way out; the re-zoned snapshot restores to the same RMA.
func (h *rmaModelHarness) check(rt *rapid.T) {
	want := rmaView{ID: h.id, SKU: mbSKU, Site: mbSite, Reason: mbReason, Order: h.order, Line: h.line, Qty: h.qty,
		Status: h.m.status, Reject: h.m.reject, Window: h.m.window, Version: h.m.version,
		Open: h.m.status == StatusRequested || h.m.status == StatusAuthorized || h.m.status == StatusReceived}
	if got := viewRMA(h.r); got != want {
		rt.Fatalf("RMA is\n%+v\nmodel says\n%+v", got, want)
	}
	s := h.r.Snapshot()
	if s.DecidedAt != h.m.decided || s.ReceivedAt != h.m.received || s.ClosedAt != h.m.closed {
		rt.Fatalf("stamps %v/%v/%v, model %v/%v/%v", s.DecidedAt, s.ReceivedAt, s.ClosedAt, h.m.decided, h.m.received, h.m.closed)
	}
	if evs := h.r.DomainEvents(); !reflect.DeepEqual(evs, h.m.events) {
		rt.Fatalf("events\n%+v\nmodel says\n%+v", evs, h.m.events)
	}
	h.restoreRezoned(rt)
}

func (h *rmaModelHarness) states() []string { return []string{string(h.m.status)} }

func runRMAModel(t *testing.T, cov *modelCoverage) {
	rapid.Check(t, func(rt *rapid.T) {
		h := newRMAModelHarness(rt, cov)
		cov.repeat(rt, map[string]func(*rapid.T){
			"request": h.request, "authorize": h.authorize, "reject": h.reject, "received": h.received,
			"close": h.closeCmd, "reload": h.reload,
		}, h.check, h.states)
	})
}

// TestRMAModelProp: random commands, legal and illegal for the current state, with facts that pass, fail
// and sit on every boundary, keep the RMA equal to the documented state machine: the right sentinel and
// nothing changed on a refusal; the right state, version, UTC stamps and exact events on success; REJECTED
// and CLOSED never leave; and a re-zoned Restore(Snapshot()) is always the same RMA.
func TestRMAModelProp(t *testing.T) { runRMAModel(t, nil) }

// TestRMAModelPropCoverage: the generators reach every state and every accepted and refused outcome of every
// command (stable at rapid's default 100 checks, which gremlins uses).
func TestRMAModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	runRMAModel(t, cov)
	t.Logf("outcomes %v states %v", cov.actions, cov.states)
	cov.require(t, string(StatusRequested), string(StatusAuthorized), string(StatusRejected), string(StatusReceived), string(StatusClosed))
	for _, c := range []string{"request", "authorize", "reject", "received", "close"} {
		for _, o := range []string{"ok:", "refused:"} {
			if cov.actions[o+c] == 0 {
				t.Fatalf("outcome %s%s never happened (%v)", o, c, cov.actions)
			}
		}
	}
}
