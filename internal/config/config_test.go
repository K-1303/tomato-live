package config

import (
	"strings"
	"testing"
)

func setSecrets(t *testing.T) {
	t.Helper()
	t.Setenv("JWT_SECRET", strings.Repeat("x", 32))
	t.Setenv("WEBHOOK_SECRET", "whsec_aiopen_r2_test")
}

func TestLoadRequiresStrongJWTSecret(t *testing.T) {
	setSecrets(t)
	t.Setenv("JWT_SECRET", "short")
	if _, err := Load(); err == nil {
		t.Fatal("expected a short JWT secret to be rejected")
	}
}

func TestLoadRequiresWebhookSecret(t *testing.T) {
	for _, value := range []string{"", "short"} {
		setSecrets(t)
		t.Setenv("WEBHOOK_SECRET", value)
		if _, err := Load(); err == nil {
			t.Fatalf("expected WEBHOOK_SECRET %q to be rejected", value)
		}
	}
}

func TestLoadReadsWebhookSecret(t *testing.T) {
	setSecrets(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}

	if string(cfg.WebhookSecret) != "whsec_aiopen_r2_test" {
		t.Fatalf("got %q", cfg.WebhookSecret)
	}
}

func TestLoadGeminiSettings(t *testing.T) {
	setSecrets(t)
	t.Setenv("GEMINI_API_KEY", "test-key")
	t.Setenv("LLM_MODEL", "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.GeminiKey != "test-key" {
		t.Fatalf("GeminiKey = %q", cfg.GeminiKey)
	}
	if cfg.LLMModel != "gemini-helium" {
		t.Fatalf("LLMModel = %q", cfg.LLMModel)
	}
}

func TestLoadParsesEvalFeatureFlag(t *testing.T) {
	setSecrets(t)
	t.Setenv("EVAL_ACTORS_ENABLED", "true")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.EvalActorsEnabled {
		t.Fatal("expected evaluation actors to be enabled")
	}
}

func TestLoadRejectsInvalidEvalFeatureFlag(t *testing.T) {
	setSecrets(t)
	t.Setenv("EVAL_ACTORS_ENABLED", "enabled")
	if _, err := Load(); err == nil {
		t.Fatal("expected invalid evaluation flag to be rejected")
	}
}

func TestLoadDefaultsEvaluationActorsToDisabled(t *testing.T) {
	setSecrets(t)
	t.Setenv("EVAL_ACTORS_ENABLED", "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EvalActorsEnabled {
		t.Fatal("evaluation actors should be disabled by default")
	}
}
