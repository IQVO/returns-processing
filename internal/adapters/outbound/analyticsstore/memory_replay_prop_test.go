package analyticsstore

import (
	"context"
	"reflect"
	"strconv"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/returns-processing/internal/analytics/report"
)

var replayT0 = time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC)

// replayStream draws the analytics events of 1-3 receipts at two sites: each receipt opens with 1-3
// lines (some unexpected, raising their own event), each line may be inspected, decided (any outcome, policy
// version 1 or 2) and, when RESTOCK, staged. Descriptive values agree across a line's events (same sku, site
// and quantity), as the producer writes them; instants are drawn independently over four days, so the
// stream is in no particular order. (A short inspection, inspected < received, is order-dependent: PBT.md O5.)
func replayStream(rt *rapid.T) []report.Event {
	var evs []report.Event
	id := 0
	next := func() string { id++; return "evt-" + strconv.Itoa(id) }
	at := func(label string) time.Time {
		return replayT0.Add(time.Duration(rapid.IntRange(0, 4*24*60).Draw(rt, label)) * time.Minute)
	}
	for r := range rapid.IntRange(1, 3).Draw(rt, "receipts") {
		receipt := "rcpt-" + strconv.Itoa(r)
		site := rapid.SampledFrom([]string{"S1", "S2"}).Draw(rt, "site")
		opened := report.Event{Kind: report.KindReturnReceiptOpened, EventID: next(), At: at("openedAt"), SiteID: site, ReceiptID: receipt}
		for l := range rapid.IntRange(1, 3).Draw(rt, "lines") {
			no, qty := int32(l+1), rapid.Int64Range(1, 4).Draw(rt, "qty")
			ol := report.OpenedLine{LineNo: no, SKU: "SKU-" + strconv.Itoa(l), Quantity: qty, RMAID: "rma-1"}
			if rapid.IntRange(0, 3).Draw(rt, "unexpected") == 0 {
				ol.RMAID = ""
				evs = append(evs, report.Event{Kind: report.KindUnexpectedReturnReceived, EventID: next(), At: opened.At, SiteID: site, ReceiptID: receipt, LineNo: no, SKU: ol.SKU, Quantity: qty})
			}
			opened.Lines = append(opened.Lines, ol)
			evs = append(evs, replayLine(rt, next, at, receipt, site, ol)...)
		}
		evs = append(evs, opened)
	}
	return evs
}

func replayLine(rt *rapid.T, next func() string, at func(string) time.Time, receipt, site string, ol report.OpenedLine) []report.Event {
	if !rapid.Bool().Draw(rt, "inspected") {
		return nil
	}
	qty := ol.Quantity
	grade := rapid.SampledFrom([]string{"A", "B", "C", "SCRAP"}).Draw(rt, "grade")
	out := []report.Event{{Kind: report.KindReturnLineInspected, EventID: next(), At: at("inspectedAt"), ReceiptID: receipt, LineNo: ol.LineNo, SKU: ol.SKU, Quantity: qty, Grade: grade}}
	if !rapid.Bool().Draw(rt, "decided") {
		return out
	}
	disp := "disp-" + receipt + "-" + strconv.Itoa(int(ol.LineNo))
	outcome := rapid.SampledFrom([]string{"RESTOCK", "RESTOCK", "REFURBISH", "LIQUIDATE", "DISPOSE", "RTV"}).Draw(rt, "outcome")
	decided := at("decidedAt")
	out = append(out, report.Event{Kind: report.KindDispositionDecided, EventID: next(), At: decided, DispositionID: disp, ReceiptID: receipt,
		LineNo: ol.LineNo, SKU: ol.SKU, Quantity: qty, Grade: grade, Outcome: outcome, PolicyVersion: rapid.Int64Range(1, 2).Draw(rt, "policy")})
	if outcome == "RESTOCK" {
		out = append(out, report.Event{Kind: report.KindReturnLineStaged, EventID: next(), At: decided.Add(time.Minute), DispositionID: disp, ReceiptID: receipt,
			LineNo: ol.LineNo, SKU: ol.SKU, Quantity: qty, RMAID: ol.RMAID, SiteID: site})
	}
	if outcome == "RESTOCK" && rapid.Bool().Draw(rt, "restockOverride") {
		// an operator override to RESTOCK of the same line: its own decision and its own staging, at any
		// instant (an earlier one too: the projection keeps the earliest milestone, whatever arrives first)
		over, when := disp+"-o", at("overrideAt")
		out = append(out,
			report.Event{Kind: report.KindDispositionDecided, EventID: next(), At: when, DispositionID: over, ReceiptID: receipt,
				LineNo: ol.LineNo, SKU: ol.SKU, Quantity: qty, Grade: grade, Outcome: "RESTOCK", PolicyVersion: 1, Supersedes: disp, Reason: "operator"},
			report.Event{Kind: report.KindReturnLineStaged, EventID: next(), At: when, DispositionID: over, ReceiptID: receipt,
				LineNo: ol.LineNo, SKU: ol.SKU, Quantity: qty, RMAID: ol.RMAID, SiteID: site})
	}
	return out
}

