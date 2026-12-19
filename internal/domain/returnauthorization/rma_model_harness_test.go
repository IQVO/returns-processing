package returnauthorization

import (
	"errors"
	"reflect"
	"strconv"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/returns-processing/internal/domain/shared"
)

// mbT0 is the model clock origin; mbZone is a non-UTC zone the generators use for instants, so every UTC
// normalisation the aggregate documents is exercised.
var (
	mbT0   = time.Date(2026, 10, 21, 9, 30, 0, 0, time.UTC)
	mbZone = time.FixedZone("BRT", -3*60*60)
)

// The identity every generated RMA carries besides its drawn id, order, line and quantity.
const (
	mbSKU    = "SKU-1"
	mbSite   = "WH1"
	mbReason = "DAMAGED"
)

// rmaModel is the RMA as the documented state machine predicts it (REQUESTED -> AUTHORIZED | REJECTED;
// AUTHORIZED -> RECEIVED -> CLOSED; REJECTED and CLOSED terminal; version 1 when decided and +1 per later
// transition; every stamp in UTC), written from the command arguments only, never read back from the
// aggregate. events are the exact facts the aggregate must have pending.
type rmaModel struct {
	status   Status
	version  int64
	reject   RejectionCode
	window   time.Time
	decided  time.Time
	received time.Time
	closed   time.Time
	events   []Event
}

func (m *rmaModel) terminal() bool { return m.status == StatusRejected || m.status == StatusClosed }

// rmaView is every getter of an RMA, compared as one value.
type rmaView struct {
	ID, SKU, Site, Reason, Order string
	Line                         int32
	Qty                          int64
	Status                       Status
	Reject                       RejectionCode
	Window                       time.Time
	Version                      int64
	Open                         bool
}

func viewRMA(r *RMA) rmaView {
	return rmaView{
		ID: r.ID(), SKU: r.SKU(), Site: r.SiteID(), Reason: r.ReasonCode(), Order: r.Line().OrderID().String(),
		Line: r.Line().LineNo(), Qty: r.Quantity(), Status: r.Status(), Reject: r.RejectionCode(),
		Window: r.WindowEndsAt(), Version: r.Version(), Open: r.Open(),
	}
}

// rmaModelHarness drives one RMA at a time with every command (legal and illegal), a request command that
// starts a new RMA once the current one is terminal, and a reload command that round-trips the RMA through
// a re-zoned Snapshot/Restore the way the repository does.
type rmaModelHarness struct {
	cov   *modelCoverage
	r     *RMA
	m     rmaModel
	n     int
	id    string
	order string
	line  int32
	qty   int64
}

func newRMAModelHarness(rt *rapid.T, cov *modelCoverage) *rmaModelHarness {
	h := &rmaModelHarness{cov: cov}
	in := h.validRequest(rt)
	r, err := Request(in)
	if err != nil {
		rt.Fatalf("Request(%+v): %v", in, err)
	}
	h.adopt(r, in)
	return h
}

// validRequest draws a well-formed request for a fresh id; boundary quantities 1 and the cap edges are
// drawn explicitly by the authorize generator.
func (h *rmaModelHarness) validRequest(rt *rapid.T) RequestInput {
	h.n++
	return RequestInput{
		RMAID:      "rma-" + strconv.Itoa(h.n),
		OrderID:    rapid.SampledFrom([]string{"ord-1", "ord-line-2", "o"}).Draw(rt, "order"),
		LineNo:     rapid.SampledFrom([]int32{1, 2, 9, 2147483647}).Draw(rt, "line"),
		SKU:        mbSKU,
		Quantity:   rapid.SampledFrom([]int64{1, 2, 5, 20}).Draw(rt, "qty"),
		SiteID:     mbSite,
		ReasonCode: mbReason,
	}
}

func (h *rmaModelHarness) adopt(r *RMA, in RequestInput) {
	h.r, h.id, h.order, h.line, h.qty = r, in.RMAID, in.OrderID, in.LineNo, in.Quantity
	h.m = rmaModel{status: StatusRequested}
}

func (h *rmaModelHarness) ref(rt *rapid.T) shared.OrderLineRef {
	o, err := shared.NewOrderID(h.order)
	if err != nil {
		rt.Fatalf("order id %q: %v", h.order, err)
	}
	ref, err := shared.NewOrderLineRef(o, h.line)
	if err != nil {
		rt.Fatalf("line ref: %v", err)
	}
	return ref
}

// workUnit is the documented formula {order}-line-{n}, spelled out here instead of calling WorkUnit.
func (h *rmaModelHarness) workUnit() string {
	return h.order + "-line-" + strconv.FormatInt(int64(h.line), 10)
}

// at draws a transition instant: the zero time (refused) one time in eight, otherwise an instant after
// mbT0 in UTC or in mbZone.
func (h *rmaModelHarness) at(rt *rapid.T, label string) time.Time {
	if rapid.IntRange(0, 7).Draw(rt, label+"Zero") == 0 {
		return time.Time{}
	}
	t := mbT0.Add(time.Duration(rapid.IntRange(0, 600).Draw(rt, label+"Min")) * time.Minute)
	if rapid.Bool().Draw(rt, label+"Zoned") {
		return t.In(mbZone)
	}
	return t
}

// expect runs cmd and compares it with the model: a predicted refusal must carry its sentinel and change
// nothing (state and pending events); a predicted success applies the model update.
func (h *rmaModelHarness) expect(rt *rapid.T, name string, want error, cmd func() error, apply func()) {
	before, evBefore := h.r.Snapshot(), h.r.DomainEvents()
	err := cmd()
	switch {
	case want != nil && !errors.Is(err, want):
		rt.Fatalf("%s in %s: err %v, want %v", name, h.m.status, err, want)
	case want != nil:
		if !reflect.DeepEqual(before, h.r.Snapshot()) || !reflect.DeepEqual(evBefore, h.r.DomainEvents()) {
			rt.Fatalf("%s refused (%v) but changed the RMA", name, err)
		}
		h.cov.ran("refused:" + name)
	case err != nil:
		rt.Fatalf("%s in %s: unexpected error %v", name, h.m.status, err)
	default:
		apply()
		h.cov.ran("ok:" + name)
	}
}
