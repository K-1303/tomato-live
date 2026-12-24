package usecase

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/tomato-live/backend/internal/domain"
)

// Events is live order updates (Redis pub/sub) plus a note of which orders each rider carries.
// Publish only after the transaction that caused the change has committed.
type Events interface {
	Publish(ctx context.Context, orderID string, ev domain.TrackEvent) error
	// Subscribe returns once the subscription is live; the channel closes when ctx ends.
	Subscribe(ctx context.Context, orderID string) (<-chan domain.TrackEvent, error)
	TrackRider(ctx context.Context, riderID, orderID string) error
	UntrackRider(ctx context.Context, riderID, orderID string) error
	RiderOrders(ctx context.Context, riderID string) ([]string, error)
}

// TrackingRepo: GetOrder returns domain.ErrNotFound when nothing matches.
type TrackingRepo interface {
	GetOrder(ctx context.Context, id string) (domain.Order, error)
	RestaurantLocation(ctx context.Context, id string) (lat, lng float64, err error)
}

type Tracking struct {
	repo      TrackingRepo
	locations LocationRepo
	events    Events
}

func NewTracking(repo TrackingRepo, locations LocationRepo, events Events) *Tracking {
	return &Tracking{repo: repo, locations: locations, events: events}
}

// Subscribe returns the order's current state and a stream of later updates for its
// customer (or an admin). The stream ends when ctx ends or the order is delivered or cancelled.
func (u *Tracking) Subscribe(ctx context.Context, caller domain.Principal, orderID string) (domain.TrackUpdate, <-chan domain.TrackUpdate, error) {
	order, err := u.repo.GetOrder(ctx, orderID)
	if errors.Is(err, domain.ErrNotFound) || (err == nil && !canTrack(caller, order)) {
		return domain.TrackUpdate{}, nil, errOrderNotFound
	}
	if err != nil {
		return domain.TrackUpdate{}, nil, fmt.Errorf("get order: %w", err)
	}
	// Subscribe before reading the snapshot so no change falls between the two.
	events, err := u.events.Subscribe(ctx, orderID)
	if err != nil {
		return domain.TrackUpdate{}, nil, fmt.Errorf("subscribe: %w", err)
	}
	if order, err = u.repo.GetOrder(ctx, orderID); err != nil {
		return domain.TrackUpdate{}, nil, fmt.Errorf("get order: %w", err)
	}
	lat, lng, err := u.repo.RestaurantLocation(ctx, order.RestaurantID)
	if err != nil {
		return domain.TrackUpdate{}, nil, fmt.Errorf("restaurant location: %w", err)
	}
	s := &trackState{
		status: order.Status, riderID: order.RiderID,
		restaurant: domain.Point{Lat: lat, Lng: lng}, drop: domain.Point{Lat: order.DropLat, Lng: order.DropLng},
	}
	u.loadRiderPosition(ctx, s)
	snapshot := s.update("snapshot")

	out := make(chan domain.TrackUpdate, 16)
	go func() {
		defer close(out)
		for !s.status.Terminal() {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-events:
				if !ok {
					return
				}
				kind := string(ev.Type)
				switch ev.Type {
				case domain.TrackStatus:
					s.status = ev.Status
					if ev.RiderID != "" && ev.RiderID != s.riderID {
						s.riderID, s.rider = ev.RiderID, nil
						u.loadRiderPosition(ctx, s)
					}
				case domain.TrackLocation:
					s.rider = &domain.Point{Lat: ev.Lat, Lng: ev.Lng}
				default:
					continue
				}
				select {
				case out <- s.update(kind):
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return snapshot, out, nil
}

// canTrack: the order's customer or an admin. The restaurant and rider have their own views.
func canTrack(p domain.Principal, o domain.Order) bool {
	return p.Role == domain.RoleAdmin || (p.Role == domain.RoleCustomer && p.UserID == o.CustomerID)
}

func (u *Tracking) loadRiderPosition(ctx context.Context, s *trackState) {
	if s.riderID == "" || s.rider != nil {
		return
	}
	p, ok, err := u.locations.Position(ctx, s.riderID)
	if err != nil {
		log.Printf("track: rider position: %v", err)
		return
	}
	if ok {
		s.rider = &p
	}
}

// trackState is what one subscriber knows; each update is worked out from it.
type trackState struct {
	status     domain.OrderStatus
	riderID    string
	rider      *domain.Point
	restaurant domain.Point
	drop       domain.Point
}

func (s *trackState) update(kind string) domain.TrackUpdate {
	u := domain.TrackUpdate{Type: kind, Status: s.status, RiderID: s.riderID, Rider: s.rider}
	moving := s.status == domain.OrderReady || s.status == domain.OrderPickedUp
	if s.rider != nil && moving {
		eta := domain.ETASeconds(*s.rider, s.restaurant, s.drop, s.status == domain.OrderPickedUp)
		u.ETASeconds = &eta
	}
	return u
}
