package returnreceipt

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/returns-processing/internal/domain/shared"
)

var propAt = time.Date(2026, 10, 22, 14, 5, 0, 0, time.UTC)

// receiptHarness inspects random lines of one opened receipt with good and bad arguments and compares every
// outcome with a reference model: line number -> (received qty, inspected?).
type receiptHarness struct {
	r        *Receipt
	received map[int32]int64
	done     map[int32]bool
	events   []string
	version  int64
}

func newReceiptHarness(rt *rapid.T) *receiptHarness {
	n := rapid.IntRange(1, 5).Draw(rt, "lines")
	h := &receiptHarness{received: map[int32]int64{}, done: map[int32]bool{}, version: 1, events: []string{"ReturnReceiptOpened"}}
	lines := make([]Line, 0, n)
	for i := 1; i <= n; i++ {
		qty := rapid.Int64Range(1, 8).Draw(rt, "qty")
		var l Line
		var err error
		if rapid.Bool().Draw(rt, "unexpected") {
			l, err = UnexpectedLine(int32(i), "SKU-1", qty)
			h.events = append(h.events, "UnexpectedReturnReceived")
		} else {
			l, err = MatchedLine(int32(i), "SKU-1", qty, "rma-1")
		}
		if err != nil {
			rt.Fatalf("line %d: %v", i, err)
		}
		h.received[int32(i)] = qty
		lines = append(lines, l)
	}
	r, err := Open(OpenInput{ReceiptID: "rcpt-1", SiteID: "WH1", Lines: lines, At: propAt})
	if err != nil {
		rt.Fatalf("Open: %v", err)
	}
	h.r = r
	return h
}

func (h *receiptHarness) inspect(rt *rapid.T) {
	lineNo := rapid.Int32Range(0, int32(len(h.received))+1).Draw(rt, "lineNo")
	grade := rapid.SampledFrom([]shared.Grade{shared.GradeA, shared.GradeB, shared.GradeC, shared.GradeScrap, "", "Z"}).Draw(rt, "grade")
	qty := rapid.Int64Range(-1, 10).Draw(rt, "qty")
	at := propAt
	if rapid.IntRange(0, 6).Draw(rt, "zero") == 0 {
		at = time.Time{}
	}
	want := h.wantInspect(lineNo, grade, qty, at)
	before, evBefore := h.r.Snapshot(), len(h.r.DomainEvents())
	err := h.r.Inspect(lineNo, grade, qty, []string{"SCUFFED"}, at)
	if want != nil {
		if !errors.Is(err, want) {
			rt.Fatalf("Inspect(%d, %q, %d): err %v, want %v", lineNo, grade, qty, err, want)
		}
		if !reflect.DeepEqual(before, h.r.Snapshot()) || len(h.r.DomainEvents()) != evBefore {
			rt.Fatalf("refused Inspect (%v) changed the receipt", err)
		}
		return
	}
	if err != nil {
		rt.Fatalf("Inspect(%d, %q, %d): unexpected %v", lineNo, grade, qty, err)
	}
	h.done[lineNo] = true
	h.version++
	h.events = append(h.events, "ReturnLineInspected")
	l, _ := h.r.Line(lineNo)
	if !l.Inspected() || l.Grade() != grade || l.InspectedQuantity() != qty || l.Quantity() != h.received[lineNo] {
		rt.Fatalf("line %d after Inspect: %+v", lineNo, l)
	}
}

// wantInspect is the documented check order: instant, grade, quantity floor, line exists, once only, not above received.
func (h *receiptHarness) wantInspect(lineNo int32, grade shared.Grade, qty int64, at time.Time) error {
	switch {
	case at.IsZero():
		return ErrNoTimestamp
	case !grade.Valid():
		return ErrInvalidGrade
	case qty < 1:
		return shared.ErrQuantityBelowOne
	case h.received[lineNo] == 0:
		return ErrLineNotFound
	case h.done[lineNo]:
		return ErrLineAlreadyInspected
	case qty > h.received[lineNo]:
		return ErrInspectedExceedsReceived
	}
	return nil
}

func (h *receiptHarness) check(rt *rapid.T) {
	if h.r.Version() != h.version {
		rt.Fatalf("version %d, want 1 + inspected lines = %d", h.r.Version(), h.version)
	}
	events := h.r.DomainEvents()
	if len(events) != len(h.events) {
		rt.Fatalf("%d events, model says %d", len(events), len(h.events))
	}
	for i, e := range events {
		if e.EventName() != h.events[i] || e.ReceiptID() != "rcpt-1" {
			rt.Fatalf("event %d is %s, model says %s", i, e.EventName(), h.events[i])
		}
	}
	for _, l := range h.r.Lines() {
		if l.Inspected() != h.done[l.LineNo()] || l.Quantity() != h.received[l.LineNo()] {
			rt.Fatalf("line %d drifted from the model: %+v", l.LineNo(), l)
		}
		if l.Inspected() && l.InspectedQuantity() > l.Quantity() {
			rt.Fatalf("line %d inspected %d of %d received", l.LineNo(), l.InspectedQuantity(), l.Quantity())
		}
	}
	snap := h.r.Snapshot()
	back, err := Restore(snap)
	if err != nil || !reflect.DeepEqual(back.Snapshot(), snap) {
		rt.Fatalf("snapshot round trip: %v", err)
	}
}

// TestReceiptInspectionModelProp: inspecting random lines with good and bad arguments matches the reference model:
// each line is inspected at most once, never above what arrived, the version counts inspections, the events are the
// opening ones plus one per inspection, a refusal changes nothing, and the snapshot always restores.
func TestReceiptInspectionModelProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		h := newReceiptHarness(rt)
		rt.Repeat(map[string]func(*rapid.T){"inspect": h.inspect, "": h.check})
	})
}

// TestOpenRefusesMalformedLineSetsProp: Open accepts a line set exactly when line numbers are unique and every
// line is built by a constructor (a zero Line is the refused third state); the opening raises one
// UnexpectedReturnReceived per unexpected line.
func TestOpenRefusesMalformedLineSetsProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		n := rapid.IntRange(0, 4).Draw(rt, "n")
		var lines []Line
		seen := map[int32]bool{}
		dup, zero, unexpected := false, false, 0
		for range n {
			no := rapid.Int32Range(1, 3).Draw(rt, "no")
			if rapid.IntRange(0, 5).Draw(rt, "kind") == 0 {
				lines, zero = append(lines, Line{}), true
				continue
			}
			var l Line
			if rapid.Bool().Draw(rt, "unexpected") {
				l, _ = UnexpectedLine(no, "S", 1)
				unexpected++
			} else {
				l, _ = MatchedLine(no, "S", 1, "rma-1")
			}
			dup = dup || seen[no]
			seen[no] = true
			lines = append(lines, l)
		}
		r, err := Open(OpenInput{ReceiptID: "r", SiteID: "WH", Lines: lines, At: propAt})
		wantOK := n >= 1 && !zero && !dup
		if wantOK != (err == nil) {
			rt.Fatalf("Open with %d lines (dup=%t zero=%t): err %v", n, dup, zero, err)
		}
		if err == nil && len(r.DomainEvents()) != 1+unexpected {
			rt.Fatalf("%d events for %d unexpected lines", len(r.DomainEvents()), unexpected)
		}
	})
}
