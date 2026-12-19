package returnreceipt

import (
	"reflect"
	"strconv"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/returns-processing/internal/domain/shared"
)

// open: the factory with at most one fault. A refused open builds nothing; an accepted one must be exactly
// the model's receipt (version 1, ReturnReceiptOpened with every line, one UnexpectedReturnReceived per
// unexpected line) and is independent of the caller's line slice. It replaces the receipt under test once
// that one is fully graded, or one time in three.
func (h *receiptModelHarness) open(rt *rapid.T) {
	h.n++
	in := OpenInput{ReceiptID: "rcpt-" + strconv.Itoa(h.n), SiteID: rcSite, At: rcT0.Add(time.Duration(rapid.IntRange(0, 90).Draw(rt, "openMin")) * time.Minute)}
	if rapid.Bool().Draw(rt, "openZoned") {
		in.At = in.At.In(rcZone)
	}
	if rapid.Bool().Draw(rt, "openRMA") {
		in.RMAID = "rma-1"
	}
	specs := rcValidSpecs(rt)
	want := rcOpenFault(rt, &in, &specs)
	r, err := rcBuildAndOpen(&in, specs)
	h.expect(rt, "open", want, err, h.r.Snapshot(), h.r.DomainEvents(), func() {
		next := rcModelOf(h.cov, r, in, specs)
		if len(in.Lines) > 0 {
			in.Lines[0] = Line{} // the caller's slice is the caller's
		}
		next.check(rt)
		if h.fully() || rapid.IntRange(0, 2).Draw(rt, "adopt") == 0 {
			n := h.n
			*h = *next
			h.n = n
		}
	})
	if want != nil && r != nil {
		rt.Fatalf("refused Open returned a receipt")
	}
}

// rcBuildAndOpen builds the lines into in.Lines (so the caller keeps the slice it handed over) and opens.
func rcBuildAndOpen(in *OpenInput, specs []rcSpec) (*Receipt, error) {
	for _, s := range specs {
		l, err := s.build()
		if err != nil {
			return nil, err
		}
		in.Lines = append(in.Lines, l)
	}
	return Open(*in)
}

// rcOpenFault breaks at most one part of the open and returns the documented refusal (constructor faults
// first, then Open's order: id, site, instant, no lines, line kinds and numbers, receipt rma).
func rcOpenFault(rt *rapid.T, in *OpenInput, specs *[]rcSpec) error {
	s := *specs
	switch rapid.IntRange(0, 21).Draw(rt, "openFault") {
	case 0:
		in.ReceiptID = " "
		return shared.ErrBlankID
	case 1:
		in.SiteID = "W\x00"
		return shared.ErrNULInID
	case 2:
		in.At = time.Time{}
		return ErrNoTimestamp
	case 3:
		*specs = nil
		return ErrNoLines
	case 4:
		s = append(s, rcSpec{zero: true})
		*specs = s
		return ErrLineKindMissing
	case 5:
		dup := s[0]
		dup.sku = "SKU-dup"
		s = append(s, dup)
		*specs = s
		return ErrDuplicateLineNo
	case 6:
		in.RMAID = "\t"
		return ErrInvalidReceiptRMA
	case 7:
		s[0].sku = ""
		return shared.ErrBlankID
	case 8:
		s[0].qty = rapid.SampledFrom([]int64{0, -1}).Draw(rt, "badQty")
		return shared.ErrQuantityBelowOne
	case 9:
		s[0].no = rapid.SampledFrom([]int32{0, -1}).Draw(rt, "badNo")
		return shared.ErrLineNoBelowOne
	case 10:
		s[0].rma = "rma\x00"
		return shared.ErrNULInID
	}
	return nil
}

// rcModelOf is the model of a freshly opened receipt, built from the inputs (never read from r).
func rcModelOf(cov *modelCoverage, r *Receipt, in OpenInput, specs []rcSpec) *receiptModelHarness {
	h := &receiptModelHarness{cov: cov, r: r, id: in.ReceiptID, rma: in.RMAID, opened: in.At.UTC(), version: 1}
	opened := ReturnReceiptOpened{Header: Header{Receipt: in.ReceiptID, Version: 1, At: in.At}, RMAID: in.RMAID, SiteID: rcSite, Opened: in.At.UTC()}
	var unexpected []Event
	for _, s := range specs {
		l := s.model()
		h.lines = append(h.lines, l)
		opened.Lines = append(opened.Lines, OpenedLine{LineNo: l.no, SKU: l.sku, Quantity: l.qty, RMAID: l.rma})
		if l.kind == KindUnexpected {
			unexpected = append(unexpected, UnexpectedReturnReceived{Header: opened.Header, LineNo: l.no, SKU: l.sku, Quantity: l.qty, SiteID: rcSite, Received: in.At.UTC()})
		}
	}
	h.events = append([]Event{opened}, unexpected...)
	return h
}

