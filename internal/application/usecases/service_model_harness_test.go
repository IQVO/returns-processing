package usecases_test

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/returns-processing/internal/adapters/outbound/memory"
	"github.com/claudioed/returns-processing/internal/application/usecases"
	"github.com/claudioed/returns-processing/internal/application/views"
	"github.com/claudioed/returns-processing/internal/domain/disposition"
	"github.com/claudioed/returns-processing/internal/domain/returnauthorization"
	"github.com/claudioed/returns-processing/internal/domain/shared"
)

// svcT0 is the service model's clock (fixed: the 30-day window never runs out inside one run).
var svcT0 = time.Date(2026, 10, 24, 10, 0, 0, 0, time.UTC)

// svcType is the full CloudEvents type of ADR 0004, spelled out: com.warehouse.wms.returns-processing.<entity>.<EventName>.
func svcType(entity, name string) string {
	return "com.warehouse.wms.returns-processing." + entity + "." + name
}

// svcOrderLine is one order line the local copies may know.
type svcOrderLine struct {
	order      string
	line       int32
	sku        string // "" = not allocated
	manifested bool
}

// svcLines is the world: two shipped lines (a plain and an unrated-hazmat sku), one allocated but never
// manifested, one the allocations copy never saw.
var svcLines = []svcOrderLine{
	{order: "ord-1", line: 1, sku: "sku-1", manifested: true},
	{order: "ord-1", line: 2, sku: "sku-2", manifested: true},
	{order: "ord-3", line: 1, sku: "sku-1"},
	{order: "ord-4", line: 1},
}

// svcAnswers is the hand-written decision of the model policy (A restocks, B refurbishes, C liquidates,
// SCRAP disposes, veto DISPOSE) per sku and grade: sku-2 is hazmat without a DOT rating, so its RESTOCK is
// vetoed; sku-9 is unknown to the product copy and takes the table.
var svcAnswers = map[string]map[shared.Grade]disposition.Outcome{
	"sku-1": {shared.GradeA: disposition.OutcomeRestock, shared.GradeB: disposition.OutcomeRefurbish, shared.GradeC: disposition.OutcomeLiquidate, shared.GradeScrap: disposition.OutcomeDispose},
	"sku-2": {shared.GradeA: disposition.OutcomeDispose, shared.GradeB: disposition.OutcomeRefurbish, shared.GradeC: disposition.OutcomeLiquidate, shared.GradeScrap: disposition.OutcomeDispose},
	"sku-9": {shared.GradeA: disposition.OutcomeRestock, shared.GradeB: disposition.OutcomeRefurbish, shared.GradeC: disposition.OutcomeLiquidate, shared.GradeScrap: disposition.OutcomeDispose},
}

type svcRMA struct {
	id     string
	line   int // index into svcLines
	qty    int64
	status returnauthorization.Status
}

type svcRLine struct {
	no        int32
	sku       string
	qty       int64
	rma       string // "" = UNEXPECTED
	inspected bool
}

type svcReceipt struct {
	id    string
	lines []svcRLine
}

type svcDisp struct {
	id, receipt, supersedes string
	line                    int32
	outcome                 disposition.Outcome
	staged                  bool
}

// svcWorld is every use case over the memory doubles, wired the way cmd/ wires them (the ADR 0014 RMA seam
// on), with the wire publisher in place of the outbox.
type svcWorld struct {
	rmas      *memory.RMAs
	receipts  *memory.Receipts
	disps     *memory.Dispositions
	wire      *wirePublisher
	authorize *usecases.AuthorizeReturn
	open      *usecases.OpenReturnReceipt
	inspect   *usecases.InspectReturnLine
	override  *usecases.OverrideDisposition
}

func newSvcWorld(rt *rapid.T) *svcWorld {
	ctx := context.Background()
	w := &svcWorld{rmas: memory.NewRMAs(), receipts: memory.NewReceipts(), disps: memory.NewDispositions(), wire: newWirePublisher()}
	policies, allocated, manifested, products := memory.NewPolicies(), memory.NewAllocatedLines(), memory.NewManifestedUnits(), memory.NewProductClasses()
	ids, clock := memory.NewIDGen(), memory.Clock{T: svcT0}
	var rules []disposition.Rule
	for g, o := range svcAnswers["sku-1"] {
		rules = append(rules, disposition.Rule{Grade: g, ProductClass: disposition.AnyProductClass, Outcome: o})
	}
	if _, err := (&usecases.DeclareDispositionPolicy{Policies: policies, Clock: clock}).Execute(ctx, usecases.PolicyDeclaration{
		Version: 1, ReturnWindowDays: 30, MaxUnitsPerLine: 5, Rules: rules,
	}); err != nil {
		rt.Fatalf("declare policy: %v", err)
	}
	for _, l := range svcLines {
		if l.sku != "" {
			allocated.Put(l.order, l.line, views.AllocatedLine{SKU: l.sku})
		}
		if l.manifested {
			manifested.PutByOrderLine(l.order, l.line, views.ManifestedUnit{PackageID: "pkg-" + l.order, ManifestedAt: svcT0})
		}
	}
	products.Put("sku-1", views.ProductClass{Tags: []string{"class:Standard"}, TemperatureClass: "AMBIENT", Version: 1})
	products.Put("sku-2", views.ProductClass{Tags: []string{"hazmat"}, TemperatureClass: "AMBIENT", Version: 1})
	w.authorize = &usecases.AuthorizeReturn{RMAs: w.rmas, Policies: policies, Allocated: allocated, Manifested: manifested, Events: w.wire, IDs: ids, Clock: clock}
	w.open = &usecases.OpenReturnReceipt{Receipts: w.receipts, Events: w.wire, IDs: ids, Clock: clock, RMAs: w.rmas}
	w.inspect = &usecases.InspectReturnLine{Receipts: w.receipts, Dispositions: w.disps, Policies: policies, Products: products, Events: w.wire, IDs: ids, Clock: clock, RMAs: w.rmas}
	w.override = &usecases.OverrideDisposition{Dispositions: w.disps, Events: w.wire, IDs: ids, Clock: clock}
	return w
}

