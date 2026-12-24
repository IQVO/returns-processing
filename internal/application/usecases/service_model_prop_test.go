package usecases_test

import (
	"context"
	"testing"

	"pgregory.net/rapid"

	"github.com/claudioed/returns-processing/internal/application/ports"
	"github.com/claudioed/returns-processing/internal/application/usecases"
	"github.com/claudioed/returns-processing/internal/domain/disposition"
	"github.com/claudioed/returns-processing/internal/domain/returnauthorization"
	"github.com/claudioed/returns-processing/internal/domain/returnreceipt"
	"github.com/claudioed/returns-processing/internal/domain/shared"
)

// svcHarness drives the four write use cases (AuthorizeReturn, OpenReturnReceipt, InspectReturnLine,
// OverrideDisposition) over the memory doubles and compares every answer, the repositories and the
// CloudEvents on the wire with svcModel.
type svcHarness struct {
	cov *modelCoverage
	w   *svcWorld
	m   *svcModel
}

func (h *svcHarness) outcome(name string, err error) {
	if err != nil {
		h.cov.ran("refused:" + name)
		h.cov.ran("refused:" + name + ":" + err.Error())
		return
	}
	h.cov.ran("ok:" + name)
}

// execAuthorize asks for a return of svcLines[li] and checks it against the documented refusal order:
// not allocated -> quantity floor -> an open RMA on the line -> not manifested -> over the policy cap.
func (h *svcHarness) execAuthorize(rt *rapid.T, li int, qty int64) {
	l := svcLines[li]
	var want error
	switch {
	case l.sku == "":
		want = usecases.ErrOrderLineNotAllocated
	case qty < 1:
		want = shared.ErrQuantityBelowOne
	case h.m.openRMAOn(li):
		want = returnauthorization.ErrOpenRMAExists
	case !l.manifested:
		want = returnauthorization.ErrLineNotManifested
	case qty > 5:
		want = returnauthorization.ErrQuantityExceedsPolicy
	}
	rma, err := h.w.authorize.Execute(context.Background(), usecases.ReturnRequest{OrderID: l.order, LineNo: l.line, Quantity: qty, SiteID: "SITE1", ReasonCode: "DAMAGED"})
	svcExpectErr(rt, "authorize", err, want)
	h.outcome("authorize", want)
	if want != nil {
		return
	}
	h.m.fresh(rt, rma.ID())
	if rma.Status() != returnauthorization.StatusAuthorized || rma.Version() != 1 {
		rt.Fatalf("authorized rma %s v%d", rma.Status(), rma.Version())
	}
	h.m.rmas = append(h.m.rmas, &svcRMA{id: rma.ID(), line: li, qty: qty, status: returnauthorization.StatusAuthorized})
	h.m.events = append(h.m.events, wireEvent{Type: svcType("returnauthorization", "ReturnAuthorized"), Subject: rma.ID()})
}

// execOpen opens a receipt with the given lines (receipt-level rma = the first matched line's) and
// checks the refusal (want), or the receipt, the RMA moves of ADR 0014 and the events.
func (h *svcHarness) execOpen(rt *rapid.T, lines []svcRLine, want error) {
	in := usecases.ReturnReceiptInput{SiteID: "SITE1"}
	for _, l := range lines {
		in.Lines = append(in.Lines, usecases.ReceiptLine{LineNo: l.no, SKU: l.sku, Quantity: l.qty, RMAID: l.rma})
		if in.RMAID == "" {
			in.RMAID = l.rma
		}
	}
	r, err := h.w.open.Execute(context.Background(), in)
	svcExpectErr(rt, "open", err, want)
	h.outcome("open", want)
	if want != nil {
		return
	}
	h.m.fresh(rt, r.ID())
	h.m.receipts = append(h.m.receipts, &svcReceipt{id: r.ID(), lines: lines})
	h.m.events = append(h.m.events, wireEvent{Type: svcType("returnreceipt", "ReturnReceiptOpened"), Subject: r.ID()})
	for _, l := range lines {
		if l.rma == "" {
			h.m.events = append(h.m.events, wireEvent{Type: svcType("returnreceipt", "UnexpectedReturnReceived"), Subject: r.ID()})
		}
	}
	h.m.advanceRMAs(lines, returnauthorization.StatusAuthorized, returnauthorization.StatusReceived, "ReturnAuthorizationReceived")
}