// inspect grades a line with arguments that are legal or break exactly the documented rules: the instant,
// the grade, the quantity floor, an unknown line, a second grading, more than arrived.
func (h *receiptModelHarness) inspect(rt *rapid.T) {
	no := rapid.SampledFrom([]int32{0, 99}).Draw(rt, "unknownLine")
	if rapid.IntRange(0, 4).Draw(rt, "known") != 0 {
		no = h.lines[rapid.IntRange(0, len(h.lines)-1).Draw(rt, "lineIdx")].no
	}
	grade := rapid.SampledFrom([]shared.Grade{shared.GradeA, shared.GradeB, shared.GradeC, shared.GradeScrap, shared.GradeA, "", "a"}).Draw(rt, "grade")
	received := int64(5)
	if i, ok := h.line(no); ok {
		received = h.lines[i].qty
	}
	qty := rapid.SampledFrom([]int64{received, received, 1, received - 1, received + 1, 0, -1}).Draw(rt, "qty")
	reasons := rapid.SampledFrom([][]string{nil, {}, {"SCUFFED"}, {"TORN", "WET"}}).Draw(rt, "reasons")
	reasons = rcClone(reasons)
	at := rcAt(rt, "inspectAt")
	want := h.wantInspect(no, grade, qty, at)
	before, evBefore := h.r.Snapshot(), h.r.DomainEvents()
	err := h.r.Inspect(no, grade, qty, reasons, at)
	h.expect(rt, "inspect", want, err, before, evBefore, func() {
		i, _ := h.line(no)
		l := &h.lines[i]
		l.inspected, l.grade, l.iqty, l.reasons, l.at = true, grade, qty, rcClone(reasons), at.UTC()
		h.version++
		h.events = append(h.events, ReturnLineInspected{Header: Header{Receipt: h.id, Version: h.version, At: at},
			LineNo: no, SKU: l.sku, Quantity: qty, Grade: string(grade), ReasonCodes: rcClone(reasons), Inspected: at.UTC()})
		if len(reasons) > 0 {
			reasons[0] = "MUTATED-BY-CALLER"
		}
	})
}

// wantInspect is the documented check order: instant, grade, quantity floor, line exists, once only, not
// above what arrived.
func (h *receiptModelHarness) wantInspect(no int32, grade shared.Grade, qty int64, at time.Time) error {
	i, known := h.line(no)
	switch {
	case at.IsZero():
		return ErrNoTimestamp
	case grade != shared.GradeA && grade != shared.GradeB && grade != shared.GradeC && grade != shared.GradeScrap:
		return ErrInvalidGrade
	case qty < 1:
		return shared.ErrQuantityBelowOne
	case !known:
		return ErrLineNotFound
	case h.lines[i].inspected:
		return ErrLineAlreadyInspected
	case qty > h.lines[i].qty:
		return ErrInspectedExceedsReceived
	}
	return nil
}

// reload: the repository round trip. The snapshot is re-zoned (a database hands instants back in its own
// zone) before Restore; the restored receipt is the same receipt in UTC with no pending events, and it does
// not share the snapshot's slices.
func (h *receiptModelHarness) reload(rt *rapid.T) {
	h.r = h.restoreRezoned(rt)
	h.events = nil
	h.cov.ran("ok:reload")
}

func (h *receiptModelHarness) restoreRezoned(rt *rapid.T) *Receipt {
	snap := h.r.Snapshot()
	zoned := h.r.Snapshot()
	zoned.OpenedAt = zoned.OpenedAt.In(rcZone)
	for i := range zoned.Lines {
		if !zoned.Lines[i].InspectedAt.IsZero() {
			zoned.Lines[i].InspectedAt = zoned.Lines[i].InspectedAt.In(rcZone)
		}
	}
	back, err := Restore(zoned)
	if err != nil {
		rt.Fatalf("Restore(Snapshot()) of a live receipt: %v", err)
	}
	for i := range zoned.Lines {
		if len(zoned.Lines[i].ReasonCodes) > 0 {
			zoned.Lines[i].ReasonCodes[0] = "MUTATED-IN-SNAPSHOT"
		}
	}
	if got := back.Snapshot(); !reflect.DeepEqual(got, snap) || len(back.DomainEvents()) != 0 {
		rt.Fatalf("snapshot round trip changed the receipt:\n%+v\n->\n%+v", snap, got)
	}
	return back
}

