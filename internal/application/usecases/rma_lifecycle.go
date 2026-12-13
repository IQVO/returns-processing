package usecases

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/claudioed/returns-processing/internal/application/ports"
	"github.com/claudioed/returns-processing/internal/domain/returnauthorization"
	"github.com/claudioed/returns-processing/internal/domain/returnreceipt"
)

// ADR 0014: the receipt carries the arrival, and the RMA follows it. These
// helpers run INSIDE the receipt use cases' unit of work, so a receipt fact
// and the RMA transition it causes commit or roll back together.

// matchedRMAIDs returns the distinct rma ids named by the MATCHED lines of r,
// sorted so concurrent receipts lock RMA rows in one stable order.
func matchedRMAIDs(r *returnreceipt.Receipt) []string {
	seen := map[string]struct{}{}
	for _, l := range r.Lines() {
		if l.Kind() == returnreceipt.KindMatched {
			seen[l.RMAID()] = struct{}{}
		}
	}
	ids := make([]string, 0, len(seen))
	for id := range seen {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// advanceRMA loads the RMA and, when it is in the status `from`, applies
// transition, saves it and publishes the fact it raised. An unknown RMA
// (ErrNotFound: a network advice's authorizationId has no local RMA, ADR
// 0012) and any other status are no-ops: the goods are on the dock either
// way, so the receipt is never refused because of the RMA's state.
func advanceRMA(
	ctx context.Context, rmas ports.ReturnAuthorizationRepo, events ports.EventPublisher,
	id string, from returnauthorization.Status,
	transition func(*returnauthorization.RMA) error,
) error {
	rma, err := rmas.FindByID(ctx, id)
	if errors.Is(err, ports.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if rma.Status() != from {
		return nil
	}
	if err := transition(rma); err != nil {
		return err
	}
	if err := rmas.Save(ctx, rma); err != nil {
		return err
	}
	return events.PublishRMAEvents(ctx, rma.DomainEvents()...)
}

// receiveRMAs moves every AUTHORIZED RMA named by r's matched lines to
// RECEIVED at `at`.
func receiveRMAs(ctx context.Context, rmas ports.ReturnAuthorizationRepo, events ports.EventPublisher, r *returnreceipt.Receipt, at time.Time) error {
	for _, id := range matchedRMAIDs(r) {
		if err := advanceRMA(ctx, rmas, events, id, returnauthorization.StatusAuthorized,
			func(rma *returnauthorization.RMA) error { return rma.MarkReceived(at) }); err != nil {
			return err
		}
	}
	return nil
}

// closeRMAs closes every RECEIVED RMA named by r's matched lines once every
// matched line of r is inspected. Quantities are deliberately not summed
// against the RMA (ADR 0014): a short return would pin it at RECEIVED.
func closeRMAs(ctx context.Context, rmas ports.ReturnAuthorizationRepo, events ports.EventPublisher, r *returnreceipt.Receipt, at time.Time) error {
	for _, l := range r.Lines() {
		if l.Kind() == returnreceipt.KindMatched && !l.Inspected() {
			return nil
		}
	}
	for _, id := range matchedRMAIDs(r) {
		if err := advanceRMA(ctx, rmas, events, id, returnauthorization.StatusReceived,
			func(rma *returnauthorization.RMA) error { return rma.Close(at) }); err != nil {
			return err
		}
	}
	return nil
}
