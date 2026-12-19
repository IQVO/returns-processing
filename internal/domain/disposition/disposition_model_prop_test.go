package disposition

import (
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/returns-processing/internal/domain/shared"
)

// dmMaxKept bounds how many dispositions the harness keeps (the oldest is dropped).
const dmMaxKept = 8

// decide: DecideForLine with at most one fault. A refusal builds nothing; an accepted decision is a new
// disposition whose outcome is the model table's answer, staged (with its ReturnLineStaged) exactly when
// it is a RESTOCK.
func (h *dispositionModelHarness) decide(rt *rapid.T) {
	kinds := []dmKind{"plain", "unclassified", "fragile", "hazmatUnrated", "hazmatRated", "forceRTV", "forceDispose", "forceRestock"}
	kind := rapid.SampledFrom(kinds).Draw(rt, "kind")
	gi := rapid.IntRange(0, 3).Draw(rt, "grade")
	in := LineDecision{
		DispositionID: h.nextID(), ReceiptID: "rcpt-1", LineNo: rapid.SampledFrom([]int32{1, 2147483647}).Draw(rt, "line"),
		SKU: "SKU-1", Quantity: rapid.SampledFrom([]int64{1, 5}).Draw(rt, "qty"), Grade: dmGrades[gi],
		Classification: dmKinds[kind], Policy: h.policy, SiteID: "WH1",
		RMAID:      rapid.SampledFrom([]string{"", "rma-1"}).Draw(rt, "rma"),
		ReceivedAt: dmAt(rt, "received"), DecidedAt: dmAt(rt, "decided"),
	}
	want := dmDecideFault(rt, &in)
	d, err := DecideForLine(in)
	h.expect(rt, "decide", want, err, func() {
		out := dmAnswers[kind][gi]
		if out == dmVeto {
			out = h.veto
		}
		m := &dmDisp{id: in.DispositionID, receipt: in.ReceiptID, sku: in.SKU, site: in.SiteID, rma: in.RMAID, line: in.LineNo,
			qty: in.Quantity, policyVersion: h.policy.Version(), grade: in.Grade, outcome: out,
			received: in.ReceivedAt.UTC(), decided: in.DecidedAt.UTC(), staged: out == OutcomeRestock}
		m.events = []Event{m.decidedEvent()}
		if m.staged {
			m.events = append(m.events, m.stagedEvent())
		}
		h.keep(d, m)
	})
	if want != nil && d != nil {
		rt.Fatalf("refused DecideForLine returned a disposition")
	}
}

// dmDecideFault breaks at most one input and returns the documented refusal (Decide's checks first, then
// the line's fields in order).
func dmDecideFault(rt *rapid.T, in *LineDecision) error {
	switch rapid.IntRange(0, 23).Draw(rt, "decideFault") {
	case 0:
		in.Grade = rapid.SampledFrom([]shared.Grade{"", "a", "D"}).Draw(rt, "badGrade")
		return ErrInvalidGrade
	case 1:
		in.Policy = nil
		return ErrNoPolicy
	case 2:
		in.Classification.Forces = "BOGUS"
		return ErrInvalidForcedOutcome
	case 3:
		in.DispositionID = " "
		return shared.ErrBlankID
	case 4:
		in.ReceiptID = "r\x00"
		return shared.ErrNULInID
	case 5:
		in.SKU = ""
		return shared.ErrBlankID
	case 6:
		in.Quantity = rapid.SampledFrom([]int64{0, -1}).Draw(rt, "badQty")
		return shared.ErrQuantityBelowOne
	case 7:
		in.SiteID = "\t"
		return shared.ErrBlankID
	case 8:
		in.RMAID = " "
		return shared.ErrBlankID
	case 9:
		in.LineNo = rapid.SampledFrom([]int32{0, -1}).Draw(rt, "badLine")
		return shared.ErrLineNoBelowOne
	case 10:
		in.ReceivedAt = time.Time{}
		return ErrNoTimestamp
	case 11:
		in.DecidedAt = time.Time{}
		return ErrNoTimestamp
	}
	return nil
}

func (h *dispositionModelHarness) keep(d *Disposition, m *dmDisp) {
	h.ds, h.ms = append(h.ds, d), append(h.ms, m)
	if len(h.ds) > dmMaxKept {
		h.ds, h.ms = h.ds[1:], h.ms[1:]
	}
}

