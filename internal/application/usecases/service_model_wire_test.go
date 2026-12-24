package usecases_test

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/claudioed/returns-processing/internal/adapters/kafka/cloudevents"
	"github.com/claudioed/returns-processing/internal/adapters/outbound/kafka"
	"github.com/claudioed/returns-processing/internal/application/outbox"
	"github.com/claudioed/returns-processing/internal/domain/disposition"
	"github.com/claudioed/returns-processing/internal/domain/returnauthorization"
	"github.com/claudioed/returns-processing/internal/domain/returnreceipt"
)

// wireEvent is one published CloudEvent as a consumer sees it: the full `type` and the `subject`.
type wireEvent struct {
	Type    string
	Subject string
}

// wirePublisher is the EventPublisher of the service model: every domain fact goes through the SAME path
// the production outbox and relay use (outbox.*Payload -> kafka.Encoder.Encode -> the CloudEvents bytes),
// and is decoded back with cloudevents.Decode, so the model asserts what a consumer receives. A fact that
// cannot be encoded or decoded is recorded as a failure.
type wirePublisher struct {
	mu       sync.Mutex
	enc      *kafka.Encoder
	n        int
	events   []wireEvent
	failures []string
}

func newWirePublisher() *wirePublisher { return &wirePublisher{enc: kafka.NewEncoder()} }

func (w *wirePublisher) PublishRMAEvents(_ context.Context, events ...returnauthorization.Event) error {
	for _, e := range events {
		data, err := outbox.RMAPayload(e)
		w.record(outbox.AggregRMA, e.RMAID(), data, err, e.OccurredAt())
	}
	return nil
}

func (w *wirePublisher) PublishReceiptEvents(_ context.Context, events ...returnreceipt.Event) error {
	for _, e := range events {
		data, err := outbox.ReceiptPayload(e)
		w.record(outbox.AggregReceipt, e.ReceiptID(), data, err, e.OccurredAt())
	}
	return nil
}

func (w *wirePublisher) PublishDispositionEvents(_ context.Context, events ...disposition.Event) error {
	for _, e := range events {
		data, err := outbox.DispositionPayload(e)
		w.record(outbox.AggregDisposition, e.DispositionID(), data, err, e.OccurredAt())
	}
	return nil
}

func (w *wirePublisher) record(aggreg, id string, payload []byte, err error, at time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err != nil {
		w.failures = append(w.failures, "payload: "+err.Error())
		return
	}
	w.n++
	msgs, cause, ok := w.enc.Encode(outbox.Row{ID: int64(w.n), EventID: "evt-" + strconv.Itoa(w.n), AggregType: aggreg, AggregID: id, Payload: payload, OccurredAt: at})
	if !ok || len(msgs) != 2 {
		w.failures = append(w.failures, "encode: "+cause)
		return
	}
	var first wireEvent
	for i, m := range msgs {
		ev, err := cloudevents.Decode(m.Value)
		if err != nil {
			w.failures = append(w.failures, "decode: "+err.Error())
			return
		}
		got := wireEvent{Type: ev.Type(), Subject: ev.Subject()}
		if i == 0 {
			first = got
		} else if got != first || ev.ID() != msgs[0].EventID {
			w.failures = append(w.failures, "analytics twin differs from the integration event")
		}
	}
	w.events = append(w.events, first)
}

func (w *wirePublisher) snapshot() ([]wireEvent, []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]wireEvent(nil), w.events...), append([]string(nil), w.failures...)
}
