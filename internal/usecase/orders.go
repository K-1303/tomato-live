package usecase

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/tomato-live/backend/internal/domain"
)

// GetOrder, LockOrder and GetIdempotencyKey return domain.ErrNotFound when nothing matches.
type OrderRepo interface {
	ReserveIdempotencyKey(ctx context.Context, customerID, key, requestHash, orderID string) (reserved bool, err error)
	GetIdempotencyKey(ctx context.Context, customerID, key string) (requestHash, orderID string, err error)
	RestaurantExists(ctx context.Context, id string) (bool, error)
	CreateOrder(ctx context.Context, o domain.Order) error
	GetOrder(ctx context.Context, id string) (domain.Order, error)
	LockOrder(ctx context.Context, id string) (domain.Order, error) // row lock until the transaction ends
	SetOrderStatus(ctx context.Context, id string, status domain.OrderStatus) error
	AddOrderEvent(ctx context.Context, orderID string, from, to domain.OrderStatus, actorID string) error
	ReleaseRiderSlot(ctx context.Context, riderID string) error
	CancelPendingOffer(ctx context.Context, orderID string) (riderID string, err error) // "" when there was none
}

type CreateOrderInput struct {
	CustomerID     string
	IdempotencyKey string
	RestaurantID   string
	Items          []domain.OrderItem
	DropLat        float64
	DropLng        float64
}

type Orders struct {
	tx      Tx
	repo    OrderRepo
	queue   DispatchQueue
	events  Events
	support SupportRepo
}

func NewOrders(tx Tx, repo OrderRepo, queue DispatchQueue, events Events, support ...SupportRepo) *Orders {
	u := &Orders{tx: tx, repo: repo, queue: queue, events: events}
	if len(support) > 0 {
		u.support = support[0]
	}
	return u
}

var errOrderNotFound = domain.NewError(domain.ErrNotFound, "order not found")

// Create places an order. The same key with the same request returns the original
// (created=false); with a different request it is a conflict. The total is computed here.
func (u *Orders) Create(ctx context.Context, in CreateOrderInput) (order domain.Order, created bool, err error) {
	hash, err := requestHash(in)
	if err != nil {
		return domain.Order{}, false, err
	}
	id, err := domain.NewID()
	if err != nil {
		return domain.Order{}, false, fmt.Errorf("generate order id: %w", err)
	}
	fresh := domain.Order{
		ID:           id,
		CustomerID:   in.CustomerID,
		RestaurantID: in.RestaurantID,
		Status:       domain.OrderPlaced,
		TotalCents:   domain.TotalCents(in.Items),
		Items:        in.Items,
		DropLat:      in.DropLat,
		DropLng:      in.DropLng,
	}

	err = u.tx.Do(ctx, func(ctx context.Context) error {
		reserved, err := u.repo.ReserveIdempotencyKey(ctx, in.CustomerID, in.IdempotencyKey, hash, fresh.ID)
		if err != nil {
			return fmt.Errorf("reserve idempotency key: %w", err)
		}
		if !reserved { // key used before: replay
			storedHash, orderID, err := u.repo.GetIdempotencyKey(ctx, in.CustomerID, in.IdempotencyKey)
			if err != nil {
				return fmt.Errorf("load idempotency key: %w", err)
			}
			if storedHash != hash {
				return domain.NewError(domain.ErrConflict, "this Idempotency-Key was already used with a different request")
			}
			if order, err = u.repo.GetOrder(ctx, orderID); err != nil {
				return fmt.Errorf("load original order: %w", err)
			}
			return nil
		}
		exists, err := u.repo.RestaurantExists(ctx, in.RestaurantID)
		if err != nil {
			return fmt.Errorf("check restaurant: %w", err)
		}
		if !exists {
			return domain.NewError(domain.ErrInvalid, "restaurant_id does not match any restaurant")
		}
		if err := u.repo.CreateOrder(ctx, fresh); err != nil {
			return fmt.Errorf("create order: %w", err)
		}
		if order, err = u.repo.GetOrder(ctx, fresh.ID); err != nil {
			return fmt.Errorf("reload order: %w", err)
		}
		created = true
		return nil
	})
	if err != nil {
		return domain.Order{}, false, err
	}
	return order, created, nil
}

