package disposition

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/returns-processing/internal/domain/shared"
)

var propOutcomes = []Outcome{OutcomeRestock, OutcomeRefurbish, OutcomeLiquidate, OutcomeDispose, OutcomeRTV}

// propPolicy draws a total policy table: a "*" default per grade plus a few class-specific rows.
func propPolicy() *rapid.Generator[*DispositionPolicy] {
	return rapid.Custom(func(rt *rapid.T) *DispositionPolicy {
		outcome := func(label string) Outcome { return rapid.SampledFrom(propOutcomes).Draw(rt, label) }
		var rules []Rule
		for _, g := range shared.Grades {
			rules = append(rules, Rule{Grade: g, ProductClass: AnyProductClass, Outcome: outcome("default")})
			for _, class := range []string{"Hazmat", "Standard"} {
				if rapid.Bool().Draw(rt, "specific") {
					rules = append(rules, Rule{Grade: g, ProductClass: class, Outcome: outcome("specific")})
				}
			}
		}
		p, err := Declare(PolicyInput{
			Version: rapid.Int64Range(1, 50).Draw(rt, "version"), ReturnWindowDays: 30, MaxUnitsPerLine: 10,
			VetoOutcome: rapid.SampledFrom(append([]Outcome{""}, propOutcomes...)).Draw(rt, "veto"),
			Rules:       rules, DeclaredAt: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC),
		})
		if err != nil {
			rt.Fatalf("generated policy refused: %v", err)
		}
		return p
	})
}

func propClassification() *rapid.Generator[Classification] {
	return rapid.Custom(func(rt *rapid.T) Classification {
		return Classification{
			SKU:            "SKU-1",
			ProductClass:   rapid.SampledFrom([]string{"", "Hazmat", "Standard", "Other"}).Draw(rt, "class"),
			Hazmat:         rapid.Bool().Draw(rt, "hazmat"),
			DoTHazardClass: rapid.IntRange(-1, 9).Draw(rt, "dot"),
			Forces:         rapid.SampledFrom(append([]Outcome{""}, propOutcomes...)).Draw(rt, "forces"),
			Classified:     rapid.Bool().Draw(rt, "classified"),
		}
	})
}

// propExpected is the ADR 0002 decision rule written out independently of Decide: a forced outcome wins unless it
// is DISPOSE (a guardrail, not an outcome), else the table's exact (grade, class) row, else its "*" row; a
// RESTOCK is demoted to the veto outcome for grade below B, a DISPOSE-forced SKU, or hazmat without a DOT rating.
func propExpected(p *DispositionPolicy, g shared.Grade, c Classification) Outcome {
	out := c.Forces
	if out == "" || out == OutcomeDispose {
		out = propTableOutcome(p, g, c.ProductClass)
	}
	gradeOK := g == shared.GradeA || g == shared.GradeB
	if out == OutcomeRestock && (!gradeOK || c.Forces == OutcomeDispose || (c.Hazmat && c.DoTHazardClass <= 0)) {
		return p.VetoOutcome()
	}
	return out
}

// propTableOutcome is the policy table lookup: the exact (grade, class) row, else the grade's "*" row.
func propTableOutcome(p *DispositionPolicy, g shared.Grade, class string) Outcome {
	exact, def := Outcome(""), Outcome("")
	for _, r := range p.Rules() {
		switch {
		case r.Grade != g:
		case r.ProductClass == class:
			exact = r.Outcome
		case r.ProductClass == AnyProductClass:
			def = r.Outcome
		}
	}
	if exact != "" {
		return exact
	}
	return def
}

// TestDecideMatchesTheDocumentedRuleProp: Decide is total and deterministic over (grade x classification x policy)
// and equals the documented rule; and whatever the table says, a RESTOCK never reaches a grade below B, a
// DISPOSE-classified SKU or an unrated hazmat SKU unless the veto outcome itself is RESTOCK.
func TestDecideMatchesTheDocumentedRuleProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		p := propPolicy().Draw(rt, "policy")
		c := propClassification().Draw(rt, "class")
		g := rapid.SampledFrom(shared.Grades).Draw(rt, "grade")
		got, err := Decide(g, c, p)
		if err != nil {
			rt.Fatalf("Decide(%s, %+v): %v", g, c, err)
		}
		if again, _ := Decide(g, c, p); again != got {
			rt.Fatalf("Decide is not deterministic: %s then %s", got, again)
		}
		if want := propExpected(p, g, c); got != want {
			rt.Fatalf("Decide(%s, %+v) = %s, documented rule says %s (policy %+v)", g, c, got, want, p.Snapshot())
		}
		vetoed := (g != shared.GradeA && g != shared.GradeB) || c.Forces == OutcomeDispose || (c.Hazmat && c.DoTHazardClass <= 0)
		if got == OutcomeRestock && vetoed && p.VetoOutcome() != OutcomeRestock {
			rt.Fatalf("RESTOCK escaped the guardrails: grade %s class %+v", g, c)
		}
	})
}

