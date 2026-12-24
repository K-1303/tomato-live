package usecase

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/tomato-live/backend/internal/domain"
)

type fakeLocationRepo struct {
	saved []savedPing
	err   error
}

type savedPing struct {
	riderID  string
	lat, lng float64
	at       time.Time
}

func (f *fakeLocationRepo) SavePing(_ context.Context, id string, lat, lng float64, at time.Time) error {
	if f.err != nil {
		return f.err
	}
	f.saved = append(f.saved, savedPing{id, lat, lng, at})
	return nil
}

func (f *fakeLocationRepo) NearestOnline(context.Context, float64, float64, float64, int, time.Time) ([]domain.NearbyRider, error) {
	return nil, nil
}

func TestPingStoresPositionWithServerTime(t *testing.T) {
	repo := &fakeLocationRepo{}
	uc := NewLocations(repo)
	now := time.Unix(1_800_000_000, 0)
	uc.now = func() time.Time { return now }

	rider := domain.Principal{UserID: "r1", Role: domain.RoleRider}
	if err := uc.Ping(context.Background(), rider, "r1", 12.9, 77.6); err != nil {
		t.Fatal(err)
	}
	want := savedPing{"r1", 12.9, 77.6, now}
	if len(repo.saved) != 1 || repo.saved[0] != want {
		t.Fatalf("saved %+v, want %+v", repo.saved, want)
	}
}

func TestPingOnlyAllowedForTheRidersOwnId(t *testing.T) {
	tests := map[string]domain.Principal{
		"another rider":                 {UserID: "r2", Role: domain.RoleRider},
		"right id but not a rider":      {UserID: "r1", Role: domain.RoleCustomer},
		"admin cannot ping for a rider": {UserID: "r1", Role: domain.RoleAdmin},
		"restaurant with the same id":   {UserID: "r1", Role: domain.RoleRestaurant},
	}
	for name, caller := range tests {
		t.Run(name, func(t *testing.T) {
			repo := &fakeLocationRepo{}
			if err := NewLocations(repo).Ping(context.Background(), caller, "r1", 1, 1); !errors.Is(err, domain.ErrForbidden) {
				t.Fatalf("got %v, want forbidden", err)
			}
			if len(repo.saved) != 0 {
				t.Fatal("nothing may be stored for a rejected ping")
			}
		})
	}
}

func TestPingReportsStorageFailureAsInternalError(t *testing.T) {
	repo := &fakeLocationRepo{err: errors.New("redis down")}
	err := NewLocations(repo).Ping(context.Background(), domain.Principal{UserID: "r1", Role: domain.RoleRider}, "r1", 1, 1)
	var appErr *domain.AppError
	if err == nil || errors.As(err, &appErr) {
		t.Fatalf("want a plain error (becomes a 500), got %v", err)
	}
}
