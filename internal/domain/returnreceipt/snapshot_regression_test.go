package returnreceipt

import (
	"testing"
	"time"

	"github.com/claudioed/returns-processing/internal/domain/shared"
)

// Regressions found by TestReceiptModelProp (shrunk counterexamples): a one-line receipt, the line graded,
// then a repository round trip.

func gradedOneLine(t *testing.T) *Receipt {
	t.Helper()
	l, err := UnexpectedLine(1, "SKU-0", 1)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Open(OpenInput{ReceiptID: "rcpt-0", SiteID: "WH1", Lines: []Line{l}, At: snapAt})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Inspect(1, shared.GradeA, 1, []string{"SCUFFED"}, snapAt); err != nil {
		t.Fatal(err)
	}
	return r
}

// TestRestoreNormalisesInspectedAtToUTC: a database hands instants back in its own zone; Restore stores the
// line's inspection instant in UTC, like OpenedAt and like Inspect itself (it kept the zone).
func TestRestoreNormalisesInspectedAtToUTC(t *testing.T) {
	r := gradedOneLine(t)
	want := r.Snapshot()
	zoned := r.Snapshot()
	zoned.OpenedAt = zoned.OpenedAt.In(time.FixedZone("BRT", -3*60*60))
	zoned.Lines[0].InspectedAt = zoned.Lines[0].InspectedAt.In(time.FixedZone("BRT", -3*60*60))
	back, err := Restore(zoned)
	if err != nil {
		t.Fatal(err)
	}
	if got := back.Snapshot().Lines[0].InspectedAt; got != want.Lines[0].InspectedAt || got.Location() != time.UTC {
		t.Fatalf("restored InspectedAt %v, want %v in UTC", got, want.Lines[0].InspectedAt)
	}
}

// TestSnapshotAndRestoreDoNotShareReasonCodes: a Snapshot is the caller's copy, and a restored receipt owns
// its reason codes; editing either slice never reaches the aggregate (both shared the backing array).
func TestSnapshotAndRestoreDoNotShareReasonCodes(t *testing.T) {
	r := gradedOneLine(t)
	r.Snapshot().Lines[0].ReasonCodes[0] = "EDITED"
	if got := r.Lines()[0].ReasonCodes(); got[0] != "SCUFFED" {
		t.Fatalf("editing a Snapshot changed the receipt: %v", got)
	}
	s := r.Snapshot()
	back, err := Restore(s)
	if err != nil {
		t.Fatal(err)
	}
	s.Lines[0].ReasonCodes[0] = "EDITED"
	if got := back.Lines()[0].ReasonCodes(); got[0] != "SCUFFED" {
		t.Fatalf("editing the restored snapshot changed the receipt: %v", got)
	}
}
