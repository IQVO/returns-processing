package returnauthorization

import (
	"errors"
	"testing"

	"pgregory.net/rapid"
)

// The lifecycle model of the RMA lives in rma_model_prop_test.go (TestRMAModelProp and its coverage twin).

// TestRestoreRejectsInconsistentSnapshotsProp: Restore refuses a snapshot whose rejection code does not match its
// status, whose version does not match decided-ness, or whose status is unknown; whatever it accepts snapshots back
// to itself.
func TestRestoreRejectsInconsistentSnapshotsProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		s := Snapshot{
			ID: "rma-1", OrderID: "ord-1", LineNo: 1, SKU: "S", Quantity: 1, SiteID: "WH", ReasonCode: "X",
			Status:        rapid.SampledFrom([]Status{StatusRequested, StatusAuthorized, StatusRejected, StatusReceived, StatusClosed, "", "WEIRD"}).Draw(rt, "status"),
			RejectionCode: rapid.SampledFrom([]RejectionCode{"", RejectOpenRMAExists, "BOGUS"}).Draw(rt, "code"),
			Version:       rapid.Int64Range(-1, 4).Draw(rt, "version"),
		}
		r, err := Restore(s)
		consistent := s.Status.Valid() &&
			(s.Status == StatusRejected) == (s.RejectionCode != "") &&
			(s.RejectionCode == "" || s.RejectionCode.Valid()) &&
			(s.Status == StatusRequested) == (s.Version == 0) && s.Version >= 0
		if consistent != (err == nil) {
			rt.Fatalf("Restore(%+v): err %v, consistent=%t", s, err, consistent)
		}
		if err == nil && r.Snapshot().Status != s.Status {
			rt.Fatalf("restored status %s, want %s", r.Snapshot().Status, s.Status)
		}
	})
}

// TestRejectionCodeForMapsEveryRejectionProp: the code published for an Authorize error is the one of its sentinel,
// whatever wrapping; a non-rejection maps to "".
func TestRejectionCodeForMapsEveryRejectionProp(t *testing.T) {
	pairs := map[error]RejectionCode{
		ErrLineNotManifested: RejectLineNotManifested, ErrWindowExpired: RejectReturnWindowExpired,
		ErrOpenRMAExists: RejectOpenRMAExists, ErrQuantityExceedsPolicy: RejectQuantityExceedsMax,
		ErrNoTimestamp: "", ErrTerminal: "", ErrInvalidMaxUnits: "",
	}
	rapid.Check(t, func(rt *rapid.T) {
		err := rapid.SampledFrom([]error{ErrLineNotManifested, ErrWindowExpired, ErrOpenRMAExists, ErrQuantityExceedsPolicy, ErrNoTimestamp, ErrTerminal, ErrInvalidMaxUnits}).Draw(rt, "err")
		wrapped := err
		for range rapid.IntRange(0, 3).Draw(rt, "wraps") {
			wrapped = errors.Join(errors.New("ctx"), wrapped)
		}
		if got := RejectionCodeFor(wrapped); got != pairs[err] {
			rt.Fatalf("RejectionCodeFor(%v) = %q, want %q", wrapped, got, pairs[err])
		}
	})
}