// replayStagedPerDay is the reference for CycleTimeDays' StagedLines: per UTC day, the lines whose EARLIEST
// ReturnLineStaged instant falls on it, counted straight from the stream.
func replayStagedPerDay(evs []report.Event) map[time.Time]int {
	first := map[report.LineRef]time.Time{}
	for _, e := range evs {
		ref := report.LineRef{ReceiptID: e.ReceiptID, LineNo: e.LineNo}
		if t, ok := first[ref]; e.Kind == report.KindReturnLineStaged && (!ok || e.At.Before(t)) {
			first[ref] = e.At
		}
	}
	out := map[time.Time]int{}
	for _, t := range first {
		out[t.UTC().Truncate(24*time.Hour)]++
	}
	return out
}

// replayReports is everything the reader answers over the whole stream, per site scope.
type replayReports struct {
	Mix      map[string][]report.MixRow
	Recovery map[string][]report.RecoveryDay
	Cycle    map[string][]report.CycleDay
	Last     *time.Time
}

func readReplay(rt *rapid.T, m *Memory) replayReports {
	ctx := context.Background()
	r := report.Range{From: replayT0.Add(-24 * time.Hour), To: replayT0.Add(6 * 24 * time.Hour)}
	out := replayReports{Mix: map[string][]report.MixRow{}, Recovery: map[string][]report.RecoveryDay{}, Cycle: map[string][]report.CycleDay{}}
	for _, site := range []string{"", "S1", "S2"} {
		mix, err1 := m.DispositionMix(ctx, report.MixQuery{Range: r, SiteID: site})
		rec, err2 := m.ValueRecoveryDays(ctx, report.SiteQuery{Range: r, SiteID: site, Granularity: report.GranularityDay})
		cyc, err3 := m.CycleTimeDays(ctx, report.SiteQuery{Range: r, SiteID: site, Granularity: report.GranularityDay})
		if err1 != nil || err2 != nil || err3 != nil {
			rt.Fatalf("read: %v %v %v", err1, err2, err3)
		}
		out.Mix[site], out.Recovery[site], out.Cycle[site] = mix, rec, cyc
	}
	last, err := m.LastEventAt(ctx)
	if err != nil {
		rt.Fatalf("LastEventAt: %v", err)
	}
	out.Last = last
	return out
}

func applyAll(rt *rapid.T, m *Memory, evs []report.Event, wantApplied bool) {
	for _, e := range evs {
		applied, err := m.Apply(context.Background(), e)
		if err != nil || applied != wantApplied {
			rt.Fatalf("Apply(%s %s) = %t, %v; want applied=%t", e.Kind, e.EventID, applied, err, wantApplied)
		}
	}
}

// TestMemoryProjectionReplayProp (class C, replay + reference): for any stream whose descriptive values
// agree per line (RESTOCK overrides that stage a line a second time included), projecting it in any order
// gives the same reports (milestones keep the earliest instant, ADR "arrival order never matters"); the
// staged lines per day are those whose earliest staging falls on that day; and re-delivering every event
// (same CloudEvents id) is applied=false and changes no report.
func TestMemoryProjectionReplayProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		evs := replayStream(rt)
		inOrder := NewMemory()
		applyAll(rt, inOrder, evs, true)
		want := readReplay(rt, inOrder)
		staged := replayStagedPerDay(evs)
		for _, d := range want.Cycle[""] {
			if d.StagedLines != staged[d.Day] {
				rt.Fatalf("day %v: %d staged lines, the stream's earliest stagings say %d", d.Day, d.StagedLines, staged[d.Day])
			}
		}

		shuffled := NewMemory()
		applyAll(rt, shuffled, rapid.Permutation(evs).Draw(rt, "order"), true)
		if got := readReplay(rt, shuffled); !reflect.DeepEqual(got, want) {
			rt.Fatalf("another arrival order changed the reports:\n%+v\nvs\n%+v", got, want)
		}
		applyAll(rt, shuffled, rapid.Permutation(evs).Draw(rt, "redelivery"), false)
		if got := readReplay(rt, shuffled); !reflect.DeepEqual(got, want) {
			rt.Fatalf("a redelivery changed the reports:\n%+v\nvs\n%+v", got, want)
		}
	})
}
