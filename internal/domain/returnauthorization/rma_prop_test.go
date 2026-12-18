package returnauthorization

import (
	"errors"
	"reflect"
	"strconv"
	"testing"
	"time"

	"pgregory.net/rapid"
)

var propT0 = time.Date(2026, 10, 21, 9, 30, 0, 0, time.UTC)

// propModel is the reference lifecycle of one RMA, written from the documented state machine (REQUESTED ->
// AUTHORIZED | REJECTED; AUTHORIZED -> RECEIVED -> CLOSED; REJECTED and CLOSED terminal), not from the code:
// the status, the version (1 once decided, +1 per later transition) and the names of the events raised so far.
type propModel struct {
	status  Status
	version int64
	events  []string
	reject  RejectionCode
}

func (m *propModel) terminal() bool { return m.status == StatusRejected || m.status == StatusClosed }

// rmaHarness fires random commands, with plausible and implausible facts, at one RMA and compares every
// outcome (error class, state, version, events) with the model.
type rmaHarness struct {
	r     *RMA
	m     propModel
	qty   int64
	order string
	line  int32
}

func newRMAHarness(rt *rapid.T) *rmaHarness {
	h := &rmaHarness{
		qty:   rapid.Int64Range(1, 20).Draw(rt, "qty"),
		order: rapid.StringMatching(`ord-[a-z0-9]{1,6}`).Draw(rt, "order"),
		line:  rapid.Int32Range(1, 9).Draw(rt, "line"),
		m:     propModel{status: StatusRequested},
	}
	r, err := Request(RequestInput{RMAID: "rma-1", OrderID: h.order, LineNo: h.line, SKU: "SKU-1", Quantity: h.qty, SiteID: "WH1", ReasonCode: "DAMAGED"})
	if err != nil {
		rt.Fatalf("Request: %v", err)
	}
	h.r = r
	return h
}

func (h *rmaHarness) at(rt *rapid.T) time.Time {
	if rapid.IntRange(0, 5).Draw(rt, "zeroAt") == 0 {
		return time.Time{}
	}
	return propT0.Add(time.Duration(rapid.IntRange(0, 40).Draw(rt, "min")) * time.Minute)
}

// step runs one command and checks the outcome against the model: a refused command changes nothing and
// carries the model's error; an accepted one moves the model the documented way.
func (h *rmaHarness) step(rt *rapid.T, name string, want error, cmd func() error, apply func()) {
	before, evBefore := h.r.Snapshot(), len(h.r.DomainEvents())
	err := cmd()
	if want != nil {
		if !errors.Is(err, want) {
			rt.Fatalf("%s in %s: err %v, want %v", name, h.m.status, err, want)
		}
		if after := h.r.Snapshot(); !reflect.DeepEqual(before, after) || len(h.r.DomainEvents()) != evBefore {
			rt.Fatalf("%s refused (%v) but changed the RMA", name, err)
		}
		return
	}
	if err != nil {
		rt.Fatalf("%s in %s: unexpected error %v", name, h.m.status, err)
	}
	apply()
	h.m.version = h.r.Version()
}

func (h *rmaHarness) authorize(rt *rapid.T) {
	f := Facts{PolicyMaxUnits: rapid.SampledFrom([]int64{0, h.qty - 1, h.qty, h.qty + 5}).Draw(rt, "max"), Now: h.at(rt)}
	switch rapid.IntRange(0, 3).Draw(rt, "wu") {
	case 0, 1:
		f.ManifestedWorkUnit = h.r.Line().WorkUnit()
	case 2:
		f.ManifestedWorkUnit = h.order + "-line-" + "99"
	}
	switch rapid.IntRange(0, 3).Draw(rt, "win") {
	case 0:
	case 1:
		f.WindowEndsAt = propT0.Add(-time.Hour)
	default:
		f.WindowEndsAt = propT0.AddDate(0, 0, 30)
	}
	if rapid.IntRange(0, 5).Draw(rt, "sib") == 0 {
		f.ExistingOpenRMAID = "rma-other"
	}
	h.step(rt, "Authorize", h.wantAuthorize(f), func() error { return h.r.Authorize(f) }, func() {
		h.m.status, h.m.version = StatusAuthorized, 1
		h.m.events = append(h.m.events, "ReturnAuthorized")
		if !h.r.WindowEndsAt().Equal(f.WindowEndsAt) {
			rt.Fatalf("window end %v, want %v", h.r.WindowEndsAt(), f.WindowEndsAt)
		}
	})
}

