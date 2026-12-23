package usecase

import "context"

// Tx runs fn inside one database transaction: commit if fn returns nil,
// roll back otherwise. Repo calls made with the ctx passed to fn join it.
//
// Do side effects (enqueue a job, publish an event) AFTER Do returns, so they
// only happen for committed data.
type Tx interface {
	Do(ctx context.Context, fn func(ctx context.Context) error) error
}
