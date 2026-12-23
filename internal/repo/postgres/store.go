// Package postgres is the database repo. SQL lives in db/queries (sqlc generates dbgen).
package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/tomato-live/backend/internal/repo/postgres/dbgen"
)

type txKey struct{}

type Store struct {
	pool *pgxpool.Pool
}

func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// Do implements usecase.Tx; it joins a transaction already in ctx.
func (s *Store) Do(ctx context.Context, fn func(ctx context.Context) error) error {
	if _, ok := ctx.Value(txKey{}).(pgx.Tx); ok {
		return fn(ctx)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }() // no-op after commit
	if err := fn(context.WithValue(ctx, txKey{}, tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

// q uses the transaction in ctx, else the pool.
func (s *Store) q(ctx context.Context) *dbgen.Queries {
	if tx, ok := ctx.Value(txKey{}).(pgx.Tx); ok {
		return dbgen.New(tx)
	}
	return dbgen.New(s.pool)
}

func toUUID(id string) (pgtype.UUID, error) {
	var u pgtype.UUID
	if err := u.Scan(id); err != nil {
		return u, errors.Join(fmt.Errorf("invalid uuid %q", id), err)
	}
	return u, nil
}
