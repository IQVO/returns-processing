package disposition

import (
	"errors"
	"reflect"
	"strconv"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/returns-processing/internal/domain/shared"
)

// dmT0 is the model clock origin; dmZone a non-UTC zone the generators use, so the documented UTC stamps
// are exercised.
var (
	dmT0   = time.Date(2026, 10, 23, 8, 0, 0, 0, time.UTC)
	dmZone = time.FixedZone("BRT", -3*60*60)
)

// dmKind names one product classification the model knows the answer for.
type dmKind string

// dmKinds and their classifications, as the product-master copy would hand them in.
var dmKinds = map[dmKind]Classification{
	"plain":         {SKU: "SKU-1", ProductClass: "Standard", Classified: true},
	"unclassified":  {SKU: "SKU-1"},
	"fragile":       {SKU: "SKU-1", ProductClass: "Fragile", Classified: true},
	"hazmatUnrated": {SKU: "SKU-1", ProductClass: "Standard", Hazmat: true, Classified: true},
	"hazmatRated":   {SKU: "SKU-1", ProductClass: "Standard", Hazmat: true, DoTHazardClass: 3, Classified: true},
	"forceRTV":      {SKU: "SKU-1", ProductClass: "Standard", Forces: OutcomeRTV, Classified: true},
	"forceDispose":  {SKU: "SKU-1", ProductClass: "Standard", Forces: OutcomeDispose, Classified: true},
	"forceRestock":  {SKU: "SKU-1", ProductClass: "Standard", Forces: OutcomeRestock, Classified: true},
}

// dmVeto is a placeholder in dmAnswers for "the policy's veto outcome".
const dmVeto Outcome = "VETO"

// dmAnswers is the model's decision table, written out by hand for the model policy (A and B restock, C
// liquidates, SCRAP disposes, a Fragile A is refurbished) and the documented guardrails, per grade
// A, B, C, SCRAP. It is a literal lookup, not a re-implementation of Decide.
var dmAnswers = map[dmKind][4]Outcome{
	"plain":         {OutcomeRestock, OutcomeRestock, OutcomeLiquidate, OutcomeDispose},
	"unclassified":  {OutcomeRestock, OutcomeRestock, OutcomeLiquidate, OutcomeDispose},
	"fragile":       {OutcomeRefurbish, OutcomeRestock, OutcomeLiquidate, OutcomeDispose},
	"hazmatUnrated": {dmVeto, dmVeto, OutcomeLiquidate, OutcomeDispose},
	"hazmatRated":   {OutcomeRestock, OutcomeRestock, OutcomeLiquidate, OutcomeDispose},
	"forceRTV":      {OutcomeRTV, OutcomeRTV, OutcomeRTV, OutcomeRTV},
	"forceDispose":  {dmVeto, dmVeto, OutcomeLiquidate, OutcomeDispose},
	"forceRestock":  {OutcomeRestock, OutcomeRestock, dmVeto, dmVeto},
}

var dmGrades = []shared.Grade{shared.GradeA, shared.GradeB, shared.GradeC, shared.GradeScrap}

func dmPolicy(rt *rapid.T) (*DispositionPolicy, Outcome) {
	in := PolicyInput{
		Version: rapid.SampledFrom([]int64{1, 7}).Draw(rt, "policyVersion"), ReturnWindowDays: 30, MaxUnitsPerLine: 5,
		VetoOutcome: rapid.SampledFrom([]Outcome{"", OutcomeRTV, OutcomeLiquidate}).Draw(rt, "veto"),
		Rules: []Rule{
			{Grade: shared.GradeA, ProductClass: "Fragile", Outcome: OutcomeRefurbish},
			{Grade: shared.GradeA, ProductClass: AnyProductClass, Outcome: OutcomeRestock},
			{Grade: shared.GradeB, ProductClass: AnyProductClass, Outcome: OutcomeRestock},
			{Grade: shared.GradeC, ProductClass: AnyProductClass, Outcome: OutcomeLiquidate},
			{Grade: shared.GradeScrap, ProductClass: AnyProductClass, Outcome: OutcomeDispose},
		},
		DeclaredAt: dmT0,
	}
	p, err := Declare(in)
	if err != nil {
		rt.Fatalf("Declare: %v", err)
	}
	veto := in.VetoOutcome
	if veto == "" {
		veto = OutcomeDispose // documented default
	}
	return p, veto
}

// dmDisp is one disposition as the model knows it: its fields from the command arguments, and the exact
// events it must have pending.
type dmDisp struct {
	id, receipt, sku, site, rma, supersedes, reason string
	line                                            int32
	qty, policyVersion                              int64
	grade                                           shared.Grade
	outcome                                         Outcome
	received, decided                               time.Time
	staged                                          bool
	events                                          []Event
}

// dmView is every getter of a Disposition plus the snapshot-only fields, compared as one value.
type dmView struct {
	ID, Receipt, SKU, Site, RMA, Supersedes, Reason string
	Line                                            int32
	Qty, PolicyVersion, Version                     int64
	Grade                                           shared.Grade
	Outcome                                         Outcome
	Received, Decided                               time.Time
	Staged                                          bool
}

