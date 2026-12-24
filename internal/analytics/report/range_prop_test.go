package report

import (
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"
)

var propRangeT0 = time.Date(2026, 10, 20, 13, 45, 0, 0, time.UTC)

// propInstant draws an instant around propRangeT0 (within about 400 days either way, so both sides of the
// 366-day cap are drawn) in UTC or in a fixed zone.
func propInstant(rt *rapid.T, label string) time.Time {
	t := propRangeT0.Add(time.Duration(rapid.Int64Range(-400*24*60, 400*24*60).Draw(rt, label)) * time.Minute)
	if rapid.Bool().Draw(rt, label+"Zoned") {
		return t.In(time.FixedZone("X", rapid.IntRange(-12, 14).Draw(rt, label+"Off")*3600))
	}
	return t
}

// TestDayWindowsPartitionTheRangeProp (invariants + postcondition): the day windows of any non-empty range
// are contiguous, start at From, end at To, each lies inside its own UTC day and starts at that day's
// midnight unless it is the first, and there is one per UTC calendar day the range touches.
func TestDayWindowsPartitionTheRangeProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		from := propInstant(rt, "from")
		to := from.Add(time.Duration(rapid.Int64Range(-60, 20*24*60).Draw(rt, "span")) * time.Minute)
		ws := DayWindows(Range{From: from, To: to})
		if !from.Before(to) {
			if ws != nil {
				rt.Fatalf("empty range %v..%v gave %d windows", from, to, len(ws))
			}
			return
		}
		fu, tu := from.UTC(), to.UTC()
		days := 0
		for d := time.Date(fu.Year(), fu.Month(), fu.Day(), 0, 0, 0, 0, time.UTC); d.Before(tu); d = d.Add(24 * time.Hour) {
			days++
		}
		if len(ws) != days || !ws[0].From.Equal(fu) || !ws[len(ws)-1].To.Equal(tu) {
			rt.Fatalf("%d windows for %d days, %v..%v", len(ws), days, ws[0].From, ws[len(ws)-1].To)
		}
		propCheckWindows(rt, ws)
	})
}

// propCheckWindows: each window lies inside its own UTC day, and each one after the first starts where the
// previous ended, at the next day's midnight.
func propCheckWindows(rt *rapid.T, ws []DayWindow) {
	for i, w := range ws {
		if w.Day.Hour() != 0 || w.Day.Minute() != 0 || w.Day.Location() != time.UTC || !w.From.Before(w.To) ||
			w.From.Before(w.Day) || w.To.After(w.Day.Add(24*time.Hour)) {
			rt.Fatalf("window %d is not inside its UTC day: %+v", i, w)
		}
		if i > 0 && (!w.From.Equal(ws[i-1].To) || !w.Day.Equal(ws[i-1].Day.Add(24*time.Hour)) || !w.From.Equal(w.Day)) {
			rt.Fatalf("window %d does not follow window %d: %+v after %+v", i, i-1, w, ws[i-1])
		}
	}
}

// TestParseRangeProp (postconditions + boundaries): for any from/to (each given or omitted, in any zone),
// ParseRange either returns a UTC range with From < To no longer than MaxWindow, whose omitted bounds are
// the documented defaults, or exactly the documented refusal; the 366-day boundary is accepted and one
// second more is refused.
func TestParseRangeProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		now := propInstant(rt, "now")
		from, to := propInstant(rt, "from"), propInstant(rt, "to")
		switch rapid.IntRange(0, 3).Draw(rt, "edge") {
		case 0:
			to = from.Add(MaxWindow())
		case 1:
			to = from.Add(MaxWindow() + time.Second)
		case 2:
			to = from
		}
		fromRaw, toRaw := from.Format(time.RFC3339), to.Format(time.RFC3339)
		wantFrom, wantTo := from.UTC(), to.UTC()
		if rapid.IntRange(0, 3).Draw(rt, "omitTo") == 0 {
			toRaw, wantTo = "", now.UTC()
		}
		if rapid.IntRange(0, 3).Draw(rt, "omitFrom") == 0 {
			fromRaw, wantFrom = "", wantTo.Add(-30*24*time.Hour)
		}
		var want error
		switch {
		case !wantFrom.Before(wantTo):
			want = ErrEmptyRange
		case wantTo.Sub(wantFrom) > 366*24*time.Hour:
			want = ErrRangeTooLarge
		}
		got, err := ParseRange(fromRaw, toRaw, now)
		if !errors.Is(err, want) || (want == nil && err != nil) {
			rt.Fatalf("ParseRange(%q, %q, %v): err %v, want %v", fromRaw, toRaw, now, err, want)
		}
		if want == nil && (got.From != wantFrom || got.To != wantTo) {
			rt.Fatalf("ParseRange(%q, %q, %v) = %v..%v, want %v..%v", fromRaw, toRaw, now, got.From, got.To, wantFrom, wantTo)
		}
	})
}