// override supersedes any kept disposition, with at most one fault. An accepted override is a NEW
// disposition naming the original, carrying the line facts and policy version of the original, the chosen
// outcome and the reason, raising one DispositionDecided and NOT staged; the original never changes.
func (h *dispositionModelHarness) override(rt *rapid.T) {
	i := h.pick(rt, "overrideOf")
	orig := h.ms[i]
	in := OverrideInput{
		NewDispositionID: h.nextID(), Reason: rapid.SampledFrom([]string{"operator call", "x"}).Draw(rt, "reason"),
		Outcome:   rapid.SampledFrom([]Outcome{OutcomeRestock, OutcomeRestock, OutcomeRefurbish, OutcomeLiquidate, OutcomeDispose, OutcomeRTV}).Draw(rt, "outcome"),
		DecidedAt: dmAt(rt, "overrideAt"),
	}
	var want error
	switch rapid.IntRange(0, 9).Draw(rt, "overrideFault") {
	case 0:
		in.Reason, want = rapid.SampledFrom([]string{"", " \t\u00a0"}).Draw(rt, "badReason"), ErrOverrideReasonRequired
	case 1:
		in.Outcome, want = rapid.SampledFrom([]Outcome{"", "restock"}).Draw(rt, "badOutcome"), ErrInvalidPolicy
	case 2:
		in.DecidedAt, want = time.Time{}, ErrNoTimestamp
	case 3:
		in.NewDispositionID, want = "d\x00", shared.ErrNULInID
	}
	over, err := h.ds[i].Override(in)
	h.expect(rt, "override", want, err, func() {
		m := *orig
		m.id, m.outcome, m.supersedes, m.reason, m.decided, m.staged = in.NewDispositionID, in.Outcome, orig.id, in.Reason, in.DecidedAt.UTC(), false
		m.events = []Event{m.decidedEvent()}
		h.keep(over, &m)
	})
	if want != nil && over != nil {
		rt.Fatalf("refused Override returned a disposition")
	}
}

// stage stages any kept disposition: only an unstaged RESTOCK stages (one ReturnLineStaged); any other
// outcome is ErrNotRestock and a second staging ErrAlreadyStaged, both changing nothing.
func (h *dispositionModelHarness) stage(rt *rapid.T) {
	i := h.pick(rt, "stageOf")
	m := h.ms[i]
	var want error
	switch {
	case m.outcome != OutcomeRestock:
		want = ErrNotRestock
	case m.staged:
		want = ErrAlreadyStaged
	}
	h.expect(rt, "stage", want, h.ds[i].Stage(), func() {
		m.staged = true
		m.events = append(m.events, m.stagedEvent())
	})
}

// reload replaces a kept disposition by its re-zoned Restore(Snapshot()), as the repository does: same
// disposition (staged flag included), no pending events.
func (h *dispositionModelHarness) reload(rt *rapid.T) {
	i := h.pick(rt, "reloadOf")
	h.ds[i] = dmRestoreRezoned(rt, h.ds[i])
	h.ms[i].events = nil
	h.cov.ran("ok:reload")
}

func runDispositionModel(t *testing.T, cov *modelCoverage) {
	rapid.Check(t, func(rt *rapid.T) {
		p, veto := dmPolicy(rt)
		h := &dispositionModelHarness{cov: cov, policy: p, veto: veto}
		d, err := DecideForLine(LineDecision{DispositionID: h.nextID(), ReceiptID: "rcpt-1", LineNo: 1, SKU: "SKU-1", Quantity: 2,
			Grade: shared.GradeC, Classification: dmKinds["plain"], Policy: p, SiteID: "WH1", ReceivedAt: dmT0, DecidedAt: dmT0})
		if err != nil {
			rt.Fatalf("DecideForLine: %v", err)
		}
		m := &dmDisp{id: "disp-1", receipt: "rcpt-1", sku: "SKU-1", site: "WH1", line: 1, qty: 2, policyVersion: p.Version(),
			grade: shared.GradeC, outcome: OutcomeLiquidate, received: dmT0, decided: dmT0}
		m.events = []Event{m.decidedEvent()}
		h.keep(d, m)
		cov.repeat(rt, map[string]func(*rapid.T){"decide": h.decide, "override": h.override, "stage": h.stage, "reload": h.reload}, h.check, h.states)
	})
}

// TestDispositionModelProp: policy decisions, overrides of any decision (superseded ones too), stagings and
// reloads, with inputs that pass and break every documented rule, keep every disposition equal to the
// model: the hand-written decision table with its guardrails and veto outcome, an override that is a new
// unstaged disposition naming the original, staging exactly once and only for a RESTOCK, the exact events,
// the right sentinel and nothing changed on a refusal, and a re-zoned Restore(Snapshot()) that is the same
// disposition in UTC.
func TestDispositionModelProp(t *testing.T) { runDispositionModel(t, nil) }

// TestDispositionModelPropCoverage: the generators reach every outcome, an override, an unstaged RESTOCK
// override, a staged disposition and every accepted and refused outcome of every command (stable at
// rapid's default 100 checks, which gremlins uses).
func TestDispositionModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	runDispositionModel(t, cov)
	t.Logf("outcomes %v states %v", cov.actions, cov.states)
	cov.require(t, "DECIDED_RESTOCK", "DECIDED_REFURBISH", "DECIDED_LIQUIDATE", "DECIDED_DISPOSE", "DECIDED_RTV",
		"OVERRIDE", "OVERRIDE_RESTOCK_UNSTAGED", "STAGED")
	for _, o := range []string{"ok:decide", "ok:override", "ok:stage", "refused:decide", "refused:override",
		"refused:stage:" + ErrNotRestock.Error(), "refused:stage:" + ErrAlreadyStaged.Error()} {
		if cov.actions[o] == 0 {
			t.Fatalf("outcome %s never happened (%v)", o, cov.actions)
		}
	}
}