// wantAuthorize is the documented check order: decided -> open sibling -> not manifested -> no window -> no
// timestamp -> expired -> bad cap -> quantity over the cap.
func (h *rmaHarness) wantAuthorize(f Facts) error {
	switch {
	case h.m.terminal():
		return ErrTerminal
	case h.m.status != StatusRequested:
		return ErrAlreadyDecided
	case f.ExistingOpenRMAID != "":
		return ErrOpenRMAExists
	case f.ManifestedWorkUnit != h.order+"-line-"+itoa(h.line):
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

func itoa(n int32) string { return strconv.Itoa(int(n)) }

func (h *rmaHarness) rejectCmd(rt *rapid.T) {
	code := rapid.SampledFrom([]RejectionCode{RejectLineNotManifested, RejectReturnWindowExpired, RejectOpenRMAExists, RejectQuantityExceedsMax, "", "BOGUS"}).Draw(rt, "code")
	at := h.at(rt)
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
	h.step(rt, "Reject", want, func() error { return h.r.Reject(code, at) }, func() {
		h.m.status, h.m.version, h.m.reject = StatusRejected, 1, code
		h.m.events = append(h.m.events, "ReturnAuthorizationRejected")
	})
}

func (h *rmaHarness) markReceived(rt *rapid.T) {
	at := h.at(rt)
	var want error
	switch {
	case h.m.terminal():
		want = ErrTerminal
	case h.m.status != StatusAuthorized:
		want = ErrNotAuthorized
	case at.IsZero():
		want = ErrNoTimestamp
	}
	h.step(rt, "MarkReceived", want, func() error { return h.r.MarkReceived(at) }, func() {
		h.m.status = StatusReceived
		h.m.events = append(h.m.events, "ReturnAuthorizationReceived")
	})
}

func (h *rmaHarness) closeCmd(rt *rapid.T) {
	at := h.at(rt)
	var want error
	switch {
	case h.m.terminal():
		want = ErrTerminal
	case h.m.status != StatusReceived:
		want = ErrNotReceived
	case at.IsZero():
		want = ErrNoTimestamp
	}
	h.step(rt, "Close", want, func() error { return h.r.Close(at) }, func() {
		h.m.status = StatusClosed
		h.m.events = append(h.m.events, "ReturnAuthorizationClosed")
	})
}

// check holds after every step: the aggregate agrees with the model, the events are the model's, each event
// carries the version it produced, Open follows the status, and the snapshot restores to an identical RMA.
func (h *rmaHarness) check(rt *rapid.T) {
	if h.r.Status() != h.m.status || h.r.Version() != h.m.version || h.r.RejectionCode() != h.m.reject {
		rt.Fatalf("RMA is %s v%d %q, model says %s v%d %q", h.r.Status(), h.r.Version(), h.r.RejectionCode(), h.m.status, h.m.version, h.m.reject)
	}
	if h.r.Open() != (h.m.status == StatusRequested || h.m.status == StatusAuthorized || h.m.status == StatusReceived) {
		rt.Fatalf("Open() = %t in %s", h.r.Open(), h.m.status)
	}
	h.checkEvents(rt)
	snap := h.r.Snapshot()
	back, err := Restore(snap)
	if err != nil {
		rt.Fatalf("Restore(Snapshot()) of a live RMA: %v", err)
	}
	if !reflect.DeepEqual(back.Snapshot(), snap) || len(back.DomainEvents()) != 0 {
		rt.Fatalf("snapshot round trip changed the RMA: %+v -> %+v", snap, back.Snapshot())
	}
}

// checkEvents: the events raised are exactly the model's, in order, each about this RMA with a non-decreasing
// version, the last one carrying the aggregate's version.
func (h *rmaHarness) checkEvents(rt *rapid.T) {
	events := h.r.DomainEvents()
	if len(events) != len(h.m.events) {
		rt.Fatalf("%d events, model says %d (%v)", len(events), len(h.m.events), h.m.events)
	}
	var last int64
	for i, e := range events {
		if e.EventName() != h.m.events[i] || e.RMAID() != "rma-1" || e.RMAVersion() < last {
			rt.Fatalf("event %d is %s v%d, model says %s", i, e.EventName(), e.RMAVersion(), h.m.events[i])
		}
		last = e.RMAVersion()
	}
	if len(events) > 0 && last != h.r.Version() {
		rt.Fatalf("last event v%d, aggregate v%d", last, h.r.Version())
	}
}

// TestRMALifecycleModelProp: random commands, with facts that pass and fail every invariant, keep the RMA equal to
// the reference state machine: right error on refusal and nothing changed, right state, version and events on
// success, REJECTED and CLOSED never leave, and the snapshot always restores.
func TestRMALifecycleModelProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		h := newRMAHarness(rt)
		rt.Repeat(map[string]func(*rapid.T){
			"authorize": h.authorize, "reject": h.rejectCmd, "received": h.markReceived, "close": h.closeCmd, "": h.check,
		})
	})
}

