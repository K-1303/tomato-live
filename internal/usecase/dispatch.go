package usecase

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/tomato-live/backend/internal/domain"
)

// DispatchRepo: LockOrder/GetOrder/GetOffer/LockOffer return domain.ErrNotFound when nothing matches.
// Lock in this order everywhere: order, offer, rider.
type DispatchRepo interface {
	GetOrder(ctx context.Context, id string) (domain.Order, error)
	LockOrder(ctx context.Context, id string) (domain.Order, error)
	RestaurantLocation(ctx context.Context, id string) (lat, lng float64, err error)
	ReserveRiderSlot(ctx context.Context, riderID string) (bool, error) // false when at capacity
	ReleaseRiderSlot(ctx context.Context, riderID string) error
	CreateOffer(ctx context.Context, o domain.Offer, now time.Time) error
	GetOffer(ctx context.Context, id string) (domain.Offer, error)
	LockOffer(ctx context.Context, id string) (domain.Offer, error)
	SetOfferStatus(ctx context.Context, id string, status domain.OfferStatus) error
	HasPendingOffer(ctx context.Context, orderID string) (bool, error)
	RecentlyOfferedRiders(ctx context.Context, orderID string, since time.Time) (map[string]bool, error)
	AssignRider(ctx context.Context, orderID, riderID string) (bool, error) // false if the order is no longer READY and unassigned
	PendingOffersForRider(ctx context.Context, riderID string, now time.Time) ([]domain.Offer, error)
	OverdueOfferIDs(ctx context.Context, now time.Time, limit int) ([]string, error)
	WaitingOrderIDs(ctx context.Context, limit int) ([]string, error)
}

// DispatchQueue schedules jobs; call it only after the transaction commits.
type DispatchQueue interface {
	EnqueueOffer(ctx context.Context, orderID string) error
	EnqueueExpire(ctx context.Context, offerID string, delay time.Duration) error
}

const (
	nearbyCandidates = 20 // nearest online riders to try; some may be full
	sweepBatch       = 500
)

type Dispatch struct {
	tx        Tx
	repo      DispatchRepo
	locations LocationRepo
	queue     DispatchQueue
	events    Events
	now       func() time.Time
}

func NewDispatch(tx Tx, repo DispatchRepo, locations LocationRepo, queue DispatchQueue, events Events) *Dispatch {
	return &Dispatch{tx: tx, repo: repo, locations: locations, queue: queue, events: events, now: time.Now}
}

var errOfferNotFound = domain.NewError(domain.ErrNotFound, "offer not found")

func waiting(o domain.Order) bool { return o.Status == domain.OrderReady && o.RiderID == "" }

// OfferToNextRider offers a READY order to the nearest online rider with a free slot.
// Safe to run twice: it does nothing if the order is taken or already has an open offer.
func (u *Dispatch) OfferToNextRider(ctx context.Context, orderID string) error {
	order, err := u.repo.GetOrder(ctx, orderID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load order: %w", err)
	}
	if !waiting(order) {
		return nil
	}
	lat, lng, err := u.repo.RestaurantLocation(ctx, order.RestaurantID)
	if err != nil {
		return fmt.Errorf("restaurant location: %w", err)
	}
	now := u.now()
	near, err := u.locations.NearestOnline(ctx, lat, lng, domain.DispatchRadiusKm, nearbyCandidates, now)
	if err != nil {
		return fmt.Errorf("find riders: %w", err)
	}
	if len(near) == 0 {
		return nil // the sweep tries again
	}

	var offer domain.Offer
	err = u.tx.Do(ctx, func(ctx context.Context) error {
		offer = domain.Offer{}
		locked, err := u.repo.LockOrder(ctx, orderID)
		if err != nil {
			return fmt.Errorf("lock order: %w", err)
		}
		if !waiting(locked) {
			return nil
		}
		if pending, err := u.repo.HasPendingOffer(ctx, orderID); err != nil || pending {
			return err
		}
		skip, err := u.repo.RecentlyOfferedRiders(ctx, orderID, now.Add(-domain.OfferRetryAfter))
		if err != nil {
			return fmt.Errorf("load past offers: %w", err)
		}
		for _, r := range near {
			if skip[r.ID] {
				continue
			}
			reserved, err := u.repo.ReserveRiderSlot(ctx, r.ID)
			if err != nil {
				return fmt.Errorf("reserve slot: %w", err)
			}
			if !reserved {
				continue
			}
			id, err := domain.NewID()
			if err != nil {
				return fmt.Errorf("generate offer id: %w", err)
			}
			o := domain.Offer{ID: id, OrderID: orderID, RiderID: r.ID, Status: domain.OfferPending, ExpiresAt: now.Add(domain.OfferTTL)}
			if err := u.repo.CreateOffer(ctx, o, now); err != nil {
				return fmt.Errorf("create offer: %w", err)
			}
			offer = o
			return nil
		}
		return nil
	})
	if err != nil {
		return err
	}
	if offer.ID == "" {
		return nil
	}
	if err := u.queue.EnqueueExpire(ctx, offer.ID, domain.OfferTTL); err != nil {
		return fmt.Errorf("schedule expiry: %w", err) // the job retries; the sweep also expires it
	}
	return nil
}

