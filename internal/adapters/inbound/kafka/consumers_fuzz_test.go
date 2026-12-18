package kafka

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"

	kafkago "github.com/segmentio/kafka-go"

	"github.com/claudioed/returns-processing/internal/adapters/kafka/cloudevents"
	"github.com/claudioed/returns-processing/internal/adapters/outbound/memory"
	"github.com/claudioed/returns-processing/internal/analytics/report"
	"github.com/claudioed/returns-processing/internal/application/usecases"
)

// Never-failing fakes: the use cases run over the memory doubles (no I/O, no error of
// their own) and the projection and the dead-letter writer below never fail. With them
// EVERY outcome of HandleMessage is deterministic: a message that is not a CloudEvent, a
// type nobody handles, a payload the use case refuses, and the consumer contract is that
// those are logged and returned as nil (the three local-copy consumers may also return
// errPoison, the signal the run loop dead-letters on, and nothing else). A transient
// error here would retry a poison message forever; a panic would kill the consumer.

type fuzzProjection struct{}

func (fuzzProjection) Apply(context.Context, report.Event) (bool, error) { return true, nil }

type fuzzDLQ struct{}

func (fuzzDLQ) WriteMessages(context.Context, ...kafkago.Message) error { return nil }
func (fuzzDLQ) Close() error                                            { return nil }

type fuzzedConsumer struct {
	name   string
	handle func(context.Context, []byte) error
	// poisonOK: the consumer may return errPoison (DeadLetterInvalid with a DLQ).
	poisonOK bool
}

type fuzzWorld struct {
	allocations *memory.AllocatedLines
	manifests   *memory.ManifestedUnits
	classes     *memory.ProductClasses
	consumers   []fuzzedConsumer
}

func newFuzzWorld() fuzzWorld {
	lg := slog.New(slog.NewTextHandler(io.Discard, nil))
	processed := memory.NewProcessedEvents()
	w := fuzzWorld{allocations: memory.NewAllocatedLines(), manifests: memory.NewManifestedUnits(), classes: memory.NewProductClasses()}
	local := func(name string, handlers map[string]HandlerFunc) fuzzedConsumer {
		c := &Consumer{Name: name, Topic: "fuzz", Handlers: handlers, Logger: lg, DLQ: fuzzDLQ{}, DeadLetterInvalid: true}
		return fuzzedConsumer{name: name, handle: c.HandleMessage, poisonOK: true}
	}
	analytics := &AnalyticsConsumer{Projection: fuzzProjection{}, DLQ: fuzzDLQ{}, DLQTopic: "fuzz.dlq", Logger: lg}
	w.consumers = []fuzzedConsumer{
		local("allocations", AllocationHandlers(&usecases.ApplyAllocations{Processed: processed, Lines: w.allocations}, lg)),
		local("manifests", ManifestHandlers(&usecases.ApplyManifest{Processed: processed, Units: w.manifests}, lg)),
		local("classes", ProductClassesHandlers(&usecases.ApplyProductClassification{Processed: processed, Classes: w.classes}, lg)),
		{name: "analytics", handle: func(ctx context.Context, v []byte) error {
			return analytics.HandleMessage(ctx, kafkago.Message{Value: v})
		}},
	}
	return w
}

// fuzzedEventTypes are the CloudEvents types the consumers dispatch on, plus one they
// must ignore. The fuzzer picks one by index so a mutated payload reaches every decode
// path, not only the "unknown type" early return.
var fuzzedEventTypes = []string{
	TypeOrderAllocated,
	TypeOrderPartiallyAllocated,
	TypePackageManifested,
	TypeProductClassified,
	cloudevents.Type(analyticsEntityReceipt, string(report.KindReturnReceiptOpened)),
	cloudevents.Type(analyticsEntityReceipt, string(report.KindUnexpectedReturnReceived)),
	cloudevents.Type(analyticsEntityReceipt, string(report.KindReturnLineInspected)),
	cloudevents.Type(analyticsEntityDisposition, string(report.KindDispositionDecided)),
	cloudevents.Type(analyticsEntityDisposition, string(report.KindReturnLineStaged)),
	"com.warehouse.wms.somebody.else.Unrelated",
}

func fuzzCloudEvent(id, typ, subject string, data []byte) []byte {
	env := map[string]any{
		"specversion": "1.0", "id": id, "source": "/fuzz", "type": typ, "subject": subject,
		"time": "2026-10-21T09:30:00Z", "datacontenttype": "application/json",
	}
	if json.Valid(data) {
		env["data"] = json.RawMessage(data)
	} else {
		env["data"] = string(data)
	}
	b, err := json.Marshal(env)
	if err != nil {
		return nil
	}
	return b
}

func fuzzOutcomeOK(c fuzzedConsumer, err error) bool {
	return err == nil || (c.poisonOK && errors.Is(err, errPoison))
}

