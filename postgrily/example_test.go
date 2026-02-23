package postgrily_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/keksclan/goPostgrily/postgrily"
)

// ExampleNew_basic demonstrates the minimal setup to create a DBGuard.
// This example shows the simplest configuration with only DSN specified.
func ExampleNew_basic() {
	// Minimal configuration - only DSN is required
	cfg := postgrily.Config{
		DSN: "postgres://user:password@localhost:5432/mydb?sslmode=disable",
	}

	// Create the guarded database connection
	// New validates config, opens connection, and performs initial ping
	guard, err := postgrily.New(cfg)
	if err != nil {
		fmt.Printf("Failed to connect: %v\n", err)
		return
	}
	defer guard.Close()

	// All other settings use defaults:
	// - MaxRetries: 6
	// - BaseBackoff: 100ms
	// - MaxBackoff: 3s
	// - MaxOpenConns: 25
	// - MaxIdleConns: 5

	fmt.Println("Connected successfully")
}

// ExampleNew_production demonstrates production-ready configuration.
func ExampleNew_production() {
	cfg := postgrily.Config{
		DSN: "postgres://user:password@localhost:5432/mydb?sslmode=require",

		// Connection pool tuning
		MaxOpenConns:    25,
		MaxIdleConns:    10,
		ConnMaxLifetime: 30 * time.Minute,
		ConnMaxIdleTime: 5 * time.Minute,

		// Aggressive retry with jitter to prevent thundering herd
		MaxRetries:  6,
		BaseBackoff: 100 * time.Millisecond,
		MaxBackoff:  5 * time.Second,
		Jitter:      true,

		// Only retry transient errors (not syntax errors, constraint violations)
		RetryOnlyTransient: true,

		// Enable circuit breaker to prevent cascade failures
		BreakerEnabled:          true,
		BreakerFailureThreshold: 5,
		BreakerOpenDuration:     30 * time.Second,

		PingTimeout: 5 * time.Second,
	}

	guard, err := postgrily.New(cfg)
	if err != nil {
		fmt.Printf("Failed to connect: %v\n", err)
		return
	}
	defer guard.Close()

	fmt.Println("Production setup complete")
}

// ExampleDBGuard_Exec demonstrates executing INSERT, UPDATE, DELETE with retry.
func ExampleDBGuard_Exec() {
	cfg := postgrily.Config{DSN: "postgres://localhost/mydb"}
	guard, err := postgrily.New(cfg)
	if err != nil {
		fmt.Printf("Failed: %v\n", err)
		return
	}
	defer guard.Close()

	ctx := context.Background()

	// INSERT with parameterized query
	// IMPORTANT: Always use $1, $2 placeholders - never string concatenation
	result, err := guard.Exec(ctx, "INSERT INTO users (name, email) VALUES ($1, $2)", "Alice", "alice@example.com")
	if err != nil {
		fmt.Printf("Insert failed: %v\n", err)
		return
	}

	rowsAffected, _ := result.RowsAffected()
	fmt.Printf("Inserted %d row(s)\n", rowsAffected)

	// UPDATE
	_, err = guard.Exec(ctx, "UPDATE users SET active = $1 WHERE email = $2", true, "alice@example.com")
	if err != nil {
		fmt.Printf("Update failed: %v\n", err)
	}

	// DELETE
	_, err = guard.Exec(ctx, "DELETE FROM users WHERE active = $1", false)
	if err != nil {
		fmt.Printf("Delete failed: %v\n", err)
	}
}