func viewDisp(d *Disposition) dmView {
	s := d.Snapshot()
	return dmView{ID: d.ID(), Receipt: d.ReceiptID(), SKU: d.SKU(), Site: d.SiteID(), RMA: d.RMAID(), Supersedes: d.Supersedes(),
		Reason: d.Reason(), Line: d.LineNo(), Qty: d.Quantity(), PolicyVersion: d.PolicyVersion(), Version: s.Version,
		Grade: d.Grade(), Outcome: d.Outcome(), Received: s.ReceivedAt, Decided: d.DecidedAt(), Staged: d.Staged()}
}

func (m *dmDisp) view() dmView {
	return dmView{ID: m.id, Receipt: m.receipt, SKU: m.sku, Site: m.site, RMA: m.rma, Supersedes: m.supersedes,
		Reason: m.reason, Line: m.line, Qty: m.qty, PolicyVersion: m.policyVersion, Version: 1, Grade: m.grade,
		Outcome: m.outcome, Received: m.received, Decided: m.decided, Staged: m.staged}
}

func (m *dmDisp) decidedEvent() DispositionDecided {
	return DispositionDecided{Header: Header{Disposition: m.id, Version: 1, At: m.decided}, ReceiptID: m.receipt,
		LineNo: m.line, SKU: m.sku, Quantity: m.qty, Grade: string(m.grade), Outcome: m.outcome,
		PolicyVersion: m.policyVersion, Supersedes: m.supersedes, Reason: m.reason, DecidedAt: m.decided}
}

func (m *dmDisp) stagedEvent() ReturnLineStaged {
	return ReturnLineStaged{Header: Header{Disposition: m.id, Version: 1, At: m.decided}, ReceiptID: m.receipt,
		LineNo: m.line, SKU: m.sku, Quantity: m.qty, Condition: "Good", ReceivedAt: m.received, RMAID: m.rma, SiteID: m.site}
}

// dispositionModelHarness keeps every disposition created so far (policy decisions and the overrides
// that supersede them) next to its model, and fires decide, override, stage and reload at random ones.
type dispositionModelHarness struct {
	cov    *modelCoverage
	n      int
	ds     []*Disposition
	ms     []*dmDisp
	policy *DispositionPolicy
	veto   Outcome
}

func (h *dispositionModelHarness) nextID() string {
	h.n++
	return "disp-" + strconv.Itoa(h.n)
}

// pick draws one of the dispositions created so far.
func (h *dispositionModelHarness) pick(rt *rapid.T, label string) int {
	return rapid.IntRange(0, len(h.ds)-1).Draw(rt, label)
}

// dmAt draws a non-zero instant after dmT0 in UTC or in dmZone.
func dmAt(rt *rapid.T, label string) time.Time {
	t := dmT0.Add(time.Duration(rapid.IntRange(1, 600).Draw(rt, label+"Min")) * time.Minute)
	if rapid.Bool().Draw(rt, label+"Zoned") {
		return t.In(dmZone)
	}
	return t
}

// expect compares one command with the model: a predicted refusal carries its sentinel and changes no
// disposition (state and pending events); a predicted success applies the model update.
func (h *dispositionModelHarness) expect(rt *rapid.T, name string, want, err error, apply func()) {
	switch {
	case want != nil && !errors.Is(err, want):
		rt.Fatalf("%s: err %v, want %v", name, err, want)
	case want != nil:
		h.cov.ran("refused:" + name)
		h.cov.ran("refused:" + name + ":" + want.Error())
	case err != nil:
		rt.Fatalf("%s: unexpected error %v", name, err)
	default:
		apply()
		h.cov.ran("ok:" + name)
	}
	h.check(rt)
}

// check: every disposition equals its model (getters, snapshot fields, pending events), and a re-zoned
// Restore(Snapshot()) is the same disposition in UTC with no pending events.
func (h *dispositionModelHarness) check(rt *rapid.T) {
	for i, d := range h.ds {
		m := h.ms[i]
		if got := viewDisp(d); got != m.view() {
			rt.Fatalf("disposition %s is\n%+v\nmodel says\n%+v", m.id, got, m.view())
		}
		if evs := d.DomainEvents(); !reflect.DeepEqual(evs, m.events) {
			rt.Fatalf("disposition %s events\n%+v\nmodel says\n%+v", m.id, evs, m.events)
		}
		dmRestoreRezoned(rt, d)
	}
}

func dmRestoreRezoned(rt *rapid.T, d *Disposition) *Disposition {
	snap := d.Snapshot()
	zoned := snap
	zoned.ReceivedAt, zoned.DecidedAt = zoned.ReceivedAt.In(dmZone), zoned.DecidedAt.In(dmZone)
	back, err := Restore(zoned)
	if err != nil {
		rt.Fatalf("Restore(Snapshot()) of a live disposition: %v", err)
	}
	if got := back.Snapshot(); got != snap || len(back.DomainEvents()) != 0 {
		rt.Fatalf("snapshot round trip changed the disposition:\n%+v\n->\n%+v", snap, got)
	}
	return back
}

func (h *dispositionModelHarness) states() []string {
	var out []string
	for _, m := range h.ms {
		switch {
		case m.supersedes != "" && m.outcome == OutcomeRestock && !m.staged:
			out = append(out, "OVERRIDE_RESTOCK_UNSTAGED")
		case m.supersedes != "":
			out = append(out, "OVERRIDE")
		}
		if m.staged {
			out = append(out, "STAGED")
		}
		out = append(out, "DECIDED_"+string(m.outcome))
	}
	return out
}
