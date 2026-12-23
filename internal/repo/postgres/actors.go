package postgres

import (
	"context"

	"github.com/tomato-live/backend/internal/domain"
	"github.com/tomato-live/backend/internal/repo/postgres/dbgen"
	"github.com/tomato-live/backend/internal/usecase"
)

var (
	_ usecase.Tx        = (*Store)(nil)
	_ usecase.ActorRepo = (*Store)(nil)
)

func (s *Store) CreateUser(ctx context.Context, id string, role domain.Role) error {
	uid, err := toUUID(id)
	if err != nil {
		return err
	}
	return s.q(ctx).CreateUser(ctx, dbgen.CreateUserParams{ID: uid, Role: string(role)})
}

func (s *Store) CreateRider(ctx context.Context, id string, capacity int) error {
	uid, err := toUUID(id)
	if err != nil {
		return err
	}
	return s.q(ctx).CreateRider(ctx, dbgen.CreateRiderParams{UserID: uid, Capacity: int32(capacity)})
}

func (s *Store) CreateRestaurant(ctx context.Context, id string, lat, lng float64) error {
	uid, err := toUUID(id)
	if err != nil {
		return err
	}
	return s.q(ctx).CreateRestaurant(ctx, dbgen.CreateRestaurantParams{UserID: uid, Lat: lat, Lng: lng})
}

func (s *Store) CreateCustomer(ctx context.Context, id string) error {
	uid, err := toUUID(id)
	if err != nil {
		return err
	}
	return s.q(ctx).CreateCustomer(ctx, uid)
}
