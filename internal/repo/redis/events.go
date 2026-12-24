package redis

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	goredis "github.com/redis/go-redis/v9"
	"github.com/tomato-live/backend/internal/domain"
	"github.com/tomato-live/backend/internal/usecase"
)

var _ usecase.Events = (*Events)(nil)

// Events carries live order updates over Redis pub/sub (channel order:<id>) and remembers
// which orders each rider is carrying (set rider:orders:<id>), so a ping needs no Postgres read.
type Events struct {
	client *goredis.Client
	prefix string
}

func NewEvents(client *goredis.Client, prefix string) *Events {
	return &Events{client: client, prefix: prefix}
}

func (e *Events) channel(orderID string) string  { return e.prefix + "order:" + orderID }
func (e *Events) riderKey(riderID string) string { return e.prefix + "rider:orders:" + riderID }

func (e *Events) Publish(ctx context.Context, orderID string, ev domain.TrackEvent) error {
	raw, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("encode event: %w", err)
	}
	if err := e.client.Publish(ctx, e.channel(orderID), raw).Err(); err != nil {
		return fmt.Errorf("publish event: %w", err)
	}
	return nil
}

// Subscribe returns once Redis has confirmed the subscription, so anything published
// afterwards is delivered. The channel closes when ctx ends.
func (e *Events) Subscribe(ctx context.Context, orderID string) (<-chan domain.TrackEvent, error) {
	ps := e.client.Subscribe(ctx, e.channel(orderID))
	if _, err := ps.Receive(ctx); err != nil {
		_ = ps.Close()
		return nil, fmt.Errorf("subscribe: %w", err)
	}
	out := make(chan domain.TrackEvent, 16)
	go func() {
		defer close(out)
		defer ps.Close()
		in := ps.Channel()
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-in:
				if !ok {
					return
				}
				var ev domain.TrackEvent
				if err := json.Unmarshal([]byte(msg.Payload), &ev); err != nil {
					log.Printf("drop bad event on %s: %v", msg.Channel, err)
					continue
				}
				select {
				case out <- ev:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}

func (e *Events) TrackRider(ctx context.Context, riderID, orderID string) error {
	return e.client.SAdd(ctx, e.riderKey(riderID), orderID).Err()
}

func (e *Events) UntrackRider(ctx context.Context, riderID, orderID string) error {
	return e.client.SRem(ctx, e.riderKey(riderID), orderID).Err()
}

func (e *Events) RiderOrders(ctx context.Context, riderID string) ([]string, error) {
	return e.client.SMembers(ctx, e.riderKey(riderID)).Result()
}
