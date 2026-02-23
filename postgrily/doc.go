// Package postgrily provides a resilient PostgreSQL database wrapper with automatic
// retries, circuit breaker pattern, and health monitoring.
//
// # Overview
//
// goPostgrily wraps the standard database/sql package to provide resilience features
// commonly needed in production environments:
//
//   - Automatic retry with exponential backoff for transient errors
//   - Circuit breaker to prevent cascading failures during database outages
//   - Health state tracking for observability and alerting
//   - Transaction helper with automatic rollback on error
//
// The library follows a "no panics" contract - all errors are returned, never panic.
//
// # Quick Start
//
// Create a DBGuard instance with a configuration:
//
//	cfg := postgrily.Config{
//	    DSN:                "postgres://user:pass@localhost:5432/mydb",
//	    MaxRetries:         6,
//	    BreakerEnabled:     true,
//	    RetryOnlyTransient: true,
//	}
//
//	guard, err := postgrily.New(cfg)
//	if err != nil {
//	    log.Fatal(err)
//	}
//	defer guard.Close()
//
// Execute queries with automatic retry:
//
//	ctx := context.Background()
//	_, err = guard.Exec(ctx, "INSERT INTO users (name) VALUES ($1)", "Alice")
//
// # Retry Behavior
//
// When a transient error occurs, the library retries with exponential backoff:
//
//	Attempt 0: immediate
//	Attempt 1: BaseBackoff (default 100ms)
//	Attempt 2: BaseBackoff * 2
//	...
//	Capped at MaxBackoff (default 3s)
//
// Transient errors include connection failures, timeouts, and temporary network issues.
// Non-transient errors (constraint violations, syntax errors) are not retried when
// RetryOnlyTransient is true.
//
// Context deadlines always take precedence - if the context expires, retry stops.
//
// # Circuit Breaker
//
// When enabled, the circuit breaker tracks consecutive failures and opens after
// reaching the threshold (default: 5 failures). While open, all operations
// immediately return [ErrBreakerOpen] without attempting the database call.
//
// After BreakerOpenDuration (default: 10s), the breaker enters half-open state
// and allows one request through. Success closes the breaker; failure reopens it.
//
// # Health Monitoring
//
// The [DBGuard.Health] method returns the current health state suitable for
// health check endpoints:
//
//	health := guard.Health()
//	if !health.OK {
//	    // Database is unhealthy
//	}
//
// Health states: "ok", "degraded" (half-open), "down", "breaker_open"
//
// # Transactions
//
// Use [DBGuard.WithTx] for transaction handling. Note that only BeginTx is retried;
// the transaction function itself is NOT retried to prevent accidentally repeating
// non-idempotent operations:
//
//	err := guard.WithTx(ctx, nil, func(ctx context.Context, tx *sql.Tx) error {
//	    // This function runs exactly once
//	    // Return error to rollback, nil to commit
//	    return tx.ExecContext(ctx, "UPDATE users SET active = true WHERE id = $1", id)
//	})
//
// # Security Considerations
//
// The library does not perform any logging to avoid accidentally exposing sensitive
// data (credentials in DSN, query parameters). Callers should implement their own
// logging with appropriate redaction.
//
// Always use parameterized queries (with $1, $2, etc.) to prevent SQL injection.
// The library cannot prevent injection if callers construct queries via string
// concatenation.
//
// See SECURITY_REVIEW.md in the repository for detailed security analysis.
package postgrily