// TestRestoreRejectsInconsistentSnapshotsProp: Restore refuses a snapshot whose rejection code does not match its
// status, whose version does not match decided-ness, or whose status is unknown; whatever it accepts snapshots back
// to itself.
func TestRestoreRejectsInconsistentSnapshotsProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		s := Snapshot{
			ID: "rma-1", OrderID: "ord-1", LineNo: 1, SKU: "S", Quantity: 1, SiteID: "WH", ReasonCode: "X",
			Status:        rapid.SampledFrom([]Status{StatusRequested, StatusAuthorized, StatusRejected, StatusReceived, StatusClosed, "", "WEIRD"}).Draw(rt, "status"),
			RejectionCode: rapid.SampledFrom([]RejectionCode{"", RejectOpenRMAExists, "BOGUS"}).Draw(rt, "code"),
			Version:       rapid.Int64Range(-1, 4).Draw(rt, "version"),
		}
		r, err := Restore(s)
		consistent := s.Status.Valid() &&
			(s.Status == StatusRejected) == (s.RejectionCode != "") &&
			(s.RejectionCode == "" || s.RejectionCode.Valid()) &&
			(s.Status == StatusRequested) == (s.Version == 0) && s.Version >= 0
		if consistent != (err == nil) {
			rt.Fatalf("Restore(%+v): err %v, consistent=%t", s, err, consistent)
		}
		if err == nil && r.Snapshot().Status != s.Status {
			rt.Fatalf("restored status %s, want %s", r.Snapshot().Status, s.Status)
		}
	})
}

// TestRejectionCodeForMapsEveryRejectionProp: the code published for an Authorize error is the one of its sentinel,
// whatever wrapping; a non-rejection maps to "".
func TestRejectionCodeForMapsEveryRejectionProp(t *testing.T) {
	pairs := map[error]RejectionCode{
		ErrLineNotManifested: RejectLineNotManifested, ErrWindowExpired: RejectReturnWindowExpired,
		ErrOpenRMAExists: RejectOpenRMAExists, ErrQuantityExceedsPolicy: RejectQuantityExceedsMax,
		ErrNoTimestamp: "", ErrTerminal: "", ErrInvalidMaxUnits: "",
	}
	rapid.Check(t, func(rt *rapid.T) {
		err := rapid.SampledFrom([]error{ErrLineNotManifested, ErrWindowExpired, ErrOpenRMAExists, ErrQuantityExceedsPolicy, ErrNoTimestamp, ErrTerminal, ErrInvalidMaxUnits}).Draw(rt, "err")
		wrapped := err
		for range rapid.IntRange(0, 3).Draw(rt, "wraps") {
			wrapped = errors.Join(errors.New("ctx"), wrapped)
		}
		if got := RejectionCodeFor(wrapped); got != pairs[err] {
			rt.Fatalf("RejectionCodeFor(%v) = %q, want %q", wrapped, got, pairs[err])
		}
	})
}