// Get returns "not found" to anyone who is not part of the order.
func (u *Orders) Get(ctx context.Context, caller domain.Principal, id string) (domain.Order, error) {
	order, err := u.repo.GetOrder(ctx, id)
	if errors.Is(err, domain.ErrNotFound) || (err == nil && !order.HasParticipant(caller)) {
		return domain.Order{}, errOrderNotFound
	}
	if err != nil {
		return domain.Order{}, fmt.Errorf("get order: %w", err)
	}
	if caller.Role == domain.RoleAdmin && u.support != nil {
		timeline, err := u.support.OrderTimeline(ctx, id)
		if err != nil {
			return domain.Order{}, fmt.Errorf("get order delay: %w", err)
		}
		order.DelayReason = domain.ClassifyDelay(timeline, time.Now())
	}
	return order, nil
}

// UpdateStatus locks the order row, so concurrent changes run one after the other.
func (u *Orders) UpdateStatus(ctx context.Context, caller domain.Principal, id string, to domain.OrderStatus) (domain.Order, error) {
	var updated domain.Order
	err := u.tx.Do(ctx, func(ctx context.Context) error {
		order, err := u.repo.LockOrder(ctx, id)
		if errors.Is(err, domain.ErrNotFound) || (err == nil && !order.HasParticipant(caller)) {
			return errOrderNotFound
		}
		if err != nil {
			return fmt.Errorf("lock order: %w", err)
		}
		if err := domain.CheckTransition(order.Status, to, caller.Role); err != nil {
			return err
		}
		if to == domain.OrderAccepted && !order.Paid {
			return domain.NewError(domain.ErrConflict, "the order must be paid before it can be accepted")
		}
		if err := u.repo.SetOrderStatus(ctx, id, to); err != nil {
			return fmt.Errorf("set status: %w", err)
		}
		if err := u.repo.AddOrderEvent(ctx, id, order.Status, to, caller.UserID); err != nil {
			return fmt.Errorf("record event: %w", err)
		}
		if err := u.releaseRider(ctx, order, to); err != nil {
			return err
		}
		if updated, err = u.repo.GetOrder(ctx, id); err != nil {
			return fmt.Errorf("reload order: %w", err)
		}
		return nil
	})
	if err != nil {
		return domain.Order{}, err
	}
	if to == domain.OrderReady {
		// The order is already READY, so a failed enqueue is left to the dispatch sweep.
		if err := u.queue.EnqueueOffer(ctx, id); err != nil {
			log.Printf("enqueue dispatch for order %s: %v", id, err)
		}
	}
	u.announce(ctx, updated)
	return updated, nil
}

// announce tells anyone tracking the order about its new status. Failures are logged:
// the change is already saved and a client that reconnects gets a fresh snapshot.
func (u *Orders) announce(ctx context.Context, o domain.Order) {
	ev := domain.TrackEvent{Type: domain.TrackStatus, Status: o.Status, RiderID: o.RiderID}
	if err := u.events.Publish(ctx, o.ID, ev); err != nil {
		log.Printf("publish status of order %s: %v", o.ID, err)
	}
	if o.Status.Terminal() && o.RiderID != "" {
		if err := u.events.UntrackRider(ctx, o.RiderID, o.ID); err != nil {
			log.Printf("untrack order %s: %v", o.ID, err)
		}
	}
}

// releaseRider frees the slot an order holds on a rider once it ends: delivered, or cancelled.
func (u *Orders) releaseRider(ctx context.Context, order domain.Order, to domain.OrderStatus) error {
	if to != domain.OrderDelivered && to != domain.OrderCancelled {
		return nil
	}
	riderID := order.RiderID
	if riderID == "" && to == domain.OrderCancelled {
		var err error
		if riderID, err = u.repo.CancelPendingOffer(ctx, order.ID); err != nil {
			return fmt.Errorf("cancel offer: %w", err)
		}
	}
	if riderID == "" {
		return nil
	}
	if err := u.repo.ReleaseRiderSlot(ctx, riderID); err != nil {
		return fmt.Errorf("release rider slot: %w", err)
	}
	return nil
}

// requestHash fingerprints a create request to tell a replay from a reused key.
func requestHash(in CreateOrderInput) (string, error) {
	type item struct {
		Name       string `json:"name"`
		Qty        int    `json:"qty"`
		PriceCents int64  `json:"price_cents"`
	}
	canonical := struct {
		Restaurant string  `json:"restaurant"`
		Items      []item  `json:"items"`
		Lat        float64 `json:"lat"`
		Lng        float64 `json:"lng"`
	}{Restaurant: in.RestaurantID, Lat: in.DropLat, Lng: in.DropLng}
	for _, it := range in.Items {
		canonical.Items = append(canonical.Items, item{it.Name, it.Qty, it.PriceCents})
	}
	raw, err := json.Marshal(canonical)
	if err != nil {
		return "", fmt.Errorf("hash request: %w", err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
