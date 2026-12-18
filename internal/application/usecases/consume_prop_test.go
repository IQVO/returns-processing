package usecases_test

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/returns-processing/internal/adapters/outbound/memory"
	"github.com/claudioed/returns-processing/internal/application/usecases"
	"github.com/claudioed/returns-processing/internal/application/views"
)

// classHarness feeds classification facts to the use case and tracks the reference model: the ids accepted so far and
// the highest accepted version.
type classHarness struct {
	uc     *usecases.ApplyProductClassification
	copy   *memory.ProductClasses
	seen   map[string]bool
	newest int64
}

func (h *classHarness) fact(rt *rapid.T, i int) {
	id := rapid.SampledFrom([]string{"e1", "e2", "e3", "e4", "e5", ""}).Draw(rt, "id")
	sku := rapid.SampledFrom([]string{"SKU-1", "SKU-1", "SKU-1", " "}).Draw(rt, "sku")
	version := rapid.Int64Range(-1, 6).Draw(rt, "version")
	out, err := h.uc.Handle(context.Background(), id, sku, views.ProductClass{Tags: []string{"t" + strconv.Itoa(i)}, Version: version})
	switch {
	case sku == " " || version < 1 || id == "":
		if !errors.Is(err, usecases.ErrInvalidEvent) {
			rt.Fatalf("Handle(%q,%q,v%d) = %q, %v, want ErrInvalidEvent", id, sku, version, out, err)
		}
	case h.seen[id]:
		if err != nil || out != usecases.OutcomeDuplicate {
			rt.Fatalf("replayed id %q: %q, %v, want duplicate", id, out, err)
		}
	default:
		if err != nil || out != usecases.OutcomeApplied {
			rt.Fatalf("fresh id %q: %q, %v, want applied", id, out, err)
		}
		h.seen[id] = true
		h.newest = max(h.newest, version)
	}
	got, ok := h.copy.Get("SKU-1")
	if (h.newest > 0) != ok || got.Version != h.newest {
		rt.Fatalf("after %d facts the copy is v%d (present %t), want v%d", i+1, got.Version, ok, h.newest)
	}
}

// TestApplyClassificationKeepsTheNewestVersionProp: over any stream of classification facts for one SKU, with
// repeated ids, versions out of order and refused payloads (version < 1, blank sku, blank id), the local copy ends
// at the highest version among the accepted facts; a repeated id is a duplicate and changes nothing; a refused
// payload is ErrInvalidEvent and changes nothing.
func TestApplyClassificationKeepsTheNewestVersionProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		classes := memory.NewProductClasses()
		h := &classHarness{uc: &usecases.ApplyProductClassification{Processed: memory.NewProcessedEvents(), Classes: classes}, copy: classes, seen: map[string]bool{}}
		for i := range rapid.IntRange(1, 12).Draw(rt, "n") {
			h.fact(rt, i)
		}
	})
}

// propAllocationLines draws n well-formed lines and a copy of them with one line made ill-formed.
func propAllocationLines(rt *rapid.T) (good, bad []usecases.AllocatedLineIn) {
	n := rapid.IntRange(1, 5).Draw(rt, "n")
	for i := range n {
		good = append(good, usecases.AllocatedLineIn{LineNo: int32(i + 1), SKU: "SKU-" + strconv.Itoa(i)})
	}
	bad = append([]usecases.AllocatedLineIn(nil), good...)
	bad[rapid.IntRange(0, n-1).Draw(rt, "which")] = rapid.SampledFrom([]usecases.AllocatedLineIn{{LineNo: 0, SKU: "S"}, {LineNo: -2, SKU: "S"}, {LineNo: 1, SKU: ""}, {LineNo: 1, SKU: " "}}).Draw(rt, "bad")
	return good, bad
}

