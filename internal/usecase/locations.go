package usecase

import (
	"context"
	"fmt"
	"time"

	"github.com/tomato-live/backend/internal/domain"
)

type LocationRepo interface {
	SavePing(ctx context.Context, riderID string, lat, lng float64, at time.Time) error
	NearestOnline(ctx context.Context, lat, lng, radiusKm float64, limit int, now time.Time) ([]domain.NearbyRider, error)
}

type Locations struct {
	repo LocationRepo
	now  func() time.Time
}

func NewLocations(repo LocationRepo) *Locations {
	return &Locations{repo: repo, now: time.Now}
}

// Ping records where a rider is. A rider can only ping as themselves.
func (u *Locations) Ping(ctx context.Context, caller domain.Principal, riderID string, lat, lng float64) error {
	if caller.Role != domain.RoleRider || caller.UserID != riderID {
		return domain.NewError(domain.ErrForbidden, "a rider can only update their own location")
	}
	if err := u.repo.SavePing(ctx, riderID, lat, lng, u.now()); err != nil {
		return fmt.Errorf("record location: %w", err)
	}
	return nil
}
