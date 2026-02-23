package postgrily

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/keksclan/goPostgrily/internal/backoff"
	"github.com/keksclan/goPostgrily/internal/breaker"

	_ "github.com/jackc/pgx/v5/stdlib" // PostgreSQL driver
)

// HealthState represents the current health status of the database connection.
type HealthState struct {
	OK                  bool      `json:"ok"`
	State               string    `json:"state"` // "ok", "degraded", "down", "breaker_open"
	LastError           string    `json:"last_error,omitempty"`
	LastSuccess         time.Time `json:"last_success,omitzero"`
	LastFailure         time.Time `json:"last_failure,omitzero"`
	ConsecutiveFailures int       `json:"consecutive_failures"`
}

// DBGuard wraps a sql.DB connection with resilience features including
// automatic retries, circuit breaker, and health monitoring.
type DBGuard struct {
	db     *sql.DB
	config Config

	mu          sync.RWMutex
	breaker     *breaker.Breaker
	lastSuccess time.Time
	lastFailure time.Time
	lastError   error
}

// New creates a new DBGuard with the given configuration.
// It validates the config, opens the database connection, and performs an initial ping.
// Returns an error if configuration is invalid or the database cannot be reached.
func New(cfg Config) (*DBGuard, error) {
	cfg.applyDefaults()

	if err := cfg.validate(); err != nil {
		return nil, err
	}

	db, err := sql.Open("pgx", cfg.DSN)
	if err != nil {
		return nil, fmt.Errorf("postgrily: failed to open database: %w", err)
	}

	// Configure connection pool
	db.SetMaxOpenConns(cfg.MaxOpenConns)
	db.SetMaxIdleConns(cfg.MaxIdleConns)
	db.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	db.SetConnMaxIdleTime(cfg.ConnMaxIdleTime)

	g := &DBGuard{
		db:     db,
		config: cfg,
	}

	if cfg.BreakerEnabled {
		g.breaker = breaker.New(cfg.BreakerFailureThreshold, cfg.BreakerOpenDuration)
	}

	// Perform initial ping with timeout
	ctx, cancel := context.WithTimeout(context.Background(), cfg.PingTimeout)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		_ = db.Close() // Clean up on failure
		return nil, fmt.Errorf("postgrily: initial ping failed: %w", err)
	}

	g.recordSuccess()
	return g, nil
}

// DB returns the underlying *sql.DB instance.
func (g *DBGuard) DB() *sql.DB {
	return g.db
}

// Close closes the database connection.
func (g *DBGuard) Close() error {
	if g.db == nil {
		return nil
	}
	return g.db.Close()
}

// Health returns the current health state of the database connection.
func (g *DBGuard) Health() HealthState {
	g.mu.RLock()
	defer g.mu.RUnlock()

	state := HealthState{
		LastSuccess: g.lastSuccess,
		LastFailure: g.lastFailure,
	}

	if g.lastError != nil {
		state.LastError = g.lastError.Error()
	}

	if g.breaker != nil {
		state.ConsecutiveFailures = g.breaker.ConsecutiveFailures()
		switch g.breaker.State() {
		case breaker.StateOpen:
			state.OK = false
			state.State = "breaker_open"
			return state
		case breaker.StateHalfOpen:
			state.OK = true
			state.State = "degraded"
		default:
			// closed
		}
	}

	// Determine overall state
	if g.lastError == nil || g.lastSuccess.After(g.lastFailure) {
		state.OK = true
		if state.State == "" {
			state.State = "ok"
		}
	} else {
		state.OK = false
		state.State = "down"
	}

	return state
}

// Ping checks the database connection and updates health state.
func (g *DBGuard) Ping(ctx context.Context) error {
	// Create timeout context if not already set
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, g.config.PingTimeout)
		defer cancel()
	}

	err := g.db.PingContext(ctx)
	if err != nil {
		g.recordFailure(err)
		return fmt.Errorf("postgrily: ping failed: %w", err)
	}
	g.recordSuccess()
	return nil
}