// ExampleDBGuard_Query demonstrates querying multiple rows with proper cleanup.
func ExampleDBGuard_Query() {
	cfg := postgrily.Config{DSN: "postgres://localhost/mydb"}
	guard, err := postgrily.New(cfg)
	if err != nil {
		fmt.Printf("Failed: %v\n", err)
		return
	}
	defer guard.Close()

	ctx := context.Background()

	// Query with retry on transient errors
	rows, err := guard.Query(ctx, "SELECT id, name FROM users WHERE active = $1", true)
	if err != nil {
		fmt.Printf("Query failed: %v\n", err)
		return
	}
	// CRITICAL: Always close rows when done
	defer rows.Close()

	// Iterate over results
	for rows.Next() {
		var id int
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			fmt.Printf("Scan failed: %v\n", err)
			return
		}
		fmt.Printf("User %d: %s\n", id, name)
	}

	// Check for errors during iteration
	if err := rows.Err(); err != nil {
		fmt.Printf("Iteration error: %v\n", err)
	}
}

// ExampleDBGuard_ScanRow demonstrates single-row queries with retry around scan.
func ExampleDBGuard_ScanRow() {
	cfg := postgrily.Config{DSN: "postgres://localhost/mydb"}
	guard, err := postgrily.New(cfg)
	if err != nil {
		fmt.Printf("Failed: %v\n", err)
		return
	}
	defer guard.Close()

	ctx := context.Background()

	// ScanRow wraps the entire query+scan in retry logic
	var count int
	err = guard.ScanRow(ctx, "count_active_users",
		func(ctx context.Context, db *sql.DB) *sql.Row {
			return db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE active = $1", true)
		},
		func(row *sql.Row) error {
			return row.Scan(&count)
		},
	)

	if err != nil {
		fmt.Printf("Count failed: %v\n", err)
		return
	}
	fmt.Printf("Active users: %d\n", count)
}

// ExampleDBGuard_WithTx demonstrates transaction handling with automatic rollback.
func ExampleDBGuard_WithTx() {
	cfg := postgrily.Config{DSN: "postgres://localhost/mydb"}
	guard, err := postgrily.New(cfg)
	if err != nil {
		fmt.Printf("Failed: %v\n", err)
		return
	}
	defer guard.Close()

	ctx := context.Background()

	// WithTx handles commit/rollback automatically:
	// - Returns nil: transaction is committed
	// - Returns error: transaction is rolled back
	// - Context cancelled: transaction is rolled back
	//
	// NOTE: Only BeginTx is retried, NOT your function.
	// This prevents accidentally repeating non-idempotent operations.
	err = guard.WithTx(ctx, nil, func(ctx context.Context, tx *sql.Tx) error {
		// Transfer money from account 1 to account 2
		_, err := tx.ExecContext(ctx,
			"UPDATE accounts SET balance = balance - $1 WHERE id = $2",
			100, 1)
		if err != nil {
			return err // triggers rollback
		}

		_, err = tx.ExecContext(ctx,
			"UPDATE accounts SET balance = balance + $1 WHERE id = $2",
			100, 2)
		if err != nil {
			return err // triggers rollback
		}

		// Log the transfer
		_, err = tx.ExecContext(ctx,
			"INSERT INTO transfers (from_id, to_id, amount) VALUES ($1, $2, $3)",
			1, 2, 100)
		return err // nil = commit, error = rollback
	})

	if err != nil {
		fmt.Printf("Transfer failed: %v\n", err)
		return
	}
	fmt.Println("Transfer completed successfully")
}

// ExampleDBGuard_WithTx_options demonstrates transactions with custom options.
func ExampleDBGuard_WithTx_options() {
	cfg := postgrily.Config{DSN: "postgres://localhost/mydb"}
	guard, err := postgrily.New(cfg)
	if err != nil {
		fmt.Printf("Failed: %v\n", err)
		return
	}
	defer guard.Close()

	ctx := context.Background()

	// Use TxOptions for custom isolation level or read-only transactions
	opts := &sql.TxOptions{
		Isolation: sql.LevelSerializable,
		ReadOnly:  false,
	}

	err = guard.WithTx(ctx, opts, func(ctx context.Context, tx *sql.Tx) error {
		// Operations in serializable isolation
		_, err := tx.ExecContext(ctx, "UPDATE inventory SET quantity = quantity - 1 WHERE id = $1", 42)
		return err
	})

	if err != nil {
		fmt.Printf("Transaction failed: %v\n", err)
	}
}

