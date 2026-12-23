// Package postgres is the database repo: every SQL statement lives in
// db/queries (compiled by sqlc into ./dbgen); this package only calls them.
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

// Do implements usecase.Tx. If ctx already carries a transaction, fn simply joins it.
func (s *Store) Do(ctx context.Context, fn func(ctx context.Context) error) error {
	if _, ok := ctx.Value(txKey{}).(pgx.Tx); ok {
		return fn(ctx)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }() // no-op after a successful commit
	if err := fn(context.WithValue(ctx, txKey{}, tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

// q returns the sqlc queries bound to the transaction in ctx, or to the pool outside one.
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