// TestDecideRefusesBadInputsProp: an unknown grade, a missing policy and an unknown forced outcome are refused with
// their own sentinel, in that order.
func TestDecideRefusesBadInputsProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		p := propPolicy().Draw(rt, "policy")
		c := propClassification().Draw(rt, "class")
		grade := rapid.SampledFrom([]shared.Grade{shared.GradeA, shared.GradeScrap, "", "a", "Z"}).Draw(rt, "grade")
		if rapid.Bool().Draw(rt, "bogusForce") {
			c.Forces = "BOGUS"
		}
		useNil := rapid.Bool().Draw(rt, "nilPolicy")
		pol := p
		if useNil {
			pol = nil
		}
		var want error
		switch {
		case !grade.Valid():
			want = ErrInvalidGrade
		case useNil:
			want = ErrNoPolicy
		case c.Forces == "BOGUS":
			want = ErrInvalidForcedOutcome
		}
		_, err := Decide(grade, c, pol)
		if !errors.Is(err, want) && (want != nil || err != nil) {
			rt.Fatalf("Decide(%q, forces %q, nil policy %t) = %v, want %v", grade, c.Forces, useNil, err, want)
		}
	})
}

func propDecision(rt *rapid.T) LineDecision {
	return LineDecision{
		DispositionID: "disp-1", ReceiptID: "rcpt-1", LineNo: rapid.Int32Range(1, 9).Draw(rt, "line"), SKU: "SKU-1",
		Quantity: rapid.Int64Range(1, 9).Draw(rt, "qty"), Grade: rapid.SampledFrom(shared.Grades).Draw(rt, "grade"),
		Classification: propClassification().Draw(rt, "class"), Policy: propPolicy().Draw(rt, "policy"), SiteID: "WH1",
		RMAID:      rapid.SampledFrom([]string{"", "rma-1"}).Draw(rt, "rma"),
		ReceivedAt: time.Date(2026, 10, 22, 14, 0, 0, 0, time.UTC), DecidedAt: time.Date(2026, 10, 22, 15, 0, 0, 0, time.UTC),
	}
}

func propEventNames(d *Disposition) []string {
	var names []string
	for _, e := range d.DomainEvents() {
		names = append(names, e.EventName())
	}
	return names
}

// TestDecisionRaisesStagingOncePerRestockProp: a decision raises DispositionDecided, plus exactly one
// ReturnLineStaged iff the outcome is RESTOCK; staging a second time or staging a non-RESTOCK is refused and raises
// nothing; the recorded policy version is the one used, and the snapshot restores.
func TestDecisionRaisesStagingOncePerRestockProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		in := propDecision(rt)
		d, err := DecideForLine(in)
		if err != nil {
			rt.Fatalf("DecideForLine: %v", err)
		}
		restock := d.Outcome() == OutcomeRestock
		want := []string{"DispositionDecided"}
		if restock {
			want = append(want, "ReturnLineStaged")
		}
		if !reflect.DeepEqual(propEventNames(d), want) || d.Staged() != restock {
			rt.Fatalf("outcome %s: events %v staged %t, want %v", d.Outcome(), propEventNames(d), d.Staged(), want)
		}
		wantErr := ErrAlreadyStaged
		if !restock {
			wantErr = ErrNotRestock
		}
		if err := d.Stage(); !errors.Is(err, wantErr) || len(d.DomainEvents()) != len(want) {
			rt.Fatalf("second Stage: %v, %d events", err, len(d.DomainEvents()))
		}
		if d.PolicyVersion() != in.Policy.Version() || d.Grade() != in.Grade || d.Quantity() != in.Quantity {
			rt.Fatalf("decision lost its inputs: %+v", d.Snapshot())
		}
		back, err := Restore(d.Snapshot())
		if err != nil || !reflect.DeepEqual(back.Snapshot(), d.Snapshot()) {
			rt.Fatalf("snapshot round trip: %v", err)
		}
	})
}