// ExampleDBGuard_WithRetry demonstrates custom operations with retry logic.
func ExampleDBGuard_WithRetry() {
	cfg := postgrily.Config{DSN: "postgres://localhost/mydb"}
	guard, err := postgrily.New(cfg)
	if err != nil {
		fmt.Printf("Failed: %v\n", err)
		return
	}
	defer guard.Close()

	ctx := context.Background()

	// WithRetry wraps any operation with the retry logic.
	// WARNING: The entire function is retried - ensure it's idempotent!
	err = guard.WithRetry(ctx, "batch_process", func(ctx context.Context, db *sql.DB) error {
		// This entire block retries on transient errors

		// First, fetch pending items
		rows, err := db.QueryContext(ctx, "SELECT id FROM pending_items WHERE status = $1 LIMIT 100", "new")
		if err != nil {
			return err
		}
		defer rows.Close()

		// Process each item
		for rows.Next() {
			var id int
			if err := rows.Scan(&id); err != nil {
				return err
			}
			// Process item...
		}
		return rows.Err()
	})

	if err != nil {
		fmt.Printf("Batch process failed: %v\n", err)
	}
}

// ExampleDBGuard_Health demonstrates health monitoring for observability.
func ExampleDBGuard_Health() {
	cfg := postgrily.Config{
		DSN:            "postgres://localhost/mydb",
		BreakerEnabled: true,
	}
	guard, err := postgrily.New(cfg)
	if err != nil {
		fmt.Printf("Failed: %v\n", err)
		return
	}
	defer guard.Close()

	// Get current health state
	health := guard.Health()

	fmt.Printf("OK: %v\n", health.OK)
	fmt.Printf("State: %s\n", health.State)
	fmt.Printf("Consecutive Failures: %d\n", health.ConsecutiveFailures)
	if health.LastError != "" {
		fmt.Printf("Last Error: %s\n", health.LastError)
	}

	// Possible states:
	// - "ok": Normal operation, last operation succeeded
	// - "degraded": Circuit breaker in half-open state, testing recovery
	// - "down": Last operation failed, breaker still closed
	// - "breaker_open": Circuit breaker is open, rejecting requests
}

// ExampleDBGuard_Health_httpHandler shows integration with HTTP health endpoints.
func ExampleDBGuard_Health_httpHandler() {
	cfg := postgrily.Config{DSN: "postgres://localhost/mydb"}
	guard, err := postgrily.New(cfg)
	if err != nil {
		fmt.Printf("Failed: %v\n", err)
		return
	}
	defer guard.Close()

	// Create HTTP handler for /healthz endpoint
	healthHandler := func(w http.ResponseWriter, r *http.Request) {
		health := guard.Health()

		w.Header().Set("Content-Type", "application/json")

		// Return 503 Service Unavailable when not healthy
		if !health.OK {
			w.WriteHeader(http.StatusServiceUnavailable)
		}

		// HealthState has JSON tags for easy serialization
		_ = json.NewEncoder(w).Encode(health)
	}

	// Register with your HTTP mux
	http.HandleFunc("/healthz", healthHandler)

	fmt.Println("Health endpoint registered at /healthz")
}

// ExampleDBGuard_Ping demonstrates manual connection verification.
func ExampleDBGuard_Ping() {
	cfg := postgrily.Config{
		DSN:         "postgres://localhost/mydb",
		PingTimeout: 5 * time.Second,
	}
	guard, err := postgrily.New(cfg)
	if err != nil {
		fmt.Printf("Failed: %v\n", err)
		return
	}
	defer guard.Close()

	ctx := context.Background()

	// Ping verifies the database connection is alive
	// It uses PingTimeout from config if context has no deadline
	if err := guard.Ping(ctx); err != nil {
		fmt.Printf("Database unreachable: %v\n", err)
		return
	}
	fmt.Println("Database connection verified")

	// Ping updates the health state
	health := guard.Health()
	fmt.Printf("Health after ping: %s\n", health.State)
}

