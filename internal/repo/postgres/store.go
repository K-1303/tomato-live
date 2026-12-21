package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/tomato-live/backend/internal/domain"
	"github.com/tomato-live/backend/internal/repo/postgres/dbgen"
	"github.com/tomato-live/backend/internal/usecase"
)

type txKey struct{}

type Store struct {
	pool *pgxpool.Pool
}

func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

func (s *Store) Begin(ctx context.Context) (context.Context, usecase.Transaction, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, nil, err
	}
	return context.WithValue(ctx, txKey{}, tx), tx, nil
}

func (s *Store) CreateUser(ctx context.Context, id string, role domain.Role) error {
	queries, dbID, err := s.queries(ctx, id)
	if err != nil {
		return err
	}
	return queries.CreateUser(ctx, dbgen.CreateUserParams{ID: dbID, Role: string(role)})
}

func (s *Store) CreateRider(ctx context.Context, id string, capacity int) error {
	queries, dbID, err := s.queries(ctx, id)
	if err != nil {
		return err
	}
	return queries.CreateRider(ctx, dbgen.CreateRiderParams{UserID: dbID, Capacity: int32(capacity)})
}

func (s *Store) CreateRestaurant(ctx context.Context, id string, lat, lng float64) error {
	queries, dbID, err := s.queries(ctx, id)
	if err != nil {
		return err
	}
	return queries.CreateRestaurant(ctx, dbgen.CreateRestaurantParams{UserID: dbID, Lat: lat, Lng: lng})
}

func (s *Store) CreateCustomer(ctx context.Context, id string) error {
	queries, dbID, err := s.queries(ctx, id)
	if err != nil {
		return err
	}
	return queries.CreateCustomer(ctx, dbID)
}

func (s *Store) queries(ctx context.Context, id string) (*dbgen.Queries, pgtype.UUID, error) {
	tx, ok := ctx.Value(txKey{}).(pgx.Tx)
	if !ok {
		return nil, pgtype.UUID{}, fmt.Errorf("postgres transaction missing from context")
	}
	var dbID pgtype.UUID
	if err := dbID.Scan(id); err != nil {
		return nil, pgtype.UUID{}, fmt.Errorf("parse actor ID: %w", err)
	}
	return dbgen.New(tx), dbID, nil
}

var _ usecase.TransactionManager = (*Store)(nil)
var _ usecase.ActorRepository = (*Store)(nil)