// TestOverrideSupersedesWithoutMutatingProp: an override is a NEW disposition that names the original, keeps its
// line, grade, quantity and policy version, carries the reason and the chosen outcome, and leaves the original
// byte-for-byte untouched; a blank reason, unknown outcome or zero instant is refused and nothing is created.
func TestOverrideSupersedesWithoutMutatingProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		d, err := DecideForLine(propDecision(rt))
		if err != nil {
			rt.Fatalf("DecideForLine: %v", err)
		}
		before, evBefore := d.Snapshot(), len(d.DomainEvents())
		in := OverrideInput{
			NewDispositionID: "disp-2",
			Outcome:          rapid.SampledFrom(append(slices.Clone(propOutcomes), "BOGUS")).Draw(rt, "outcome"),
			Reason:           rapid.SampledFrom([]string{"customer goodwill", "", "  \t", "\ufeff"}).Draw(rt, "reason"),
			DecidedAt:        rapid.SampledFrom([]time.Time{{}, time.Date(2026, 10, 23, 9, 0, 0, 0, time.UTC)}).Draw(rt, "at"),
		}
		over, err := d.Override(in)
		if !reflect.DeepEqual(before, d.Snapshot()) || len(d.DomainEvents()) != evBefore {
			rt.Fatalf("Override mutated the original")
		}
		if want := propWantOverrideErr(in); want != nil {
			if !errors.Is(err, want) || over != nil {
				rt.Fatalf("Override(%+v) = %v, %v, want %v", in, over, err, want)
			}
			return
		}
		if err != nil {
			rt.Fatalf("Override(%+v): %v", in, err)
		}
		propCheckOverride(rt, d, over, in)
	})
}

func propWantOverrideErr(in OverrideInput) error {
	switch {
	case shared.IsBlank(in.Reason):
		return ErrOverrideReasonRequired
	case !in.Outcome.Valid():
		return ErrInvalidPolicy
	case in.DecidedAt.IsZero():
		return ErrNoTimestamp
	}
	return nil
}

func propCheckOverride(rt *rapid.T, d, over *Disposition, in OverrideInput) {
	rt.Helper()
	if over.Supersedes() != d.ID() || over.ID() == d.ID() || over.Reason() != in.Reason || over.Outcome() != in.Outcome || over.Staged() {
		rt.Fatalf("override %+v does not name or explain %+v", over.Snapshot(), d.Snapshot())
	}
	if over.PolicyVersion() != d.PolicyVersion() || over.Grade() != d.Grade() || over.Quantity() != d.Quantity() ||
		over.LineNo() != d.LineNo() || over.ReceiptID() != d.ReceiptID() {
		rt.Fatalf("override %+v does not keep the line of %+v", over.Snapshot(), d.Snapshot())
	}
	if names := propEventNames(over); !reflect.DeepEqual(names, []string{"DispositionDecided"}) {
		rt.Fatalf("an override raises only its decision until staged, got %v", names)
	}
}

// TestPolicyDeclareRestoreRoundTripProp: a declared policy snapshots and restores to itself, keeps its rules in
// declaration order, and WindowEndsFrom is monotonic in the instant and never earlier than it.
func TestPolicyDeclareRestoreRoundTripProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		p := propPolicy().Draw(rt, "policy")
		back, err := RestorePolicy(p.Snapshot())
		if err != nil || !reflect.DeepEqual(back.Snapshot(), p.Snapshot()) {
			rt.Fatalf("policy round trip: %v", err)
		}
		a := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(rapid.Int64Range(0, 1e9).Draw(rt, "a")) * time.Second)
		b := a.Add(time.Duration(rapid.Int64Range(0, 1e7).Draw(rt, "d")) * time.Second)
		if p.WindowEndsFrom(a).Before(a) || p.WindowEndsFrom(b).Before(p.WindowEndsFrom(a)) {
			rt.Fatalf("WindowEndsFrom is not monotonic: %v %v", p.WindowEndsFrom(a), p.WindowEndsFrom(b))
		}
	})
}

// TestDeclareRefusesNonTotalOrDuplicateTablesProp: removing the "*" row of any grade makes the policy not total,
// repeating any row makes it a duplicate.
func TestDeclareRefusesNonTotalOrDuplicateTablesProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		rules := propPolicy().Draw(rt, "policy").Rules()
		in := PolicyInput{Version: 1, ReturnWindowDays: 1, MaxUnitsPerLine: 1, DeclaredAt: time.Unix(1, 0)}
		if rapid.Bool().Draw(rt, "drop") {
			g := rapid.SampledFrom(shared.Grades).Draw(rt, "grade")
			var kept []Rule
			for _, r := range rules {
				if r.Grade != g || r.ProductClass != AnyProductClass {
					kept = append(kept, r)
				}
			}
			in.Rules = kept
			if _, err := Declare(in); !errors.Is(err, ErrPolicyNotTotal) {
				rt.Fatalf("without the %s default: %v, want ErrPolicyNotTotal", g, err)
			}
			return
		}
		in.Rules = append(slices.Clone(rules), rules[rapid.IntRange(0, len(rules)-1).Draw(rt, "dup")])
		if _, err := Declare(in); !errors.Is(err, ErrDuplicateRule) {
			rt.Fatalf("with a repeated row: %v, want ErrDuplicateRule", err)
		}
	})
}