// ExampleConfig_defaults shows that zero values get sensible defaults.
func ExampleConfig_defaults() {
	// Minimal config - just the DSN is required
	cfg := postgrily.Config{
		DSN: "postgres://localhost/mydb",
	}

	// All other fields will use defaults when New() is called:
	// - MaxRetries: 6
	// - BaseBackoff: 100ms
	// - MaxBackoff: 3s
	// - PingTimeout: 2s
	// - BreakerFailureThreshold: 5
	// - BreakerOpenDuration: 10s
	// - MaxOpenConns: 25
	// - MaxIdleConns: 5
	// - ConnMaxLifetime: 5m
	// - ConnMaxIdleTime: 1m

	fmt.Printf("DSN: %s\n", cfg.DSN)
}

// Example demonstrates a complete workflow with all major features.
// Note: This example won't actually run without a real PostgreSQL database.
func Example() {
	// Configure the database guard with resilience settings
	cfg := postgrily.Config{
		DSN:             "postgres://user:password@localhost:5432/mydb?sslmode=disable",
		MaxOpenConns:    25,
		MaxIdleConns:    5,
		ConnMaxLifetime: 5 * time.Minute,

		// Retry with exponential backoff
		MaxRetries:  6,
		BaseBackoff: 100 * time.Millisecond,
		MaxBackoff:  3 * time.Second,
		Jitter:      true,

		// Enable circuit breaker
		BreakerEnabled:          true,
		BreakerFailureThreshold: 5,
		BreakerOpenDuration:     10 * time.Second,

		// Only retry transient (network) errors
		RetryOnlyTransient: true,
	}

	// Create the guarded database connection
	guard, err := postgrily.New(cfg)
	if err != nil {
		fmt.Printf("Failed to connect: %v\n", err)
		return
	}
	defer guard.Close()

	ctx := context.Background()

	// Execute a query with automatic retry on transient errors
	_, err = guard.Exec(ctx, "INSERT INTO users (name, email) VALUES ($1, $2)", "Alice", "alice@example.com")
	if err != nil {
		fmt.Printf("Insert failed: %v\n", err)
	}

	// Query multiple rows with retry
	rows, err := guard.Query(ctx, "SELECT id, name FROM users WHERE active = $1", true)
	if err != nil {
		fmt.Printf("Query failed: %v\n", err)
	} else {
		defer rows.Close()
		for rows.Next() {
			var id int
			var name string
			if err := rows.Scan(&id, &name); err == nil {
				fmt.Printf("User: %d - %s\n", id, name)
			}
		}
	}

	// Use ScanRow for single-row queries with retry around the scan
	var userCount int
	err = guard.ScanRow(ctx, "count_active_users",
		func(ctx context.Context, db *sql.DB) *sql.Row {
			return db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE active = true")
		},
		func(row *sql.Row) error {
			return row.Scan(&userCount)
		},
	)
	if err != nil {
		fmt.Printf("Count failed: %v\n", err)
	} else {
		fmt.Printf("Active users: %d\n", userCount)
	}

	// Execute multiple operations in a transaction
	err = guard.WithTx(ctx, nil, func(ctx context.Context, tx *sql.Tx) error {
		// Deactivate user
		_, err := tx.ExecContext(ctx, "UPDATE users SET active = false WHERE id = $1", 1)
		if err != nil {
			return err
		}

		// Log the action
		_, err = tx.ExecContext(ctx, "INSERT INTO audit_log (user_id, action) VALUES ($1, $2)", 1, "deactivated")
		return err
	})
	if err != nil {
		fmt.Printf("Transaction failed: %v\n", err)
	}

	// Check database health
	health := guard.Health()
	fmt.Printf("Database health: OK=%v State=%s ConsecutiveFailures=%d\n",
		health.OK, health.State, health.ConsecutiveFailures)

	// Manual ping to verify connection
	if err := guard.Ping(ctx); err != nil {
		fmt.Printf("Ping failed: %v\n", err)
	}
}
