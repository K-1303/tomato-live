package usecase

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/tomato-live/backend/internal/domain"
)

type LocationRepo interface {
	SavePing(ctx context.Context, riderID string, lat, lng float64, at time.Time) error
	NearestOnline(ctx context.Context, lat, lng, radiusKm float64, limit int, now time.Time) ([]domain.NearbyRider, error)
	Position(ctx context.Context, riderID string) (p domain.Point, ok bool, err error)
}

type Locations struct {
	repo   LocationRepo
	events Events
	now    func() time.Time
}

func NewLocations(repo LocationRepo, events Events) *Locations {
	return &Locations{repo: repo, events: events, now: time.Now}
}

// Ping records where a rider is. A rider can only ping as themselves.
func (u *Locations) Ping(ctx context.Context, caller domain.Principal, riderID string, lat, lng float64) error {
	if caller.Role != domain.RoleRider || caller.UserID != riderID {
		return domain.NewError(domain.ErrForbidden, "a rider can only update their own location")
	}
	if err := u.repo.SavePing(ctx, riderID, lat, lng, u.now()); err != nil {
		return fmt.Errorf("record location: %w", err)
	}
	// The ping is saved; a failure to tell customers is logged, not returned.
	orders, err := u.events.RiderOrders(ctx, riderID)
	if err != nil {
		log.Printf("ping: rider orders: %v", err)
		return nil
	}
	for _, id := range orders {
		if err := u.events.Publish(ctx, id, domain.TrackEvent{Type: domain.TrackLocation, Lat: lat, Lng: lng}); err != nil {
			log.Printf("ping: publish to order %s: %v", id, err)
		}
	}
	return nil
}
