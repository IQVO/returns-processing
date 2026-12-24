package returnreceipt

import (
	"testing"
	"time"

	"pgregory.net/rapid"
)

var propAt = time.Date(2026, 10, 22, 14, 5, 0, 0, time.UTC)

// The inspection model of the receipt lives in receipt_model_prop_test.go (TestReceiptModelProp and its
// coverage twin).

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
