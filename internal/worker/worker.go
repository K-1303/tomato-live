// Package worker is the queue entry point, parallel to handlers: decode and validate
// the payload, call a usecase, return an error to retry. No business rules.
// Usecases enqueue jobs (through a repo/redis queue) after their transaction commits.
//
// To add a job:
//
//	w.mux.HandleFunc(TaskDispatchOrder, w.dispatchOrder)
//
//	func (w *Worker) dispatchOrder(ctx context.Context, t *asynq.Task) error {
//	    var p struct{ OrderID string `json:"order_id"` }
//	    if err := json.Unmarshal(t.Payload(), &p); err != nil || p.OrderID == "" {
//	        return fmt.Errorf("bad payload: %w", asynq.SkipRetry)
//	    }
//	    return w.dispatch.OfferToNextRider(ctx, p.OrderID)
//	}
package worker

import (
	"fmt"

	"github.com/hibiken/asynq"
)

type Worker struct {
	server *asynq.Server
	mux    *asynq.ServeMux
}

// New builds a worker that reads jobs from the Redis at redisURL.
func New(redisURL string) (*Worker, error) {
	redisOpt, err := asynq.ParseRedisURI(redisURL)
	if err != nil {
		return nil, fmt.Errorf("parse redis url for worker: %w", err)
	}
	return &Worker{
		server: asynq.NewServer(redisOpt, asynq.Config{Concurrency: 20}),
		mux:    asynq.NewServeMux(),
	}, nil
}

func (w *Worker) Start() error { return w.server.Start(w.mux) }

// Stop waits for running jobs to finish.
func (w *Worker) Stop() { w.server.Shutdown() }