// FuzzConsumersHandleEventData: a well-formed CloudEvents 1.0 envelope around ANY data
// never panics a consumer and never produces a retryable error.
func FuzzConsumersHandleEventData(f *testing.F) {
	f.Add(uint8(0), "ev-1", "ord-1", []byte(`{"order_id":"ord-1","lines":[{"line_no":1,"sku":"SKU-1"}]}`))
	f.Add(uint8(1), "ev-2", "ord-1", []byte(`{"order_id":"ord-1","lines":[]}`))
	f.Add(uint8(2), "ev-3", "ord-1", []byte(`{"package_id":"pkg-1","order_ref":"ord-1-line-2"}`))
	f.Add(uint8(2), "ev-4", "x", []byte(`{"package_id":"pkg-1","order_ref":"nope"}`))
	f.Add(uint8(3), "ev-5", "SKU-1", []byte(`{"sku":"SKU-1","handling_tags":["hazmat"],"dot_hazard_class":3,"version":2}`))
	f.Add(uint8(3), "ev-6", "SKU-1", []byte(`{"sku":"SKU-1","version":0}`))
	f.Add(uint8(4), "ev-7", "rcpt-1", []byte(`{"receipt_id":"rcpt-1","site_id":"S1","lines":[{"line_no":1,"sku":"A","quantity":1}]}`))
	f.Add(uint8(6), "ev-8", "rcpt-1", []byte(`{"receipt_id":"rcpt-1","line_no":1,"quantity":2,"grade":"A"}`))
	f.Add(uint8(7), "ev-9", "disp-1", []byte(`{"disposition_id":"disp-1","receipt_id":"r","line_no":1,"grade":"A","outcome":"RESTOCK","policy_version":1}`))
	f.Add(uint8(8), "", "", []byte(`null`))
	f.Add(uint8(0), "ev-10", "o", []byte(`[]`))
	w := newFuzzWorld()
	f.Fuzz(func(t *testing.T, typeIdx uint8, id, subject string, data []byte) {
		typ := fuzzedEventTypes[int(typeIdx)%len(fuzzedEventTypes)]
		raw := fuzzCloudEvent(id, typ, subject, data)
		if raw == nil {
			t.Skip()
		}
		for _, c := range w.consumers {
			if err := c.handle(context.Background(), raw); !fuzzOutcomeOK(c, err) {
				t.Fatalf("%s consumer returned %v for a never-failing use case (type %s, id %q, subject %q, data %q)", c.name, err, typ, id, subject, data)
			}
		}
	})
}

// FuzzConsumersHandleRawMessage: any bytes on the topic never panic a consumer and never
// produce a retryable error (a non-CloudEvent is logged and skipped).
func FuzzConsumersHandleRawMessage(f *testing.F) {
	f.Add([]byte(`{}`))
	f.Add([]byte(`not json`))
	f.Add([]byte(`{"specversion":"1.0","id":"1","source":"/s","type":"` + TypeProductClassified + `"}`))
	f.Add([]byte(`{"event_id":"e-1","event_type":"` + TypeProductClassified + `","data":{"sku":"S"}}`))
	f.Add([]byte{0x00, 0xff, '{'})
	w := newFuzzWorld()
	f.Fuzz(func(t *testing.T, raw []byte) {
		for _, c := range w.consumers {
			if err := c.handle(context.Background(), raw); !fuzzOutcomeOK(c, err) {
				t.Fatalf("%s consumer returned %v for raw %q", c.name, err, raw)
			}
		}
	})
}

// TestFuzzSeedsReachTheUseCases: the fuzz seeds are not vacuous: a valid message of each
// consumed type lands in its local copy through the same consumers the fuzzers drive.
func TestFuzzSeedsReachTheUseCases(t *testing.T) {
	w := newFuzzWorld()
	send := func(id, typ, subject, data string) {
		t.Helper()
		raw := fuzzCloudEvent(id, typ, subject, []byte(data))
		for _, c := range w.consumers {
			if err := c.handle(context.Background(), raw); err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
		}
	}
	send("e1", TypeOrderAllocated, "ord-1", `{"order_id":"ord-1","lines":[{"line_no":3,"sku":"SKU-9"}]}`)
	send("e2", TypePackageManifested, "ord-1", `{"package_id":"pkg-1","order_ref":"ord-1-line-3"}`)
	send("e3", TypeProductClassified, "SKU-9", `{"sku":"SKU-9","version":1}`)
	if l, ok := w.allocations.Get("ord-1", 3); !ok || l.SKU != "SKU-9" {
		t.Fatalf("allocation not applied: %+v ok=%t", l, ok)
	}
	if u, ok := w.manifests.GetByOrderLine("ord-1", 3); !ok || u.PackageID != "pkg-1" {
		t.Fatalf("manifest not applied: %+v ok=%t", u, ok)
	}
	if _, ok := w.classes.Get("SKU-9"); !ok {
		t.Fatal("classification not applied")
	}
}
