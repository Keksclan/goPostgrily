package postgrily

import (
	"errors"
	"testing"
	"time"
)

func TestConfig_ApplyDefaults(t *testing.T) {
	cfg := Config{DSN: "postgres://test"}
	cfg.applyDefaults()

	if cfg.MaxRetries != 6 {
		t.Errorf("MaxRetries = %d, want 6", cfg.MaxRetries)
	}
	if cfg.BaseBackoff != 100*time.Millisecond {
		t.Errorf("BaseBackoff = %v, want 100ms", cfg.BaseBackoff)
	}
	if cfg.MaxBackoff != 3*time.Second {
		t.Errorf("MaxBackoff = %v, want 3s", cfg.MaxBackoff)
	}
	if cfg.PingTimeout != 2*time.Second {
		t.Errorf("PingTimeout = %v, want 2s", cfg.PingTimeout)
	}
	if cfg.BreakerFailureThreshold != 5 {
		t.Errorf("BreakerFailureThreshold = %d, want 5", cfg.BreakerFailureThreshold)
	}
	if cfg.BreakerOpenDuration != 10*time.Second {
		t.Errorf("BreakerOpenDuration = %v, want 10s", cfg.BreakerOpenDuration)
	}
	if cfg.MaxOpenConns != 25 {
		t.Errorf("MaxOpenConns = %d, want 25", cfg.MaxOpenConns)
	}
	if cfg.MaxIdleConns != 5 {
		t.Errorf("MaxIdleConns = %d, want 5", cfg.MaxIdleConns)
	}
}

func TestConfig_ApplyDefaults_PreservesSet(t *testing.T) {
	cfg := Config{
		DSN:         "postgres://test",
		MaxRetries:  10,
		BaseBackoff: 200 * time.Millisecond,
	}
	cfg.applyDefaults()

	if cfg.MaxRetries != 10 {
		t.Errorf("MaxRetries = %d, want 10 (preserved)", cfg.MaxRetries)
	}
	if cfg.BaseBackoff != 200*time.Millisecond {
		t.Errorf("BaseBackoff = %v, want 200ms (preserved)", cfg.BaseBackoff)
	}
}

func TestConfig_Validate_DSNRequired(t *testing.T) {
	cfg := Config{}
	err := cfg.validate()
	if err == nil {
		t.Error("validate() = nil, want error for missing DSN")
	}
	if !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("validate() error = %v, want ErrInvalidConfig", err)
	}
}

func TestConfig_Validate_NegativeValues(t *testing.T) {
	tests := []struct {
		name   string
		modify func(*Config)
	}{
		{"MaxRetries", func(c *Config) { c.MaxRetries = -1 }},
		{"BaseBackoff", func(c *Config) { c.BaseBackoff = -1 }},
		{"MaxBackoff", func(c *Config) { c.MaxBackoff = -1 }},
		{"PingTimeout", func(c *Config) { c.PingTimeout = -1 }},
		{"BreakerFailureThreshold", func(c *Config) { c.BreakerFailureThreshold = -1 }},
		{"BreakerOpenDuration", func(c *Config) { c.BreakerOpenDuration = -1 }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Config{DSN: "postgres://test"}
			tt.modify(&cfg)
			err := cfg.validate()
			if err == nil {
				t.Errorf("validate() = nil, want error for negative %s", tt.name)
			}
			if !errors.Is(err, ErrInvalidConfig) {
				t.Errorf("validate() error = %v, want ErrInvalidConfig", err)
			}
		})
	}
}

func TestConfig_Validate_ValidConfig(t *testing.T) {
	cfg := Config{
		DSN:        "postgres://localhost:5432/test",
		MaxRetries: 3,
	}
	if err := cfg.validate(); err != nil {
		t.Errorf("validate() = %v, want nil", err)
	}
}
