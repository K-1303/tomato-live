package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/hibiken/asynq"
	goredis "github.com/redis/go-redis/v9"
	"github.com/tomato-live/backend/internal/domain"
	"github.com/tomato-live/backend/internal/usecase"
)

var _ usecase.DispatchQueue = (*Queue)(nil)

// Queue enqueues background jobs; the worker package runs them.
type Queue struct{ client *asynq.Client }

func NewQueue(rdb *goredis.Client) *Queue {
	return &Queue{client: asynq.NewClientFromRedisClient(rdb)}
}

// EnqueueOffer keeps one queued offer job per order; a duplicate is dropped.
func (q *Queue) EnqueueOffer(ctx context.Context, orderID string) error {
	err := q.enqueue(ctx, domain.JobOfferOrder, domain.OfferOrderPayload{OrderID: orderID},
		asynq.TaskID("offer:"+orderID))
	if errors.Is(err, asynq.ErrTaskIDConflict) {
		return nil
	}
	return err
}

func (q *Queue) EnqueueExpire(ctx context.Context, offerID string, delay time.Duration) error {
	return q.enqueue(ctx, domain.JobExpireOffer, domain.ExpireOfferPayload{OfferID: offerID}, asynq.ProcessIn(delay))
}

func (q *Queue) enqueue(ctx context.Context, name string, payload any, opts ...asynq.Option) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode %s payload: %w", name, err)
	}
	opts = append(opts, asynq.MaxRetry(10), asynq.Timeout(30*time.Second))
	if _, err := q.client.EnqueueContext(ctx, asynq.NewTask(name, raw), opts...); err != nil {
		return fmt.Errorf("enqueue %s: %w", name, err)
	}
	return nil
}
