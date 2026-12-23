// Package worker is the second way into the system (the first is handlers).
// A job handler does exactly what an HTTP handler does: decode and validate the
// payload, call a usecase, return an error to have the job retried. No business
// rules here.
//
// Jobs are enqueued by a usecase through a queue interface implemented in
// repo/redis (after its DB transaction commits), never inside an HTTP request's
// critical path.
//
// To add a job:
//
//	w.mux.HandleFunc(TaskDispatchOrder, w.dispatchOrder)
//
//	func (w *Worker) dispatchOrder(ctx context.Context, t *asynq.Task) error {
//	    var p struct{ OrderID string `json:"order_id"` }
//	    if err := json.Unmarshal(t.Payload(), &p); err != nil || p.OrderID == "" {
//	        return fmt.Errorf("bad payload: %w", asynq.SkipRetry) // retrying cannot fix it
//	    }
//	    return w.dispatch.OfferToNextRider(ctx, p.OrderID) // a usecase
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
// Usecases it calls are passed in here as the job handlers are added.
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

// Start begins processing jobs in the background.
func (w *Worker) Start() error { return w.server.Start(w.mux) }

// Stop waits for running jobs to finish, then stops.
func (w *Worker) Stop() { w.server.Shutdown() }
