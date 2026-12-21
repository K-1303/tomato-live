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

	"github.com/tomato-live/backend/internal/handlers"
	"github.com/tomato-live/backend/internal/platform"
	"github.com/tomato-live/backend/internal/platform/config"
	"github.com/tomato-live/backend/internal/repo/postgres"
	"github.com/tomato-live/backend/internal/usecase"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	startupCtx, cancelStartup := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelStartup()

	db, err := platform.OpenPostgres(startupCtx, cfg.DatabaseURL, cfg.MigrationDir)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	redisClient, err := platform.OpenRedis(startupCtx, cfg.RedisURL)
	if err != nil {
		log.Fatal(err)
	}
	defer func() {
		if err := redisClient.Close(); err != nil {
			log.Printf("close redis client: %v", err)
		}
	}()

	store := postgres.NewStore(db)
	actorService := usecase.NewActors(store, store)
	handler := handlers.Server{
		DB:     db,
		Redis:  redisClient,
		Actors: handlers.NewEvalActors(actorService, cfg.JWTSecret, cfg.EvalActorsEnabled),
	}.Handler()
	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	serverErrors := make(chan error, 1)
	go func() {
		log.Printf("Tomato Live API listening on %s", cfg.HTTPAddr)
		serverErrors <- server.ListenAndServe()
	}()

	signalCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	select {
	case err := <-serverErrors:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("serve HTTP: %v", err)
		}
	case <-signalCtx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Fatalf("shutdown HTTP server: %v", err)
		}
	}
}