// WithRetry executes a function with retry logic and optional circuit breaker.
// The function fn will be called up to MaxRetries+1 times with exponential backoff.
// If the circuit breaker is enabled and open, returns ErrBreakerOpen immediately.
func (g *DBGuard) WithRetry(ctx context.Context, opName string, fn func(ctx context.Context, db *sql.DB) error) error {
	// Check circuit breaker first
	if g.breaker != nil && !g.breaker.Allow() {
		return fmt.Errorf("postgrily: %s: %w", opName, ErrBreakerOpen)
	}

	var lastErr error
	for attempt := range g.config.MaxRetries + 1 {
		// Check context before each attempt
		if err := ctx.Err(); err != nil {
			if lastErr != nil {
				return fmt.Errorf("postgrily: %s: context done after %d attempts: %w (last error: %v)", opName, attempt, err, lastErr)
			}
			return fmt.Errorf("postgrily: %s: context done: %w", opName, err)
		}

		// Execute the function
		err := fn(ctx, g.db)
		if err == nil {
			g.recordSuccess()
			if g.breaker != nil {
				g.breaker.RecordSuccess()
			}
			return nil
		}

		lastErr = err

		// Check if error is retryable
		shouldRetry := !g.config.RetryOnlyTransient || isTransient(err)
		if !shouldRetry {
			g.recordFailure(err)
			return fmt.Errorf("postgrily: %s: %w: %w", opName, ErrNonRetryable, err)
		}

		// Context errors are never retryable
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			g.recordFailure(err)
			return fmt.Errorf("postgrily: %s: %w", opName, err)
		}

		// Record transient failure
		g.recordFailure(err)
		if g.breaker != nil {
			g.breaker.RecordFailure()
			// Re-check breaker after recording failure
			if !g.breaker.Allow() {
				return fmt.Errorf("postgrily: %s: %w (last error: %v)", opName, ErrBreakerOpen, err)
			}
		}

		// Don't wait after the last attempt
		if attempt >= g.config.MaxRetries {
			break
		}

		// Calculate backoff and wait
		wait := backoff.Calculate(attempt, g.config.BaseBackoff, g.config.MaxBackoff, g.config.Jitter)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("postgrily: %s: context done while waiting to retry: %w (last error: %v)", opName, ctx.Err(), lastErr)
		case <-timer.C:
			// Continue to next attempt
		}
	}

	return fmt.Errorf("postgrily: %s: max retries exceeded: %w", opName, lastErr)
}

// Exec executes a query without returning rows, with retry logic.
func (g *DBGuard) Exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	var result sql.Result
	err := g.WithRetry(ctx, "exec", func(ctx context.Context, db *sql.DB) error {
		var err error
		result, err = db.ExecContext(ctx, query, args...)
		return err
	})
	return result, err
}

// Query executes a query that returns rows, with retry logic.
// Note: Rows must be closed by the caller.
func (g *DBGuard) Query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	var rows *sql.Rows
	err := g.WithRetry(ctx, "query", func(ctx context.Context, db *sql.DB) error {
		var err error
		rows, err = db.QueryContext(ctx, query, args...)
		return err
	})
	return rows, err
}

// QueryRow executes a query that returns at most one row.
// Note: This does not use retry logic directly because Row.Scan() is where errors occur.
// Use ScanRow for retry-capable single-row queries.
func (g *DBGuard) QueryRow(ctx context.Context, query string, args ...any) *sql.Row {
	return g.db.QueryRowContext(ctx, query, args...)
}

// ScanRow executes a single-row query with retry logic around the scan.
// rowFn should return a *sql.Row (typically from QueryRowContext).
// scanFn should scan the row into destination variables.
func (g *DBGuard) ScanRow(ctx context.Context, opName string, rowFn func(ctx context.Context, db *sql.DB) *sql.Row, scanFn func(*sql.Row) error) error {
	return g.WithRetry(ctx, opName, func(ctx context.Context, db *sql.DB) error {
		row := rowFn(ctx, db)
		return scanFn(row)
	})
}

// WithTx executes a function within a database transaction.
// The transaction is committed on success and rolled back on error.
// Retry logic is applied to BeginTx only.
func (g *DBGuard) WithTx(ctx context.Context, opts *sql.TxOptions, fn func(ctx context.Context, tx *sql.Tx) error) error {
	var tx *sql.Tx

	// Begin transaction with retry
	err := g.WithRetry(ctx, "begin_tx", func(ctx context.Context, db *sql.DB) error {
		var err error
		tx, err = db.BeginTx(ctx, opts)
		return err
	})
	if err != nil {
		return err
	}

	// Execute the transaction function
	fnErr := fn(ctx, tx)

	// Handle commit/rollback
	if fnErr != nil {
		// Rollback on error
		rbErr := tx.Rollback()
		if rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			return fmt.Errorf("postgrily: transaction failed: %w (rollback error: %v)", fnErr, rbErr)
		}
		return fmt.Errorf("postgrily: transaction failed: %w", fnErr)
	}

	// Check context before commit - don't commit if cancelled
	if ctx.Err() != nil {
		_ = tx.Rollback()
		return fmt.Errorf("postgrily: context cancelled before commit: %w", ctx.Err())
	}

	// Commit
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("postgrily: commit failed: %w", err)
	}

	return nil
}

// recordSuccess updates health state on successful operation.
func (g *DBGuard) recordSuccess() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.lastSuccess = time.Now()
	g.lastError = nil
}

// recordFailure updates health state on failed operation.
func (g *DBGuard) recordFailure(err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.lastFailure = time.Now()
	g.lastError = err
}
