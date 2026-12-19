package returnreceipt

import (
	"errors"
	"reflect"
	"strconv"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/returns-processing/internal/domain/shared"
)

// rcT0 is the model clock origin; rcZone is a non-UTC zone the generators use, so every UTC normalisation
// the aggregate documents is exercised.
var (
	rcT0   = time.Date(2026, 10, 22, 14, 5, 0, 0, time.UTC)
	rcZone = time.FixedZone("BRT", -3*60*60)
)

const rcSite = "WH1"

// rcLine is one received line as the model knows it: what arrived and, once inspected, what the inspector
// said. Written from the command arguments only.
type rcLine struct {
	no        int32
	sku       string
	qty       int64
	kind      LineKind
	rma       string
	inspected bool
	grade     shared.Grade
	iqty      int64
	reasons   []string
	at        time.Time
}

// rcLineView is every getter of a Line, compared as one value.
type rcLineView struct {
	No        int32
	SKU       string
	Qty       int64
	Kind      LineKind
	RMA       string
	Inspected bool
	Grade     shared.Grade
	IQty      int64
	Reasons   []string
}

func viewLine(l Line) rcLineView {
	return rcLineView{No: l.LineNo(), SKU: l.SKU(), Qty: l.Quantity(), Kind: l.Kind(), RMA: l.RMAID(),
		Inspected: l.Inspected(), Grade: l.Grade(), IQty: l.InspectedQuantity(), Reasons: l.ReasonCodes()}
}

func (l rcLine) view() rcLineView {
	return rcLineView{No: l.no, SKU: l.sku, Qty: l.qty, Kind: l.kind, RMA: l.rma, Inspected: l.inspected,
		Grade: l.grade, IQty: l.iqty, Reasons: rcClone(l.reasons)}
}

// rcClone copies a slice keeping nil and empty apart, the way the aggregate documents its copies.
func rcClone(s []string) []string {
	if s == nil {
		return nil
	}
	return append([]string{}, s...)
}

// receiptModelHarness drives one receipt at a time: open (the factory, with faults) replaces it once every
// line is graded, inspect grades lines with legal and illegal arguments, reload round-trips it through a
// re-zoned Snapshot/Restore the way the repository does.
type receiptModelHarness struct {
	cov     *modelCoverage
	r       *Receipt
	n       int
	id      string
	rma     string
	opened  time.Time
	lines   []rcLine
	version int64
	events  []Event
}

// rcAt draws an instant: zero one time in eight (refused), otherwise after rcT0 in UTC or in rcZone.
func rcAt(rt *rapid.T, label string) time.Time {
	if rapid.IntRange(0, 7).Draw(rt, label+"Zero") == 0 {
		return time.Time{}
	}
	t := rcT0.Add(time.Duration(rapid.IntRange(0, 600).Draw(rt, label+"Min")) * time.Minute)
	if rapid.Bool().Draw(rt, label+"Zoned") {
		return t.In(rcZone)
	}
	return t
}

// rcSpec is one line of an OpenInput before it is built.
type rcSpec struct {
	no   int32
	sku  string
	qty  int64
	rma  string // "" = UNEXPECTED
	zero bool   // a zero Line (the refused third state)
}

// rcValidSpecs draws 1-4 lines with distinct numbers, either kind, boundary quantities.
func rcValidSpecs(rt *rapid.T) []rcSpec {
	nos := rapid.Permutation([]int32{1, 2, 3, 2147483647}).Draw(rt, "linePerm")
	n := rapid.IntRange(1, 4).Draw(rt, "lineCount")
	specs := make([]rcSpec, 0, n)
	for i := range n {
		s := rcSpec{no: nos[i], sku: "SKU-" + strconv.Itoa(i), qty: rapid.SampledFrom([]int64{1, 2, 5}).Draw(rt, "lineQty")}
		if rapid.Bool().Draw(rt, "matched") {
			s.rma = rapid.SampledFrom([]string{"rma-1", "rma-2"}).Draw(rt, "lineRMA")
		}
		specs = append(specs, s)
	}
	return specs
}

func (s rcSpec) build() (Line, error) {
	if s.zero {
		return Line{}, nil
	}
	if s.rma != "" {
		return MatchedLine(s.no, s.sku, s.qty, s.rma)
	}
	return UnexpectedLine(s.no, s.sku, s.qty)
}

func (s rcSpec) model() rcLine {
	l := rcLine{no: s.no, sku: s.sku, qty: s.qty, kind: KindUnexpected, rma: s.rma}
	if s.rma != "" {
		l.kind = KindMatched
	}
	return l
}

// expect compares one command with the model: a predicted refusal carries its sentinel and changes
// nothing (state and pending events); a predicted success applies the model update.
func (h *receiptModelHarness) expect(rt *rapid.T, name string, want error, err error, before Snapshot, evBefore []Event, apply func()) {
	switch {
	case want != nil && !errors.Is(err, want):
		rt.Fatalf("%s: err %v, want %v", name, err, want)
	case want != nil:
		if !reflect.DeepEqual(before, h.r.Snapshot()) || !reflect.DeepEqual(evBefore, h.r.DomainEvents()) {
			rt.Fatalf("%s refused (%v) but changed the receipt", name, err)
		}
		h.cov.ran("refused:" + name)
		h.cov.ran("refused:" + name + ":" + want.Error())
	case err != nil:
		rt.Fatalf("%s: unexpected error %v", name, err)
	default:
		apply()
		h.cov.ran("ok:" + name)
	}
}

// fully reports whether the model has graded every line.
func (h *receiptModelHarness) fully() bool {
	for _, l := range h.lines {
		if !l.inspected {
			return false
		}
	}
	return true
}

func (h *receiptModelHarness) line(no int32) (int, bool) {
	for i, l := range h.lines {
		if l.no == no {
			return i, true
		}
	}
	return -1, false
}

func (h *receiptModelHarness) states() []string {
	done := 0
	for _, l := range h.lines {
		if l.inspected {
			done++
		}
	}
	switch {
	case done == 0:
		return []string{"OPENED"}
	case done < len(h.lines):
		return []string{"PARTLY_INSPECTED"}
	default:
		return []string{"FULLY_INSPECTED"}
	}
}
