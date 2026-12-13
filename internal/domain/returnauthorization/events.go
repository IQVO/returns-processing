package returnauthorization

import (
	"time"

	"github.com/claudioed/returns-processing/internal/domain/shared"
)

// Event is a domain fact raised by the RMA aggregate, to be written to the
// outbox. It carries no CloudEvents or Kafka type: the outbound adapter maps
// it to the wire (ADR 0004).
type Event interface {
	EventName() string
	RMAID() string
	RMAVersion() int64
	OccurredAt() time.Time
}

// Header is embedded in every RMA event.
type Header struct {
	RMA     string
	Version int64
	At      time.Time
}

// RMAID returns the rma the event is about.
func (h Header) RMAID() string { return h.RMA }

// RMAVersion returns the aggregate version after the change.
func (h Header) RMAVersion() int64 { return h.Version }

// OccurredAt returns when the change happened.
func (h Header) OccurredAt() time.Time { return h.At }

// ReturnAuthorized is raised by Authorize: quantity units of SKU may come
// back to the site until WindowEndsAt.
type ReturnAuthorized struct {
	Header
	OrderRef   shared.OrderLineRef
	SKU        string
	Quantity   int64
	Site       string
	ReasonCode string
	WindowEnds time.Time
	Authorized time.Time
}

// EventName returns "ReturnAuthorized".
func (ReturnAuthorized) EventName() string { return "ReturnAuthorized" }

// ReturnAuthorizationRejected is raised by Reject with the refusal code.
type ReturnAuthorizationRejected struct {
	Header
	OrderRef      shared.OrderLineRef
	SKU           string
	Quantity      int64
	RejectionCode RejectionCode
	RejectedAt    time.Time
}

// EventName returns "ReturnAuthorizationRejected".
func (ReturnAuthorizationRejected) EventName() string { return "ReturnAuthorizationRejected" }

// ReturnAuthorizationReceived is raised by MarkReceived: the goods of an
// authorized return arrived (ADR 0014). Received is the arrival instant.
type ReturnAuthorizationReceived struct {
	Header
	OrderRef shared.OrderLineRef
	SKU      string
	Quantity int64
	Site     string
	Received time.Time
}

// EventName returns "ReturnAuthorizationReceived".
func (ReturnAuthorizationReceived) EventName() string { return "ReturnAuthorizationReceived" }

// ReturnAuthorizationClosed is raised by Close: every matched line of the
// receipt that carried the goods is dispositioned (ADR 0014). Closed is the
// instant the RMA reached its terminal state.
type ReturnAuthorizationClosed struct {
	Header
	OrderRef shared.OrderLineRef
	SKU      string
	Quantity int64
	Site     string
	Closed   time.Time
}

// EventName returns "ReturnAuthorizationClosed".
func (ReturnAuthorizationClosed) EventName() string { return "ReturnAuthorizationClosed" }