// execInspect grades line no of receipt ri (-1 = a receipt that does not exist) and checks the refusal
// order (unknown receipt, instant, grade, quantity floor, unknown line, second grading, over received),
// or the decision, its events and the ADR 0014 close once every matched line is graded.
func (h *svcHarness) execInspect(rt *rapid.T, ri int, no int32, grade shared.Grade, qty int64) {
	id := "rcpt-none"
	var rc *svcReceipt
	if ri >= 0 {
		rc = h.m.receipts[ri]
		id = rc.id
	}
	li, want := svcWantInspect(rc, no, grade, qty)
	d, err := h.w.inspect.Execute(context.Background(), usecases.Inspection{ReceiptID: id, LineNo: no, Grade: grade, Quantity: qty, ReasonCodes: []string{"SCUFFED"}})
	svcExpectErr(rt, "inspect", err, want)
	h.outcome("inspect", want)
	if want != nil {
		return
	}
	h.m.fresh(rt, d.ID())
	line := &rc.lines[li]
	line.inspected = true
	out := svcAnswers[line.sku][grade]
	h.m.disps = append(h.m.disps, &svcDisp{id: d.ID(), receipt: rc.id, line: no, outcome: out, staged: out == disposition.OutcomeRestock})
	h.m.events = append(h.m.events,
		wireEvent{Type: svcType("returnreceipt", "ReturnLineInspected"), Subject: rc.id},
		wireEvent{Type: svcType("disposition", "DispositionDecided"), Subject: d.ID()})
	if out == disposition.OutcomeRestock {
		h.m.events = append(h.m.events, wireEvent{Type: svcType("disposition", "ReturnLineStaged"), Subject: d.ID()})
	}
	for _, l := range rc.lines {
		if l.rma != "" && !l.inspected {
			return
		}
	}
	h.m.advanceRMAs(rc.lines, returnauthorization.StatusReceived, returnauthorization.StatusClosed, "ReturnAuthorizationClosed")
}

func svcWantInspect(rc *svcReceipt, no int32, grade shared.Grade, qty int64) (int, error) {
	if rc == nil {
		return -1, ports.ErrNotFound
	}
	li := -1
	for i, l := range rc.lines {
		if l.no == no {
			li = i
		}
	}
	switch {
	case grade != shared.GradeA && grade != shared.GradeB && grade != shared.GradeC && grade != shared.GradeScrap:
		return li, returnreceipt.ErrInvalidGrade
	case qty < 1:
		return li, shared.ErrQuantityBelowOne
	case li < 0:
		return li, returnreceipt.ErrLineNotFound
	case rc.lines[li].inspected:
		return li, returnreceipt.ErrLineAlreadyInspected
	case qty > rc.lines[li].qty:
		return li, returnreceipt.ErrInspectedExceedsReceived
	}
	return li, nil
}

// execOverride supersedes disposition di (-1 = one that does not exist) and checks the refusal (unknown,
// blank reason, unknown outcome) or the new disposition and its events (staged when RESTOCK).
func (h *svcHarness) execOverride(rt *rapid.T, di int, out disposition.Outcome, reason string) {
	id := "disp-none"
	var orig *svcDisp
	if di >= 0 {
		orig = h.m.disps[di]
		id = orig.id
	}
	var want error
	switch {
	case orig == nil:
		want = ports.ErrNotFound
	case reason == "" || reason == "  ":
		want = disposition.ErrOverrideReasonRequired
	case !out.Valid():
		want = disposition.ErrInvalidPolicy
	}
	d, err := h.w.override.Execute(context.Background(), usecases.Override{DispositionID: id, Outcome: out, Reason: reason})
	svcExpectErr(rt, "override", err, want)
	h.outcome("override", want)
	if want != nil {
		return
	}
	h.m.fresh(rt, d.ID())
	h.m.disps = append(h.m.disps, &svcDisp{id: d.ID(), receipt: orig.receipt, line: orig.line, supersedes: orig.id, outcome: out, staged: out == disposition.OutcomeRestock})
	h.m.events = append(h.m.events, wireEvent{Type: svcType("disposition", "DispositionDecided"), Subject: d.ID()})
	if out == disposition.OutcomeRestock {
		h.m.events = append(h.m.events, wireEvent{Type: svcType("disposition", "ReturnLineStaged"), Subject: d.ID()})
	}
}