// propNaivePercentile is a deliberately plain reference: the p-quantile of the sorted sample by the
// closest-ranks definition, computed with explicit rank arithmetic on an index list.
func propNaivePercentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	pos := p * float64(len(sorted)-1)
	below := math.Floor(pos)
	i := int(below)
	if i+1 >= len(sorted) || pos == below {
		return sorted[i]
	}
	return sorted[i]*(1-(pos-below)) + sorted[i+1]*(pos-below)
}

// TestPercentileAndTimingProp (reference oracle + metamorphic): Percentile agrees with the plain
// reference, stays within [min, max], is monotone in p and returns min at 0 and max at 1; TimingOf does not
// depend on the order of its input, does not reorder it, and counts it.
func TestPercentileAndTimingProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		xs := rapid.SliceOfN(rapid.Float64Range(0, 1e6), 1, 30).Draw(rt, "xs")
		sorted := slices.Clone(xs)
		slices.Sort(sorted)
		p, q := rapid.Float64Range(0, 1).Draw(rt, "p"), rapid.Float64Range(0, 1).Draw(rt, "q")
		if p > q {
			p, q = q, p
		}
		got := Percentile(sorted, p)
		if want := propNaivePercentile(sorted, p); math.Abs(got-want) > 1e-6*math.Max(1, math.Abs(want)) {
			rt.Fatalf("Percentile(%v, %v) = %v, reference %v", sorted, p, got, want)
		}
		if got < sorted[0] || got > sorted[len(sorted)-1] || Percentile(sorted, q) < got-1e-9 {
			rt.Fatalf("Percentile out of bounds or not monotone: p=%v -> %v, q=%v -> %v over %v", p, got, q, Percentile(sorted, q), sorted)
		}
		if Percentile(sorted, 0) != sorted[0] || Percentile(sorted, 1) != sorted[len(sorted)-1] {
			rt.Fatalf("Percentile ends: %v %v over %v", Percentile(sorted, 0), Percentile(sorted, 1), sorted)
		}
		before := slices.Clone(xs)
		a, b := TimingOf(xs), TimingOf(rapid.Permutation(xs).Draw(rt, "perm"))
		if !slices.Equal(xs, before) || a.Count != len(xs) || *a.P50 != *b.P50 || *a.P95 != *b.P95 || *a.P50 != Percentile(sorted, 0.5) {
			rt.Fatalf("TimingOf(%v) = %+v, permuted %+v", xs, a, b)
		}
	})
}

// FuzzParseRange: any from/to text never panics ParseRange; an accepted range is UTC, non-empty and at most
// MaxWindow long; every refusal is one of the four documented sentinels. ParseGranularity accepts exactly
// "" and "day".
func FuzzParseRange(f *testing.F) {
	f.Add("2026-10-01T00:00:00Z", "2026-10-31T00:00:00Z", "day")
	f.Add("", "", "")
	f.Add("2026-10-01T00:00:00+05:00", "", "week")
	f.Add("2025-01-01T00:00:00Z", "2026-01-02T00:00:01Z", "DAY")
	f.Add("not-a-time", "2026-10-31T00:00:00Z", "\x00")
	now := time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC)
	f.Fuzz(func(t *testing.T, fromRaw, toRaw, gran string) {
		r, err := ParseRange(fromRaw, toRaw, now)
		switch {
		case err == nil:
			if r.From.Location() != time.UTC || r.To.Location() != time.UTC || !r.From.Before(r.To) || r.To.Sub(r.From) > MaxWindow() {
				t.Fatalf("ParseRange(%q, %q) accepted %v..%v", fromRaw, toRaw, r.From, r.To)
			}
		case !errors.Is(err, ErrInvalidFrom) && !errors.Is(err, ErrInvalidTo) && !errors.Is(err, ErrEmptyRange) && !errors.Is(err, ErrRangeTooLarge):
			t.Fatalf("ParseRange(%q, %q): undocumented error %v", fromRaw, toRaw, err)
		}
		propCheckGranularity(t, gran)
	})
}

func propCheckGranularity(t *testing.T, gran string) {
	t.Helper()
	g, err := ParseGranularity(gran)
	if (gran == "" || gran == "day") != (err == nil) || (err == nil && g != GranularityDay) || (err != nil && !errors.Is(err, ErrInvalidGranularity)) {
		t.Fatalf("ParseGranularity(%q) = %q, %v", gran, g, err)
	}
}
