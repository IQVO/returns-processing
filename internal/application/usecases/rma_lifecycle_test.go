package usecases_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/claudioed/returns-processing/internal/application/ports"
	"github.com/claudioed/returns-processing/internal/application/usecases"
	"github.com/claudioed/returns-processing/internal/domain/returnauthorization"
	"github.com/claudioed/returns-processing/internal/domain/returnreceipt"
	"github.com/claudioed/returns-processing/internal/domain/shared"
)

// ADR 0014: the receipt carries the arrival and the RMA follows it.

func (f fixture) openUC() *usecases.OpenReturnReceipt {
	return &usecases.OpenReturnReceipt{
		Receipts: f.receipts, Events: f.events, IDs: f.ids, Clock: f.clock(), RMAs: f.rmas,
	}
}

func (f fixture) open(t *testing.T, lines ...usecases.ReceiptLine) *returnreceipt.Receipt {
	t.Helper()
	r, err := f.openUC().Execute(context.Background(), usecases.ReturnReceiptInput{SiteID: "SITE1", Lines: lines})
	if err != nil {
		t.Fatalf("open receipt: %v", err)
	}
	return r
}

func (f fixture) inspectWithRMAs(t *testing.T, receiptID string, lineNo int32) {
	t.Helper()
	uc := f.inspectUC()
	uc.RMAs = f.rmas
	if _, err := uc.Execute(context.Background(), usecases.Inspection{
		ReceiptID: receiptID, LineNo: lineNo, Grade: shared.GradeA, Quantity: 1, ReasonCodes: []string{"torn"},
	}); err != nil {
		t.Fatalf("inspect line %d: %v", lineNo, err)
	}
}

func (f fixture) rmaStatus(t *testing.T, id string) returnauthorization.Status {
	t.Helper()
	r, err := f.rmas.FindByID(context.Background(), id)
	if err != nil {
		t.Fatalf("find %s: %v", id, err)
	}
	return r.Status()
}

