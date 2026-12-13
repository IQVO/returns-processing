package returnauthorization_test

import (
	"testing"
	"time"

	"github.com/claudioed/returns-processing/internal/domain/returnauthorization"
)

// The event header accessors are the outbox's read of every RMA fact: id,
// aggregate version and occurred-at must ride every event unchanged.
func TestEventHeaderAccessors(t *testing.T) {
	at := time.Date(2026, 10, 21, 9, 0, 0, 0, time.UTC)
	e := returnauthorization.ReturnAuthorized{Header: returnauthorization.Header{RMA: "rma-0001", Version: 7, At: at}}
	if e.RMAID() != "rma-0001" {
		t.Errorf("RMAID() = %q, want rma-0001", e.RMAID())
	}
	if e.RMAVersion() != 7 {
		t.Errorf("RMAVersion() = %d, want 7", e.RMAVersion())
	}
	if !e.OccurredAt().Equal(at) {
		t.Errorf("OccurredAt() = %v, want %v", e.OccurredAt(), at)
	}
}

// The two lifecycle facts carry the same header as the authorization facts
// and their stable event names (the outbox maps them by name).
func TestLifecycleEventHeadersAndNames(t *testing.T) {
	at := time.Date(2026, 10, 22, 9, 0, 0, 0, time.UTC)
	h := returnauthorization.Header{RMA: "rma-0002", Version: 2, At: at}
	for _, tc := range []struct {
		name string
		e    returnauthorization.Event
	}{
		{"ReturnAuthorizationReceived", returnauthorization.ReturnAuthorizationReceived{Header: h}},
		{"ReturnAuthorizationClosed", returnauthorization.ReturnAuthorizationClosed{Header: h}},
	} {
		if tc.e.EventName() != tc.name {
			t.Errorf("EventName() = %q, want %q", tc.e.EventName(), tc.name)
		}
		if tc.e.RMAID() != "rma-0002" || tc.e.RMAVersion() != 2 || !tc.e.OccurredAt().Equal(at) {
			t.Errorf("%s header = %s v%d at %v", tc.name, tc.e.RMAID(), tc.e.RMAVersion(), tc.e.OccurredAt())
		}
	}
}
