package kafka

import (
	"context"
	"errors"

	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/claudioed/returns-processing/internal/adapters/kafka/cloudevents"
	"github.com/claudioed/returns-processing/internal/analytics/report"
	"github.com/claudioed/returns-processing/internal/application/errdesc"
	"github.com/claudioed/returns-processing/internal/application/usecases"
)

// Event-derived values (CloudEvent ids, types, subjects, payload fields, decode
// and use-case errors) are external input: strip CR and LF before they reach a
// log attribute so a crafted event cannot forge a log line.

// sanitizeErr is the reason an error puts in a log line ("" for a nil error).
// Refusals are fixed reasons because their text quotes payload values; the full
// cause travels only in the x-dlq-error header.
func sanitizeErr(err error) string {
	return logSafe(reason(err))
}

func reason(err error) string {
	switch {
	case errors.Is(err, cloudevents.ErrNotCloudEvent):
		return cloudevents.ErrNotCloudEvent.Error()
	case errors.Is(err, errBadPayload):
		return errBadPayload.Error()
	case errors.Is(err, usecases.ErrInvalidEvent), errors.Is(err, report.ErrInvalidEvent), errors.Is(err, report.ErrRejected):
		return "event can never be applied"
	default:
		return errdesc.Describe(err)
	}
}

// failSpan marks the consumer span in ctx as failed with the log reason.
func failSpan(ctx context.Context, err error) {
	trace.SpanFromContext(ctx).SetStatus(codes.Error, sanitizeErr(err))
}
