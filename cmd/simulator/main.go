package main

import (
	"context"
	"flag"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"
)

type config struct {
	baseURL       string
	webhookSecret string
	riders        int
	orders        int
	duration      time.Duration
}

func main() {
	secret := os.Getenv("WEBHOOK_SECRET")
	if secret == "" {
		secret = "whsec_aiopen_r2_test"
	}
	cfg := config{}
	flag.StringVar(&cfg.baseURL, "base-url", "http://localhost:8080", "API base URL")
	flag.StringVar(&cfg.webhookSecret, "webhook-secret", secret, "payment webhook signing secret")
	flag.IntVar(&cfg.riders, "riders", 100, "number of rider actors")
	flag.IntVar(&cfg.orders, "orders", 200, "number of orders")
	flag.DurationVar(&cfg.duration, "duration", 2*time.Minute, "time over which orders are created")
	flag.Parse()

	if err := validateConfig(cfg); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	cfg.baseURL = strings.TrimRight(cfg.baseURL, "/")

	ctx, cancel := context.WithTimeout(context.Background(), cfg.duration+30*time.Second)
	defer cancel()
	sim := newSimulator(cfg)
	err := sim.run(ctx)
	sim.report()
	if err != nil {
		fmt.Fprintln(os.Stderr, "simulation failed:", err)
		os.Exit(1)
	}
}

func validateConfig(cfg config) error {
	u, err := url.ParseRequestURI(cfg.baseURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("-base-url must be an absolute HTTP or HTTPS URL")
	}
	switch {
	case len(cfg.webhookSecret) < 16:
		return fmt.Errorf("-webhook-secret must be at least 16 bytes")
	case cfg.riders < 1 || cfg.riders > 500:
		return fmt.Errorf("-riders must be between 1 and 500")
	case cfg.orders < 1 || cfg.orders > 500:
		return fmt.Errorf("-orders must be between 1 and 500")
	case cfg.duration <= 0:
		return fmt.Errorf("-duration must be positive")
	}
	return nil
}