// rejectedRMA stores a REJECTED RMA.
func (f fixture) rejectedRMA(t *testing.T, id string) {
	t.Helper()
	r, err := returnauthorization.Request(returnauthorization.RequestInput{
		RMAID: id, OrderID: "ord-rej", LineNo: 1, SKU: "sku-1", Quantity: 1, SiteID: "SITE1", ReasonCode: "DAMAGED",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Reject(returnauthorization.RejectLineNotManifested, f.now); err != nil {
		t.Fatal(err)
	}
	if err := f.rmas.Save(context.Background(), r); err != nil {
		t.Fatal(err)
	}
}

func TestOpenReceipt_MovesAuthorizedRMAToReceived(t *testing.T) {
	f := newFixture(t)
	rma := f.authorize(t, "ord-1", 1, 2)
	f.open(t, f.matchedLine(1, 2, rma.ID()))

	got, _ := f.rmas.FindByID(context.Background(), rma.ID())
	if got.Status() != returnauthorization.StatusReceived || got.Version() != 2 {
		t.Fatalf("rma status=%s version=%d, want RECEIVED v2", got.Status(), got.Version())
	}
	want := []string{"ReturnAuthorized", "ReturnAuthorizationReceived"}
	if names := f.events.RMAEventNames(); !reflect.DeepEqual(names, want) {
		t.Fatalf("rma events = %v, want %v", names, want)
	}
	ev := f.events.RMA[1].(returnauthorization.ReturnAuthorizationReceived)
	if !ev.Received.Equal(f.now) || ev.RMAID() != rma.ID() {
		t.Fatalf("received fact = %+v", ev)
	}
}

func TestOpenReceipt_WithoutRMAsLeavesRMAAlone(t *testing.T) {
	f := newFixture(t)
	rma := f.authorize(t, "ord-1", 1, 2)
	f.openReceipt(t, f.matchedLine(1, 2, rma.ID())) // the legacy constructor: RMAs nil
	if got := f.rmaStatus(t, rma.ID()); got != returnauthorization.StatusAuthorized {
		t.Fatalf("status = %s, want AUTHORIZED", got)
	}
}

// A network advice's authorizationId has no local RMA (ADR 0012): the
// receipt still opens and nothing is published for an RMA.
func TestOpenReceipt_UnknownRMAIsSkipped(t *testing.T) {
	f := newFixture(t)
	r := f.open(t, f.matchedLine(1, 2, "auth-network-7"))
	if r.Version() != 1 {
		t.Fatalf("receipt version = %d", r.Version())
	}
	if names := f.events.RMAEventNames(); len(names) != 0 {
		t.Fatalf("rma events = %v, want none", names)
	}
}

func TestOpenReceipt_NonAuthorizedRMAIsLeftAlone(t *testing.T) {
	f := newFixture(t)
	f.rejectedRMA(t, "rma-rejected")
	received := f.authorize(t, "ord-2", 1, 1)
	f.open(t, f.matchedLine(1, 1, received.ID())) // -> RECEIVED
	f.declare(t)
	closed := f.authorize(t, "ord-3", 1, 1)
	cr := f.open(t, f.matchedLine(1, 1, closed.ID()))
	f.inspectWithRMAs(t, cr.ID(), 1) // -> CLOSED

	before := len(f.events.RMA)
	for _, id := range []string{"rma-rejected", received.ID(), closed.ID()} {
		want := f.rmaStatus(t, id)
		f.open(t, f.matchedLine(1, 1, id)) // still opens, still no error
		if got := f.rmaStatus(t, id); got != want {
			t.Errorf("%s: status %s -> %s, want unchanged", id, want, got)
		}
	}
	if len(f.events.RMA) != before {
		t.Fatalf("rma events grew from %d to %d", before, len(f.events.RMA))
	}
}

func TestOpenReceipt_TwoRMAsInOneParcel(t *testing.T) {
	f := newFixture(t)
	a := f.authorize(t, "ord-1", 1, 1)
	b := f.authorize(t, "ord-2", 1, 1)
	// b is named first and a twice: distinct ids, stable (sorted) order.
	f.open(t, f.matchedLine(1, 1, b.ID()), f.matchedLine(2, 1, a.ID()), f.matchedLine(3, 1, a.ID()),
		usecases.ReceiptLine{LineNo: 4, SKU: "sku-9", Quantity: 1})
	for _, id := range []string{a.ID(), b.ID()} {
		if got := f.rmaStatus(t, id); got != returnauthorization.StatusReceived {
			t.Errorf("%s status = %s, want RECEIVED", id, got)
		}
	}
	var order []string
	for _, e := range f.events.RMA[2:] {
		order = append(order, e.RMAID())
	}
	if want := []string{a.ID(), b.ID()}; !reflect.DeepEqual(order, want) {
		t.Fatalf("received facts for %v, want %v (one each, sorted)", order, want)
	}
}

func TestOpenReceipt_UnexpectedOnlyParcelTouchesNoRMA(t *testing.T) {
	f := newFixture(t)
	rma := f.authorize(t, "ord-1", 1, 1)
	f.open(t, usecases.ReceiptLine{LineNo: 1, SKU: "sku-9", Quantity: 1})
	if got := f.rmaStatus(t, rma.ID()); got != returnauthorization.StatusAuthorized {
		t.Fatalf("status = %s", got)
	}
}

// A second parcel for an already RECEIVED RMA is a no-op, not an error.
func TestOpenReceipt_SecondParcelIsNoOp(t *testing.T) {
	f := newFixture(t)
	rma := f.authorize(t, "ord-1", 1, 4)
	f.open(t, f.matchedLine(1, 2, rma.ID()))
	f.open(t, f.matchedLine(1, 2, rma.ID()))
	if n := len(f.events.RMAEventNames()); n != 2 {
		t.Fatalf("rma events = %d, want 2 (authorized, received)", n)
	}
	if got, _ := f.rmas.FindByID(context.Background(), rma.ID()); got.Version() != 2 {
		t.Fatalf("version = %d, want 2", got.Version())
	}
}

// failingRMAs refuses Save: the use case must surface it so the unit of work
// rolls the receipt back (ErrConcurrentModification -> 409, retry).
type failingRMAs struct{ ports.ReturnAuthorizationRepo }

func (failingRMAs) Save(context.Context, *returnauthorization.RMA) error {
	return ports.ErrConcurrentModification
}

func TestOpenReceipt_RMASaveFailureSurfaces(t *testing.T) {
	f := newFixture(t)
	rma := f.authorize(t, "ord-1", 1, 1)
	uc := f.openUC()
	uc.RMAs = failingRMAs{f.rmas}
	_, err := uc.Execute(context.Background(), usecases.ReturnReceiptInput{
		SiteID: "SITE1", Lines: []usecases.ReceiptLine{f.matchedLine(1, 1, rma.ID())},
	})
	if !errors.Is(err, ports.ErrConcurrentModification) {
		t.Fatalf("err = %v, want ErrConcurrentModification", err)
	}
}

func TestInspect_ClosesRMAOnLastMatchedLine(t *testing.T) {
	f := newFixture(t)
	f.declare(t)
	a := f.authorize(t, "ord-1", 1, 1)
	b := f.authorize(t, "ord-2", 1, 1)
	r := f.open(t, f.matchedLine(1, 1, a.ID()), f.matchedLine(2, 1, b.ID()),
		usecases.ReceiptLine{LineNo: 3, SKU: "sku-9", Quantity: 1}) // unexpected: never gates

	f.inspectWithRMAs(t, r.ID(), 1)
	if got := f.rmaStatus(t, a.ID()); got != returnauthorization.StatusReceived {
		t.Fatalf("after one of two matched lines: %s, want RECEIVED (partial inspection must not close)", got)
	}
	f.inspectWithRMAs(t, r.ID(), 2)
	for _, id := range []string{a.ID(), b.ID()} {
		if got := f.rmaStatus(t, id); got != returnauthorization.StatusClosed {
			t.Errorf("%s = %s, want CLOSED", id, got)
		}
	}
	closedFacts := 0
	for _, e := range f.events.RMA {
		if c, ok := e.(returnauthorization.ReturnAuthorizationClosed); ok {
			closedFacts++
			if !c.Closed.Equal(f.now) {
				t.Errorf("closed_at = %v", c.Closed)
			}
		}
	}
	if closedFacts != 2 {
		t.Fatalf("closed facts = %d, want 2", closedFacts)
	}
}

// A short return (inspected 1 of 4 authorized) still closes: quantities are
// not summed against the RMA (ADR 0014).
func TestInspect_ShortReturnStillCloses(t *testing.T) {
	f := newFixture(t)
	f.declare(t)
	rma := f.authorize(t, "ord-1", 1, 4)
	r := f.open(t, f.matchedLine(1, 1, rma.ID()))
	f.inspectWithRMAs(t, r.ID(), 1)
	if got := f.rmaStatus(t, rma.ID()); got != returnauthorization.StatusClosed {
		t.Fatalf("status = %s, want CLOSED", got)
	}
}

func TestInspect_NetworkAdviceIdHasNoRMA(t *testing.T) {
	f := newFixture(t)
	f.declare(t)
	r := f.open(t, f.matchedLine(1, 1, "auth-network-7"))
	f.inspectWithRMAs(t, r.ID(), 1) // must not fail on the missing RMA
	if names := f.events.RMAEventNames(); len(names) != 0 {
		t.Fatalf("rma events = %v", names)
	}
}

// Without RMAs wired, inspection leaves a RECEIVED RMA alone; and an RMA the
// receipt never moved (AUTHORIZED) is not closed by an inspection.
func TestInspect_LeavesNonReceivedRMAAlone(t *testing.T) {
	f := newFixture(t)
	f.declare(t)
	rma := f.authorize(t, "ord-1", 1, 1)
	r := f.openReceipt(t, f.matchedLine(1, 1, rma.ID())) // RMAs nil: stays AUTHORIZED
	f.inspectWithRMAs(t, r.ID(), 1)
	if got := f.rmaStatus(t, rma.ID()); got != returnauthorization.StatusAuthorized {
		t.Fatalf("status = %s, want AUTHORIZED", got)
	}
}

func TestInspect_ReplayedClosedRMAIsNoOp(t *testing.T) {
	f := newFixture(t)
	f.declare(t)
	rma := f.authorize(t, "ord-1", 1, 1)
	r1 := f.open(t, f.matchedLine(1, 1, rma.ID()))
	f.inspectWithRMAs(t, r1.ID(), 1) // CLOSED
	r2 := f.open(t, f.matchedLine(1, 1, rma.ID()))
	f.inspectWithRMAs(t, r2.ID(), 1) // a second parcel: the first completed receipt won
	if n := len(f.events.RMAEventNames()); n != 3 {
		t.Fatalf("rma events = %d, want 3 (authorized, received, closed)", n)
	}
}