// TestApplyAllocationsIsAllOrNothingProp: an allocation fact with any ill-formed line (line number < 1, blank sku) is
// refused whole as ErrInvalidEvent: no line of it reaches the copy and its id is NOT claimed, so the corrected fact
// under the same id is still applied, once.
func TestApplyAllocationsIsAllOrNothingProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		lines := memory.NewAllocatedLines()
		uc := &usecases.ApplyAllocations{Processed: memory.NewProcessedEvents(), Lines: lines}
		good, bad := propAllocationLines(rt)
		if _, err := uc.Handle(context.Background(), "evt-1", "ord-1", bad); !errors.Is(err, usecases.ErrInvalidEvent) {
			rt.Fatalf("Handle with lines %+v: %v, want ErrInvalidEvent", bad, err)
		}
		for _, l := range good {
			if _, ok := lines.Get("ord-1", l.LineNo); ok {
				rt.Fatalf("line %d of a refused fact reached the copy", l.LineNo)
			}
		}
		if out, err := uc.Handle(context.Background(), "evt-1", "ord-1", good); err != nil || out != usecases.OutcomeApplied {
			rt.Fatalf("corrected fact under the same id: %q, %v, want applied (a refusal must not claim the id)", out, err)
		}
		if out, _ := uc.Handle(context.Background(), "evt-1", "ord-1", good); out != usecases.OutcomeDuplicate {
			rt.Fatalf("replay: %q, want duplicate", out)
		}
		for _, l := range good {
			if got, ok := lines.Get("ord-1", l.LineNo); !ok || got.SKU != l.SKU {
				rt.Fatalf("line %d: %+v ok=%t", l.LineNo, got, ok)
			}
		}
	})
}

// TestApplyAllocationsRefusesNoLinesProp: a fact with no lines (nil or empty) or a blank order id is ErrInvalidEvent.
func TestApplyAllocationsRefusesNoLinesProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		uc := &usecases.ApplyAllocations{Processed: memory.NewProcessedEvents(), Lines: memory.NewAllocatedLines()}
		lines := rapid.SampledFrom([][]usecases.AllocatedLineIn{nil, {}}).Draw(rt, "lines")
		if _, err := uc.Handle(context.Background(), "evt", "ord-1", lines); !errors.Is(err, usecases.ErrInvalidEvent) {
			rt.Fatalf("no lines: %v", err)
		}
		if _, err := uc.Handle(context.Background(), "evt", " ", []usecases.AllocatedLineIn{{LineNo: 1, SKU: "S"}}); !errors.Is(err, usecases.ErrInvalidEvent) {
			rt.Fatalf("blank order: %v", err)
		}
	})
}

// TestApplyManifestKeysTheCopyByTheWorkUnitProp: a manifest whose order_ref is `{order}-line-{n}` lands under (order, n)
// whatever the order id (even one holding "-line-"), carries the fact's package and instant, and a malformed ref, a
// blank package or a zero instant is ErrInvalidEvent with nothing stored.
func TestApplyManifestKeysTheCopyByTheWorkUnitProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		units := memory.NewManifestedUnits()
		uc := &usecases.ApplyManifest{Processed: memory.NewProcessedEvents(), Units: units}
		order := rapid.StringMatching(`[a-z0-9]{1,6}(-line-[0-9]{1,2})?[a-z0-9]{0,3}`).Draw(rt, "order")
		line := rapid.Int32Range(1, 999).Draw(rt, "line")
		at := time.Date(2026, 10, 21, 9, 0, 0, 0, time.UTC)
		ref := order + "-line-" + strconv.Itoa(int(line))

		for _, badRef := range []string{"no-separator-here", order + "-line-0", "-line-" + strconv.Itoa(int(line)), order + "-line-x"} {
			if _, err := uc.Handle(context.Background(), "bad", badRef, "pkg", at); !errors.Is(err, usecases.ErrInvalidEvent) {
				rt.Fatalf("order_ref %q: %v, want ErrInvalidEvent", badRef, err)
			}
		}
		if _, err := uc.Handle(context.Background(), "bad", ref, "", at); !errors.Is(err, usecases.ErrInvalidEvent) {
			rt.Fatalf("blank package: %v", err)
		}
		if _, err := uc.Handle(context.Background(), "bad", ref, "pkg", time.Time{}); !errors.Is(err, usecases.ErrInvalidEvent) {
			rt.Fatalf("zero instant: %v", err)
		}
		if _, ok := units.GetByOrderLine(order, line); ok {
			rt.Fatal("a refused manifest reached the copy")
		}
		if out, err := uc.Handle(context.Background(), "good", ref, "pkg-1", at); err != nil || out != usecases.OutcomeApplied {
			rt.Fatalf("valid manifest: %q, %v", out, err)
		}
		if u, ok := units.GetByOrderLine(order, line); !ok || u.PackageID != "pkg-1" || !u.ManifestedAt.Equal(at) {
			rt.Fatalf("copy under (%q, %d): %+v ok=%t", order, line, u, ok)
		}
	})
}
