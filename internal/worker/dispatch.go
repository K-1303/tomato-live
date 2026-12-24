package worker

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hibiken/asynq"
	"github.com/tomato-live/backend/internal/domain"
)

type DispatchJobs interface {
	OfferToNextRider(ctx context.Context, orderID string) error
	ExpireOffer(ctx context.Context, offerID string) error
	Sweep(ctx context.Context) error
}

func (w *Worker) offerOrder(ctx context.Context, t *asynq.Task) error {
	var p domain.OfferOrderPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil || !domain.IsUUID(p.OrderID) {
		return fmt.Errorf("bad payload: %w", asynq.SkipRetry)
	}
	return w.dispatch.OfferToNextRider(ctx, p.OrderID)
}

func (w *Worker) expireOffer(ctx context.Context, t *asynq.Task) error {
	var p domain.ExpireOfferPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil || !domain.IsUUID(p.OfferID) {
		return fmt.Errorf("bad payload: %w", asynq.SkipRetry)
	}
	return w.dispatch.ExpireOffer(ctx, p.OfferID)
}

func (w *Worker) sweep(ctx context.Context, _ *asynq.Task) error {
	return w.dispatch.Sweep(ctx)
}