// ExpireOffer closes an offer nobody accepted in time, frees the rider's slot and
// re-offers the order. Safe to run twice.
func (u *Dispatch) ExpireOffer(ctx context.Context, offerID string) error {
	offer, err := u.repo.GetOffer(ctx, offerID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load offer: %w", err)
	}
	if offer.Status != domain.OfferPending {
		return nil
	}
	if wait := offer.ExpiresAt.Sub(u.now()); wait > 0 { // ran early
		return u.queue.EnqueueExpire(ctx, offerID, wait)
	}

	retry := false
	err = u.tx.Do(ctx, func(ctx context.Context) error {
		retry = false
		order, err := u.repo.LockOrder(ctx, offer.OrderID)
		if err != nil {
			return fmt.Errorf("lock order: %w", err)
		}
		locked, err := u.repo.LockOffer(ctx, offerID)
		if err != nil {
			return fmt.Errorf("lock offer: %w", err)
		}
		if locked.Status != domain.OfferPending {
			return nil
		}
		if err := u.repo.SetOfferStatus(ctx, offerID, domain.OfferExpired); err != nil {
			return fmt.Errorf("expire offer: %w", err)
		}
		if err := u.repo.ReleaseRiderSlot(ctx, locked.RiderID); err != nil {
			return fmt.Errorf("release slot: %w", err)
		}
		retry = waiting(order)
		return nil
	})
	if err != nil {
		return err
	}
	if retry {
		if err := u.queue.EnqueueOffer(ctx, offer.OrderID); err != nil {
			return fmt.Errorf("re-offer order: %w", err)
		}
	}
	return nil
}

// Accept gives the order to the rider if the offer is still open. Accepting twice is fine.
// The expires_at check runs under the order lock, so a late accept fails even before
// the expiry job runs.
func (u *Dispatch) Accept(ctx context.Context, caller domain.Principal, riderID, offerID string) (domain.Offer, error) {
	if caller.Role != domain.RoleRider || caller.UserID != riderID {
		return domain.Offer{}, domain.NewError(domain.ErrForbidden, "a rider can only accept their own offers")
	}
	offer, err := u.repo.GetOffer(ctx, offerID)
	if errors.Is(err, domain.ErrNotFound) || (err == nil && offer.RiderID != riderID) {
		return domain.Offer{}, errOfferNotFound
	}
	if err != nil {
		return domain.Offer{}, fmt.Errorf("load offer: %w", err)
	}

	var status domain.OrderStatus
	assignedNow := false
	err = u.tx.Do(ctx, func(ctx context.Context) error {
		assignedNow = false
		order, err := u.repo.LockOrder(ctx, offer.OrderID)
		if err != nil {
			return fmt.Errorf("lock order: %w", err)
		}
		status = order.Status
		locked, err := u.repo.LockOffer(ctx, offerID)
		if err != nil {
			return fmt.Errorf("lock offer: %w", err)
		}
		offer = locked
		if offer.Status == domain.OfferAccepted {
			return nil
		}
		if !offer.Open(u.now()) {
			return domain.NewError(domain.ErrConflict, "this offer has expired")
		}
		assigned, err := u.repo.AssignRider(ctx, offer.OrderID, riderID)
		if err != nil {
			return fmt.Errorf("assign rider: %w", err)
		}
		if !assigned {
			return domain.NewError(domain.ErrConflict, "this order is no longer available")
		}
		if err := u.repo.SetOfferStatus(ctx, offerID, domain.OfferAccepted); err != nil {
			return fmt.Errorf("accept offer: %w", err)
		}
		offer.Status = domain.OfferAccepted
		assignedNow = true
		return nil
	})
	if err != nil {
		return domain.Offer{}, err
	}
	if assignedNow {
		u.announceRider(ctx, offer, status)
	}
	return offer, nil
}

// announceRider starts location tracking for the order and tells its customer a rider is assigned.
// Failures are logged: the assignment is saved and a reconnecting client gets a fresh snapshot.
func (u *Dispatch) announceRider(ctx context.Context, offer domain.Offer, status domain.OrderStatus) {
	if err := u.events.TrackRider(ctx, offer.RiderID, offer.OrderID); err != nil {
		log.Printf("track rider %s for order %s: %v", offer.RiderID, offer.OrderID, err)
	}
	ev := domain.TrackEvent{Type: domain.TrackStatus, Status: status, RiderID: offer.RiderID}
	if err := u.events.Publish(ctx, offer.OrderID, ev); err != nil {
		log.Printf("publish assignment of order %s: %v", offer.OrderID, err)
	}
}

// ListOffers returns the rider's open offers.
func (u *Dispatch) ListOffers(ctx context.Context, caller domain.Principal, riderID string) ([]domain.Offer, error) {
	if caller.Role != domain.RoleRider || caller.UserID != riderID {
		return nil, domain.NewError(domain.ErrForbidden, "a rider can only list their own offers")
	}
	offers, err := u.repo.PendingOffersForRider(ctx, riderID, u.now())
	if err != nil {
		return nil, fmt.Errorf("list offers: %w", err)
	}
	return offers, nil
}

// Sweep re-queues work a crash or an empty rider pool left behind: lapsed offers and READY orders with no offer.
func (u *Dispatch) Sweep(ctx context.Context) error {
	overdue, err := u.repo.OverdueOfferIDs(ctx, u.now(), sweepBatch)
	if err != nil {
		return fmt.Errorf("find lapsed offers: %w", err)
	}
	stuck, err := u.repo.WaitingOrderIDs(ctx, sweepBatch)
	if err != nil {
		return fmt.Errorf("find waiting orders: %w", err)
	}
	for _, id := range overdue {
		if err := u.queue.EnqueueExpire(ctx, id, 0); err != nil {
			log.Printf("sweep: enqueue expire %s: %v", id, err)
		}
	}
	for _, id := range stuck {
		if err := u.queue.EnqueueOffer(ctx, id); err != nil {
			log.Printf("sweep: enqueue offer %s: %v", id, err)
		}
	}
	return nil
}
