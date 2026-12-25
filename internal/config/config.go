package config

import (
	"fmt"
	"os"
	"strconv"
)

type Config struct {
	HTTPAddr          string
	DatabaseURL       string
	RedisURL          string
	JWTSecret         []byte
	WebhookSecret     []byte
	EvalActorsEnabled bool
	GeminiKey         string
	LLMModel          string
}

func Load() (Config, error) {
	cfg := Config{
		HTTPAddr:      envOr("HTTP_ADDR", ":8080"),
		DatabaseURL:   envOr("DATABASE_URL", "postgres://tomato:tomato@localhost:5432/tomato?sslmode=disable"),
		RedisURL:      envOr("REDIS_URL", "redis://localhost:6379/0"),
		JWTSecret:     []byte(os.Getenv("JWT_SECRET")),
		WebhookSecret: []byte(os.Getenv("WEBHOOK_SECRET")),
		GeminiKey:     envOr("GEMINI_API_KEY", ""),
		LLMModel:      envOr("LLM_MODEL", "gemini-helium"),
	}
	if len(cfg.JWTSecret) < 32 {
		return Config{}, fmt.Errorf("JWT_SECRET must be at least 32 bytes")
	}
	if len(cfg.WebhookSecret) < 16 {
		return Config{}, fmt.Errorf("WEBHOOK_SECRET must be at least 16 bytes")
	}

	evalEnabled, err := strconv.ParseBool(envOr("EVAL_ACTORS_ENABLED", "false"))
	if err != nil {
		return Config{}, fmt.Errorf("EVAL_ACTORS_ENABLED must be true or false: %w", err)
	}
	cfg.EvalActorsEnabled = evalEnabled
	return cfg, nil
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