var svcGrades = []shared.Grade{shared.GradeA, shared.GradeB, shared.GradeC, shared.GradeScrap}

func (h *svcHarness) authorizeCmd(rt *rapid.T) {
	h.execAuthorize(rt, rapid.IntRange(0, len(svcLines)-1).Draw(rt, "line"), rapid.SampledFrom([]int64{1, 5, 6, 0, 2}).Draw(rt, "qty"))
}

// openCmd draws 1-3 lines matched to a known RMA (any status), to an RMA the service never issued, or
// unexpected, with at most one fault (no lines, a repeated line number, quantity 0).
func (h *svcHarness) openCmd(rt *rapid.T) {
	n := rapid.IntRange(1, 3).Draw(rt, "lines")
	var lines []svcRLine
	for i := range n {
		l := svcRLine{no: int32(i + 1), sku: rapid.SampledFrom([]string{"sku-1", "sku-2", "sku-9"}).Draw(rt, "sku"), qty: rapid.Int64Range(1, 3).Draw(rt, "qty")}
		switch k := rapid.IntRange(0, 3).Draw(rt, "match"); {
		case k == 0 && len(h.m.rmas) > 0:
			r := h.m.rmas[rapid.IntRange(0, len(h.m.rmas)-1).Draw(rt, "rma")]
			l.rma, l.sku = r.id, svcLines[r.line].sku
		case k == 1:
			l.rma = "rma-unknown"
		}
		lines = append(lines, l)
	}
	var want error
	switch rapid.IntRange(0, 7).Draw(rt, "openFault") {
	case 0:
		lines, want = nil, returnreceipt.ErrNoLines
	case 1:
		lines, want = append(lines, lines[0]), returnreceipt.ErrDuplicateLineNo
	case 2:
		lines[0].qty, want = 0, shared.ErrQuantityBelowOne
	}
	h.execOpen(rt, lines, want)
}

func (h *svcHarness) inspectCmd(rt *rapid.T) {
	ri, no := -1, int32(1)
	if len(h.m.receipts) > 0 && rapid.IntRange(0, 5).Draw(rt, "knownReceipt") != 0 {
		ri = rapid.IntRange(0, len(h.m.receipts)-1).Draw(rt, "receipt")
		no = rapid.Int32Range(1, int32(len(h.m.receipts[ri].lines))+1).Draw(rt, "lineNo")
	}
	grade := rapid.SampledFrom([]shared.Grade{shared.GradeA, shared.GradeB, shared.GradeC, shared.GradeScrap, "Z"}).Draw(rt, "grade")
	h.execInspect(rt, ri, no, grade, rapid.SampledFrom([]int64{1, 1, 3, 0, 4}).Draw(rt, "qty"))
}

func (h *svcHarness) overrideCmd(rt *rapid.T) {
	di := -1
	if len(h.m.disps) > 0 && rapid.IntRange(0, 5).Draw(rt, "knownDisp") != 0 {
		di = rapid.IntRange(0, len(h.m.disps)-1).Draw(rt, "disp")
	}
	out := rapid.SampledFrom([]disposition.Outcome{disposition.OutcomeRestock, disposition.OutcomeRTV, disposition.OutcomeDispose, "restock"}).Draw(rt, "outcome")
	h.execOverride(rt, di, out, rapid.SampledFrom([]string{"operator call", "operator call", "", "  "}).Draw(rt, "reason"))
}

// advance runs the next legal happy-path command for a random open RMA (authorize a free shipped line,
// open its parcel, grade its next ungraded matched line) through the same checked executors, so the
// deep states (RECEIVED, CLOSED) are reached at rapid's default 100 checks.
func (h *svcHarness) advance(rt *rapid.T) {
	var open []*svcRMA
	for _, r := range h.m.rmas {
		if r.status == returnauthorization.StatusAuthorized || r.status == returnauthorization.StatusReceived {
			open = append(open, r)
		}
	}
	if (len(open) == 0 || rapid.IntRange(0, 3).Draw(rt, "newRMA") == 0) && h.advanceNew(rt) {
		return
	}
	if len(open) == 0 {
		return
	}
	r := open[rapid.IntRange(0, len(open)-1).Draw(rt, "advRMA")]
	if r.status == returnauthorization.StatusAuthorized {
		h.execOpen(rt, []svcRLine{{no: 1, sku: svcLines[r.line].sku, qty: r.qty, rma: r.id}}, nil)
		return
	}
	h.advanceReceived(rt, r)
}

