package kafka

import (
	"testing"

	"github.com/claudioed/returns-processing/internal/application/outbox"
)

func TestEncodeSendsTheStoredTraceContextAsHeaders(t *testing.T) {
	payload, err := outbox.WithTrace([]byte(`{"type":"ReturnAuthorized","data":{"rma_id":"rma-1"}}`),
		map[string]string{"traceparent": "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"})
	if err != nil {
		t.Fatal(err)
	}
	msgs, cause, ok := NewEncoder().Encode(outbox.Row{EventID: "e-1", AggregType: outbox.AggregRMA, AggregID: "rma-1", Payload: payload})
	if !ok {
		t.Fatal(cause)
	}
	for _, m := range msgs {
		if len(m.Headers) != 2 || m.Headers[1].Key != "traceparent" {
			t.Errorf("headers of %s = %v", m.Topic, m.Headers)
		}
	}
}
