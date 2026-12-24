package shared

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// propIDText generates id-ish text including the awkward cases: the work-unit separator, digits, spaces,
// unicode space and the BOM.
func propIDText() *rapid.Generator[string] {
	return rapid.OneOf(
		rapid.StringMatching(`[A-Za-z0-9_-]{1,12}`),
		rapid.StringMatching(`[a-z0-9]{1,4}-line-[0-9]{1,3}-line-[a-z0-9]{0,4}`),
		rapid.Map(rapid.SliceOfN(rapid.SampledFrom([]rune{' ', '\t', '\u00a0', '\u0085', '\ufeff', '\u2028', 'a', '0', '\x00', '-'}), 0, 6),
			func(rs []rune) string { return string(rs) }),
		rapid.String(),
	)
}

// TestWorkUnitRoundTripProp: for any valid order id (even one that itself contains "-line-") and any line number
// >= 1, ParseWorkUnit(ref.WorkUnit()) is the same reference.
func TestWorkUnitRoundTripProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		order := rapid.StringMatching(`[A-Za-z0-9_-]{1,10}(-line-[0-9]{1,3})?[A-Za-z0-9]{0,4}`).Draw(rt, "order")
		line := rapid.Int32Range(1, 1<<30).Draw(rt, "line")
		id, err := NewOrderID(order)
		if err != nil {
			rt.Fatalf("generated order id %q refused: %v", order, err)
		}
		ref, err := NewOrderLineRef(id, line)
		if err != nil {
			rt.Fatalf("NewOrderLineRef(%q, %d): %v", order, line, err)
		}
		back, err := ParseWorkUnit(ref.WorkUnit())
		if err != nil {
			rt.Fatalf("ParseWorkUnit(%q): %v", ref.WorkUnit(), err)
		}
		if back != ref {
			rt.Fatalf("round trip %q: got %+v, want %+v", ref.WorkUnit(), back, ref)
		}
	})
}

// TestParseWorkUnitAcceptsOnlyTheFormulaProp: whatever the input, ParseWorkUnit never panics and an accepted one
// is `{valid order id}-line-{n >= 1}` with the id being everything before the LAST separator.
func TestParseWorkUnitAcceptsOnlyTheFormulaProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		s := rapid.OneOf(propIDText(), rapid.StringMatching(`[a-z0-9-]{0,8}-line-[+-]?[0-9]{0,11}`)).Draw(rt, "s")
		ref, err := ParseWorkUnit(s)
		if err != nil {
			return
		}
		sep := strings.LastIndex(s, WorkUnitSep)
		if sep < 0 || s[:sep] != ref.OrderID().String() || IsBlank(s[:sep]) || strings.ContainsRune(s[:sep], 0) {
			rt.Fatalf("ParseWorkUnit(%q) accepted with order %q", s, ref.OrderID())
		}
		if n, perr := strconv.ParseInt(s[sep+len(WorkUnitSep):], 10, 32); perr != nil || n < 1 || int64(ref.LineNo()) != n {
			rt.Fatalf("ParseWorkUnit(%q) line %d disagrees with the text", s, ref.LineNo())
		}
	})
}

// TestIDValidityProp: an id is valid exactly when it is not blank (ECMA-262 white space) and holds no NUL; a
// valid one reads back unchanged, an invalid one gives the matching sentinel, for every kind of id.
func TestIDValidityProp(t *testing.T) {
	ctors := map[string]func(string) (ID, error){
		"rma": NewRMAID, "receipt": NewReceiptID, "disposition": NewDispositionID, "order": NewOrderID, "sku": NewSKU,
	}
	rapid.Check(t, func(rt *rapid.T) {
		v := propIDText().Draw(rt, "v")
		name := rapid.SampledFrom([]string{"rma", "receipt", "disposition", "order", "sku"}).Draw(rt, "kind")
		id, err := ctors[name](v)
		switch {
		case IsBlank(v):
			if !errors.Is(err, ErrBlankID) {
				rt.Fatalf("%s %q: err %v, want ErrBlankID", name, v, err)
			}
		case strings.ContainsRune(v, 0):
			if !errors.Is(err, ErrNULInID) {
				rt.Fatalf("%s %q: err %v, want ErrNULInID", name, v, err)
			}
		default:
			if err != nil || id.String() != v || id.IsZero() {
				rt.Fatalf("%s %q: got %q, %v", name, v, id.String(), err)
			}
		}
		if site, serr := NewSiteID(v); (serr == nil) != (err == nil) || (serr == nil && site.String() != v) {
			rt.Fatalf("SiteID and %s id disagree on %q", name, v)
		}
	})
}

// TestIsBlankIsAllSpaceProp: IsBlank(s) iff every rune is ECMA-262 white space (the empty string included).
func TestIsBlankIsAllSpaceProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		s := propIDText().Draw(rt, "s")
		all := true
		for _, r := range s {
			if !IsSpace(r) {
				all = false
			}
		}
		if IsBlank(s) != all {
			rt.Fatalf("IsBlank(%q) = %t, every rune a space = %t", s, IsBlank(s), all)
		}
		if IsBlank(s+"x") || IsBlank("x"+s) {
			rt.Fatalf("a non-space rune must make %q non-blank", s)
		}
	})
}

// TestQuantityAndLineNoFloorProp: a quantity is valid exactly from 1 up, and reads back; a line number likewise.
func TestQuantityAndLineNoFloorProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		n := rapid.OneOf(rapid.Int64(), rapid.Int64Range(-3, 3)).Draw(rt, "n")
		q, err := NewQuantity(n)
		if (n >= 1) != (err == nil) || (err == nil && (q.Int64() != n || q.IsZero())) || (err != nil && !errors.Is(err, ErrQuantityBelowOne)) {
			rt.Fatalf("NewQuantity(%d) = %v, %v", n, q, err)
		}
		line := rapid.OneOf(rapid.Int32(), rapid.Int32Range(-3, 3)).Draw(rt, "line")
		ref, lerr := NewOrderLineRef(MustID("o"), line)
		if (line >= 1) != (lerr == nil) || (lerr == nil && ref.LineNo() != line) || (lerr != nil && !errors.Is(lerr, ErrLineNoBelowOne)) {
			rt.Fatalf("NewOrderLineRef(o, %d) = %v, %v", line, ref, lerr)
		}
	})
}

// FuzzParseWorkUnit: any text never panics ParseWorkUnit; an accepted one is a valid order id and a line >= 1, and
// re-parsing its canonical rendering gives the same reference.
func FuzzParseWorkUnit(f *testing.F) {
	for _, s := range []string{"ord-1-line-2", "a-line-b-line-3", "-line-1", "x-line-0", "x-line-", "x-line-+5", "x-line-007", " -line-1", "x\x00-line-1", "x-line-2147483648", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		ref, err := ParseWorkUnit(s)
		if err != nil {
			if !errors.Is(err, ErrInvalidWorkUnit) {
				t.Fatalf("ParseWorkUnit(%q) = %v, want ErrInvalidWorkUnit", s, err)
			}
			return
		}
		if ref.LineNo() < 1 || ref.OrderID().IsZero() {
			t.Fatalf("ParseWorkUnit(%q) accepted a bad reference %+v", s, ref)
		}
		again, err := ParseWorkUnit(ref.WorkUnit())
		if err != nil || again != ref {
			t.Fatalf("canonical form of %q does not round trip: %+v, %v", s, again, err)
		}
	})
}