// check: the root getters, every line (by Lines and by Line), the inspection stamps, the version, the
// pending events and a re-zoned Restore(Snapshot()) all equal the model; mutating a Snapshot's slices never
// reaches the receipt.
func (h *receiptModelHarness) check(rt *rapid.T) {
	if h.r.ID() != h.id || h.r.RMAID() != h.rma || h.r.SiteID() != rcSite || h.r.OpenedAt() != h.opened || h.r.Version() != h.version {
		rt.Fatalf("receipt %s/%s/%s/%v v%d, model %s/%s/%s/%v v%d", h.r.ID(), h.r.RMAID(), h.r.SiteID(), h.r.OpenedAt(), h.r.Version(), h.id, h.rma, rcSite, h.opened, h.version)
	}
	h.checkLines(rt)
	if evs := h.r.DomainEvents(); !reflect.DeepEqual(evs, h.events) {
		rt.Fatalf("events\n%+v\nmodel says\n%+v", evs, h.events)
	}
	h.restoreRezoned(rt)
	leak := h.r.Snapshot()
	for i := range leak.Lines {
		if len(leak.Lines[i].ReasonCodes) > 0 {
			leak.Lines[i].ReasonCodes[0] = "MUTATED-IN-SNAPSHOT"
		}
	}
	h.checkLines(rt)
}

func (h *receiptModelHarness) checkLines(rt *rapid.T) {
	got := h.r.Lines()
	if len(got) != len(h.lines) {
		rt.Fatalf("%d lines, model %d", len(got), len(h.lines))
	}
	snap := h.r.Snapshot()
	for i, want := range h.lines {
		one, err := h.r.Line(want.no)
		if err != nil || !reflect.DeepEqual(viewLine(got[i]), want.view()) || !reflect.DeepEqual(viewLine(one), want.view()) {
			rt.Fatalf("line %d is %+v (Line: %+v, %v), model %+v", want.no, viewLine(got[i]), viewLine(one), err, want.view())
		}
		if snap.Lines[i].InspectedAt != want.at {
			rt.Fatalf("line %d inspected at %v, model %v", want.no, snap.Lines[i].InspectedAt, want.at)
		}
	}
}

func runReceiptModel(t *testing.T, cov *modelCoverage) {
	rapid.Check(t, func(rt *rapid.T) {
		in := OpenInput{ReceiptID: "rcpt-0", SiteID: rcSite, At: rcT0}
		specs := rcValidSpecs(rt)
		r, err := rcBuildAndOpen(&in, specs)
		if err != nil {
			rt.Fatalf("open: %v", err)
		}
		h := rcModelOf(cov, r, in, specs)
		cov.repeat(rt, map[string]func(*rapid.T){"open": h.open, "inspect": h.inspect, "reload": h.reload}, h.check, h.states)
	})
}

// TestReceiptModelProp: opening receipts with good and broken inputs, grading their lines with legal and
// illegal arguments, and reloading them, keeps every receipt equal to the model: each line graded at most
// once and never above what arrived, the version 1 + gradings, the exact events, the right sentinel and
// nothing changed on a refusal, no slice shared with a caller, and a re-zoned Restore(Snapshot()) is the
// same receipt in UTC.
func TestReceiptModelProp(t *testing.T) { runReceiptModel(t, nil) }

// TestReceiptModelPropCoverage: the generators reach a partly and a fully graded receipt and every accepted
// and refused outcome of both commands (stable at rapid's default 100 checks, which gremlins uses).
func TestReceiptModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	runReceiptModel(t, cov)
	t.Logf("outcomes %v states %v", cov.actions, cov.states)
	cov.require(t, "OPENED", "PARTLY_INSPECTED", "FULLY_INSPECTED")
	for _, o := range []string{"ok:open", "ok:inspect"} {
		if cov.actions[o] == 0 {
			t.Fatalf("outcome %s never happened (%v)", o, cov.actions)
		}
	}
	for _, e := range []error{ErrNoTimestamp, ErrInvalidGrade, shared.ErrQuantityBelowOne, ErrLineNotFound, ErrLineAlreadyInspected, ErrInspectedExceedsReceived} {
		if cov.actions["refused:inspect:"+e.Error()] == 0 {
			t.Fatalf("refusal %v never happened (%v)", e, cov.actions)
		}
	}
	for _, e := range []error{shared.ErrBlankID, shared.ErrNULInID, ErrNoTimestamp, ErrNoLines, ErrLineKindMissing, ErrDuplicateLineNo, ErrInvalidReceiptRMA, shared.ErrQuantityBelowOne, shared.ErrLineNoBelowOne} {
		if cov.actions["refused:open:"+e.Error()] == 0 {
			t.Fatalf("refusal %v never happened (%v)", e, cov.actions)
		}
	}
}
