package config

import (
	"strings"
	"testing"
)

func TestLoadRequiresStrongJWTSecret(t *testing.T) {
	t.Setenv("JWT_SECRET", "short")
	if _, err := Load(); err == nil {
		t.Fatal("expected a short JWT secret to be rejected")
	}
}

func TestLoadParsesEvalFeatureFlag(t *testing.T) {
	t.Setenv("JWT_SECRET", strings.Repeat("x", 32))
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
	t.Setenv("JWT_SECRET", strings.Repeat("x", 32))
	t.Setenv("EVAL_ACTORS_ENABLED", "enabled")
	if _, err := Load(); err == nil {
		t.Fatal("expected invalid evaluation flag to be rejected")
	}
}

func TestLoadDefaultsEvaluationActorsToDisabled(t *testing.T) {
	t.Setenv("JWT_SECRET", strings.Repeat("x", 32))
	t.Setenv("EVAL_ACTORS_ENABLED", "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EvalActorsEnabled {
		t.Fatal("evaluation actors should be disabled by default")
	}
}
