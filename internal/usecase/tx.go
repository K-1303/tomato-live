package usecase

import "context"

// Tx runs fn in one transaction (commit on nil, else roll back); repo calls using its ctx join it.
// Enqueue jobs and publish events after Do returns.
type Tx interface {
	Do(ctx context.Context, fn func(ctx context.Context) error) error
}