// advanceNew authorizes a shipped line that has no open RMA; false when both carry one.
func (h *svcHarness) advanceNew(rt *rapid.T) bool {
	for _, li := range []int{0, 1} {
		if !h.m.openRMAOn(li) {
			h.execAuthorize(rt, li, rapid.Int64Range(1, 5).Draw(rt, "advQty"))
			return true
		}
	}
	return false
}

// advanceReceived grades the next ungraded matched line of a receipt that names the RECEIVED rma r.
func (h *svcHarness) advanceReceived(rt *rapid.T, r *svcRMA) {
	for ri, rc := range h.m.receipts {
		if !svcNames(rc, r.id) {
			continue
		}
		for _, l := range rc.lines {
			if l.rma != "" && !l.inspected {
				h.execInspect(rt, ri, l.no, rapid.SampledFrom(svcGrades).Draw(rt, "advGrade"), l.qty)
				return
			}
		}
	}
}

func svcNames(rc *svcReceipt, rma string) bool {
	for _, l := range rc.lines {
		if l.rma == rma {
			return true
		}
	}
	return false
}

func (h *svcHarness) states() []string {
	var out []string
	for _, r := range h.m.rmas {
		out = append(out, "RMA_"+string(r.status))
	}
	for _, d := range h.m.disps {
		if d.staged {
			out = append(out, "STAGED")
		}
		if d.supersedes != "" {
			out = append(out, "OVERRIDE")
		}
	}
	return out
}

func runServiceModel(t *testing.T, cov *modelCoverage) {
	rapid.Check(t, func(rt *rapid.T) {
		h := &svcHarness{cov: cov, w: newSvcWorld(rt), m: &svcModel{seen: map[string]bool{}}}
		cov.repeat(rt, map[string]func(*rapid.T){
			"authorize": h.authorizeCmd, "open": h.openCmd, "inspect": h.inspectCmd, "override": h.overrideCmd, "advance": h.advance,
		}, func(rt *rapid.T) { svcCheck(rt, h.w, h.m) }, h.states)
	})
}

// TestReturnsServiceModelProp: the four write use cases over the memory doubles, driven with legal and
// illegal requests in any order, keep the service equal to the model: the documented refusal of each
// request; fresh minted ids; RMAs that follow their goods (AUTHORIZED -> RECEIVED when a parcel names
// them, -> CLOSED once its matched lines are graded, every other status left alone, ADR 0014); the
// hand-written disposition table with the hazmat veto; overrides that supersede; the repositories and the
// one-open-RMA query in step; and exactly the model's CloudEvents (type and subject, in order, encoded and
// decoded through the production outbox payload, encoder and CloudEvents decoder) with nothing published by
// a refusal.
func TestReturnsServiceModelProp(t *testing.T) { runServiceModel(t, nil) }

// TestReturnsServiceModelPropCoverage: the generators reach RECEIVED and CLOSED RMAs, a staged and an
// overriding disposition, and every accepted and refused outcome of each use case (three pooled runs at
// rapid's default 100 checks, which gremlins uses).
func TestReturnsServiceModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	for range 3 {
		runServiceModel(t, cov)
	}
	t.Logf("outcomes %v states %v", cov.actions, cov.states)
	cov.require(t, "RMA_AUTHORIZED", "RMA_RECEIVED", "RMA_CLOSED", "STAGED", "OVERRIDE")
	for _, c := range []string{"authorize", "open", "inspect", "override"} {
		for _, o := range []string{"ok:", "refused:"} {
			if cov.actions[o+c] == 0 {
				t.Fatalf("outcome %s%s never happened (%v)", o, c, cov.actions)
			}
		}
	}
	for _, e := range []error{usecases.ErrOrderLineNotAllocated, shared.ErrQuantityBelowOne, returnauthorization.ErrOpenRMAExists, returnauthorization.ErrLineNotManifested, returnauthorization.ErrQuantityExceedsPolicy} {
		if cov.actions["refused:authorize:"+e.Error()] == 0 {
			t.Fatalf("refusal %v never happened (%v)", e, cov.actions)
		}
	}
}
