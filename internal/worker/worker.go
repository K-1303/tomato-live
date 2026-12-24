// Package worker is the queue entry point, parallel to handlers: decode and validate
// the payload, call a usecase, return an error to retry. No business rules.
// Usecases enqueue jobs (through a repo/redis queue) after their transaction commits.
// To add a job: name and payload in domain/job.go, a method like offerOrder in dispatch.go,
// and a HandleFunc line in New.
package worker

import (
	"fmt"
	"time"

	"github.com/hibiken/asynq"
	"github.com/tomato-live/backend/internal/domain"
)

const sweepEvery = 10 * time.Second

type Worker struct {
	server    *asynq.Server
	scheduler *asynq.Scheduler
	mux       *asynq.ServeMux
	dispatch  DispatchJobs
}

// New builds a worker that reads jobs from the Redis at redisURL.
func New(redisURL string, dispatch DispatchJobs) (*Worker, error) {
	redisOpt, err := asynq.ParseRedisURI(redisURL)
	if err != nil {
		return nil, fmt.Errorf("parse redis url for worker: %w", err)
	}
	w := &Worker{
		server:    asynq.NewServer(redisOpt, asynq.Config{Concurrency: 20}),
		scheduler: asynq.NewScheduler(redisOpt, nil),
		mux:       asynq.NewServeMux(),
		dispatch:  dispatch,
	}
	w.mux.HandleFunc(domain.JobOfferOrder, w.offerOrder)
	w.mux.HandleFunc(domain.JobExpireOffer, w.expireOffer)
	w.mux.HandleFunc(domain.JobSweepDispatch, w.sweep)
	// Unique keeps several server instances from queueing the same tick twice.
	if _, err := w.scheduler.Register("@every "+sweepEvery.String(), asynq.NewTask(domain.JobSweepDispatch, nil),
		asynq.Unique(sweepEvery-time.Second)); err != nil {
		return nil, fmt.Errorf("schedule dispatch sweep: %w", err)
	}
	return w, nil
}

func (w *Worker) Start() error {
	if err := w.server.Start(w.mux); err != nil {
		return err
	}
	return w.scheduler.Start()
}

// Stop waits for running jobs to finish.
func (w *Worker) Stop() {
	w.scheduler.Shutdown()
	w.server.Shutdown()
}