// svcModel is what the service should hold and have published, from the commands alone. seen holds every
// id the service minted, so a new id is provably fresh (the service mints ids before it validates, so a
// counter would be wrong).
type svcModel struct {
	rmas     []*svcRMA
	receipts []*svcReceipt
	disps    []*svcDisp
	events   []wireEvent
	seen     map[string]bool
}

func (m *svcModel) openRMAOn(line int) bool {
	for _, r := range m.rmas {
		if r.line == line && r.status != returnauthorization.StatusRejected && r.status != returnauthorization.StatusClosed {
			return true
		}
	}
	return false
}

func (m *svcModel) rma(id string) *svcRMA {
	for _, r := range m.rmas {
		if r.id == id {
			return r
		}
	}
	return nil
}

// advanceRMAs moves every model RMA named by matched lines from `from` to `to`, in id order, appending the
// fact each move publishes (ADR 0014).
func (m *svcModel) advanceRMAs(lines []svcRLine, from, to returnauthorization.Status, event string) {
	var ids []string
	named := map[string]bool{}
	for _, l := range lines {
		if l.rma != "" && !named[l.rma] {
			named[l.rma] = true
			ids = append(ids, l.rma)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		if r := m.rma(id); r != nil && r.status == from {
			r.status = to
			m.events = append(m.events, wireEvent{Type: svcType("returnauthorization", event), Subject: id})
		}
	}
}

// fresh asserts id is new and records it.
func (m *svcModel) fresh(rt *rapid.T, id string) {
	if id == "" || m.seen[id] {
		rt.Fatalf("minted id %q is empty or reused", id)
	}
	m.seen[id] = true
}

// svcCheck: the repositories hold exactly the model's aggregates (status, gradings, decisions), the open
// RMA query agrees, and the wire carries exactly the model's CloudEvents in order.
func svcCheck(rt *rapid.T, w *svcWorld, m *svcModel) {
	svcCheckRMAs(rt, w, m)
	svcCheckReceipts(rt, w, m)
	for _, d := range m.disps {
		got, err := w.disps.FindByID(context.Background(), d.id)
		if err != nil || got.Outcome() != d.outcome || got.Supersedes() != d.supersedes || got.Staged() != d.staged || got.LineNo() != d.line || got.ReceiptID() != d.receipt {
			rt.Fatalf("disposition %s in the repo: %v %v, model %+v", d.id, got, err, d)
		}
	}
	events, failures := w.wire.snapshot()
	if len(failures) > 0 {
		rt.Fatalf("wire failures: %v", failures)
	}
	if len(events)+len(m.events) > 0 && !reflect.DeepEqual(events, m.events) {
		rt.Fatalf("wire events\n%v\nmodel says\n%v", events, m.events)
	}
}

func svcCheckRMAs(rt *rapid.T, w *svcWorld, m *svcModel) {
	ctx := context.Background()
	for _, r := range m.rmas {
		got, err := w.rmas.FindByID(ctx, r.id)
		if err != nil || got.Status() != r.status || got.Quantity() != r.qty || got.SKU() != svcLines[r.line].sku {
			rt.Fatalf("rma %s in the repo: %v %v, model %+v", r.id, got, err, r)
		}
	}
	for i, l := range svcLines {
		_, err := w.rmas.FindOpenByOrderLine(ctx, l.order, l.line)
		if (err == nil) != m.openRMAOn(i) {
			rt.Fatalf("open RMA on %s/%d: %v, model %t", l.order, l.line, err, m.openRMAOn(i))
		}
	}
}

func svcCheckReceipts(rt *rapid.T, w *svcWorld, m *svcModel) {
	for _, r := range m.receipts {
		got, err := w.receipts.FindByID(context.Background(), r.id)
		if err != nil || len(got.Lines()) != len(r.lines) {
			rt.Fatalf("receipt %s in the repo: %v", r.id, err)
		}
		for i, l := range got.Lines() {
			if l.LineNo() != r.lines[i].no || l.Inspected() != r.lines[i].inspected || l.RMAID() != r.lines[i].rma {
				rt.Fatalf("receipt %s line %d: %+v, model %+v", r.id, l.LineNo(), l, r.lines[i])
			}
		}
	}
}

// svcExpectErr compares a use-case error with the model's prediction.
func svcExpectErr(rt *rapid.T, name string, err, want error) {
	switch {
	case want != nil && !errors.Is(err, want):
		rt.Fatalf("%s: err %v, want %v", name, err, want)
	case want == nil && err != nil:
		rt.Fatalf("%s: unexpected error %v", name, err)
	}
}
