package postgrily

import (
	"fmt"
	"time"
)

// Config holds the configuration for DBGuard.
// Only DSN is required; all other fields have sensible defaults.
type Config struct {
	// DSN is the PostgreSQL connection string (required).
	// Format: postgres://user:password@host:port/database?sslmode=disable
	// Security: Never log this value as it may contain credentials.
	DSN string

	// MaxOpenConns sets the maximum number of open connections to the database.
	// Default: 25. Set based on your workload and PostgreSQL's max_connections.
	MaxOpenConns int

	// MaxIdleConns sets the maximum number of idle connections in the pool.
	// Default: 5. Should be less than or equal to MaxOpenConns.
	MaxIdleConns int

	// ConnMaxLifetime sets the maximum lifetime of a connection.
	// Default: 5 minutes. Helps with load balancer connection draining.
	ConnMaxLifetime time.Duration

	// ConnMaxIdleTime sets the maximum time a connection can be idle.
	// Default: 1 minute. Connections idle longer are closed.
	ConnMaxIdleTime time.Duration

	// MaxRetries is the maximum number of retry attempts for transient errors.
	// Default: 6. Total attempts = MaxRetries + 1.
	// Set considering your context timeout - retries will stop when context expires.
	MaxRetries int

	// BaseBackoff is the initial backoff duration between retry attempts.
	// Default: 100ms. Backoff grows exponentially: base, base*2, base*4, ...
	BaseBackoff time.Duration

	// MaxBackoff is the maximum backoff duration (cap on exponential growth).
	// Default: 3 seconds.
	MaxBackoff time.Duration

	// Jitter adds ±20% random variation to backoff durations.
	// Default: false. Recommended true in production to prevent thundering herd.
	Jitter bool

	// PingTimeout is the timeout for Ping operations.
	// Default: 2 seconds. Used by Ping() and initial connection check.
	PingTimeout time.Duration

	// BreakerEnabled enables the circuit breaker pattern.
	// Default: false. When enabled, consecutive failures will trip the breaker.
	BreakerEnabled bool

	// BreakerFailureThreshold is the number of consecutive failures before opening.
	// Default: 5. Only used when BreakerEnabled is true.
	BreakerFailureThreshold int

	// BreakerOpenDuration is how long the breaker stays open before allowing a test request.
	// Default: 10 seconds. After this, one request is allowed through (half-open state).
	BreakerOpenDuration time.Duration

	// RetryOnlyTransient limits retries to transient errors (network, connection issues).
	// Default: false (retry all errors except context cancellation).
	// When true: syntax errors, constraint violations, etc. are NOT retried.
	// Recommended true in production to avoid retrying programmer errors.
	RetryOnlyTransient bool
}

// applyDefaults fills in zero values with sensible defaults.
func (c *Config) applyDefaults() {
	if c.MaxRetries == 0 {
		c.MaxRetries = 6
	}
	if c.BaseBackoff == 0 {
		c.BaseBackoff = 100 * time.Millisecond
	}
	if c.MaxBackoff == 0 {
		c.MaxBackoff = 3 * time.Second
	}
	if c.PingTimeout == 0 {
		c.PingTimeout = 2 * time.Second
	}
	if c.BreakerFailureThreshold == 0 {
		c.BreakerFailureThreshold = 5
	}
	if c.BreakerOpenDuration == 0 {
		c.BreakerOpenDuration = 10 * time.Second
	}
	if c.MaxOpenConns == 0 {
		c.MaxOpenConns = 25
	}
	if c.MaxIdleConns == 0 {
		c.MaxIdleConns = 5
	}
	if c.ConnMaxLifetime == 0 {
		c.ConnMaxLifetime = 5 * time.Minute
	}
	if c.ConnMaxIdleTime == 0 {
		c.ConnMaxIdleTime = 1 * time.Minute
	}
}

// validate checks that the config has required fields and valid values.
func (c *Config) validate() error {
	if c.DSN == "" {
		return fmt.Errorf("%w: DSN is required", ErrInvalidConfig)
	}
	if c.MaxRetries < 0 {
		return fmt.Errorf("%w: MaxRetries must be non-negative", ErrInvalidConfig)
	}
	if c.BaseBackoff < 0 {
		return fmt.Errorf("%w: BaseBackoff must be non-negative", ErrInvalidConfig)
	}
	if c.MaxBackoff < 0 {
		return fmt.Errorf("%w: MaxBackoff must be non-negative", ErrInvalidConfig)
	}
	if c.PingTimeout < 0 {
		return fmt.Errorf("%w: PingTimeout must be non-negative", ErrInvalidConfig)
	}
	if c.BreakerFailureThreshold < 0 {
		return fmt.Errorf("%w: BreakerFailureThreshold must be non-negative", ErrInvalidConfig)
	}
	if c.BreakerOpenDuration < 0 {
		return fmt.Errorf("%w: BreakerOpenDuration must be non-negative", ErrInvalidConfig)
	}
	return nil
}
