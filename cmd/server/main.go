// Command server runs the API and the worker in one process.
// Wiring: config → connections → repos → usecases → handlers / worker.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/tomato-live/backend/db/migrations"
	"github.com/tomato-live/backend/internal/config"
	"github.com/tomato-live/backend/internal/handlers"
	"github.com/tomato-live/backend/internal/platform"
	"github.com/tomato-live/backend/internal/repo/external"
	"github.com/tomato-live/backend/internal/repo/postgres"
	redisrepo "github.com/tomato-live/backend/internal/repo/redis"
	"github.com/tomato-live/backend/internal/usecase"
	"github.com/tomato-live/backend/internal/worker"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	// Connections
	startCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db, err := platform.OpenPostgres(startCtx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := platform.Migrate(startCtx, db, migrations.FS); err != nil {
		return err
	}
	rdb, err := platform.OpenRedis(startCtx, cfg.RedisURL)
	if err != nil {
		return err
	}
	defer rdb.Close()

	// Repos (add repo/redis and repo/external here)
	store := postgres.NewStore(db)
	locationRepo := redisrepo.NewLocations(rdb, "")
	queue := redisrepo.NewQueue(rdb)
	events := redisrepo.NewEvents(rdb, "")
	llm := external.NewLLM(cfg.GeminiKey, cfg.LLMModel)

	// Usecases
	auth := usecase.NewAuth(cfg.JWTSecret)
	actors := usecase.NewActors(store, store, auth)
	orders := usecase.NewOrders(store, store, queue, events, store)
	payments := usecase.NewPayments(store, store, cfg.WebhookSecret)
	locations := usecase.NewLocations(locationRepo, events)
	dispatch := usecase.NewDispatch(store, store, locationRepo, queue, events)
	tracking := usecase.NewTracking(store, locationRepo, events)
	support := usecase.NewSupport(store, locationRepo, llm)

	// Entry points: handlers and worker
	router := handlers.NewRouter(handlers.Deps{
		Ready: func(ctx context.Context) error {
			if err := db.Ping(ctx); err != nil {
				return err
			}
			return rdb.Ping(ctx).Err()
		},
		Auth:        auth,
		Actors:      actors,
		Orders:      orders,
		Payments:    payments,
		Locations:   locations,
		Dispatch:    dispatch,
		Tracking:    tracking,
		Support:     support,
		EvalEnabled: cfg.EvalActorsEnabled,
	})
	jobs, err := worker.New(cfg.RedisURL, dispatch)
	if err != nil {
		return err
	}
	if err := jobs.Start(); err != nil {
		return err
	}
	defer jobs.Stop()

	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	serveErr := make(chan error, 1)
	go func() {
		log.Printf("Tomato Live listening on %s", cfg.HTTPAddr)
		serveErr <- server.ListenAndServe()
	}()

	stop, done := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer done()
	select {
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-stop.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return server.Shutdown(shutdownCtx)
	}
	return nil
}
