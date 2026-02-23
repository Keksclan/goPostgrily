# goPostgrily

[![Go Version](https://img.shields.io/badge/go-1.26+-blue.svg)](https://go.dev/)
[![GoDoc](https://pkg.go.dev/badge/github.com/keksclan/goPostgrily/postgrily)](https://pkg.go.dev/github.com/keksclan/goPostgrily/postgrily)

A minimal, resilient PostgreSQL database wrapper for Go that provides automatic reconnection, retry logic with exponential backoff, circuit breaker pattern, and health monitoring.

## What goPostgrily Is

- A **thin wrapper** around `database/sql` providing resilience patterns
- **Automatic retry** with exponential backoff for transient errors
- **Circuit breaker** to prevent cascading failures
- **Health monitoring** for observability and alerting
- **Safe transaction helper** with automatic rollback on error
- **No panics** - all errors are returned, never panic

## What goPostgrily Is NOT

- **Not an ORM** - use raw SQL or pair with sqlc, GORM, etc.
- **Not a query builder** - bring your own SQL
- **Not a migration tool** - use golang-migrate, goose, etc.
- **Not magic** - you must still handle errors properly

## When to Use It

goPostgrily is ideal for:

| Use Case | Why |
|----------|-----|
| **Microservices** | Resilience against transient DB failures, health checks for orchestrators |
| **CLI tools** | Graceful handling of temporary network issues |
| **Background workers** | Automatic retry for batch processing jobs |
| **Queue consumers** | Circuit breaker prevents queue backup during DB outages |

**Not recommended for:**
- Simple scripts with manual connection handling
- Applications needing sophisticated connection pool tuning beyond stdlib
- Write-heavy workloads requiring distributed transactions

## Installation

```bash
go get github.com/keksclan/goPostgrily
```

Requires Go 1.26+ and uses `github.com/jackc/pgx/v5/stdlib` as the PostgreSQL driver.

## Quick Start

### Basic Setup

```go
package main

import (
    "context"
    "log"
    "time"

    "github.com/keksclan/goPostgrily/postgrily"
)

func main() {
    cfg := postgrily.Config{
        DSN: "postgres://user:password@localhost:5432/mydb?sslmode=disable",
    }

    guard, err := postgrily.New(cfg)
    if err != nil {
        log.Fatalf("Failed to connect: %v", err)
    }
    defer guard.Close()

    ctx := context.Background()

    // All operations automatically retry on transient errors
    _, err = guard.Exec(ctx, "INSERT INTO users (name) VALUES ($1)", "Alice")
    if err != nil {
        log.Printf("Insert failed: %v", err)
    }
}
```

### Query Examples

```go
// Execute (INSERT, UPDATE, DELETE) with retry
result, err := guard.Exec(ctx, "UPDATE users SET active = $1 WHERE id = $2", true, 42)

// Query multiple rows with retry
// IMPORTANT: Always close rows when done!
rows, err := guard.Query(ctx, "SELECT id, name FROM users WHERE active = $1", true)
if err != nil {
    return err
}
defer rows.Close() // Critical: always close

for rows.Next() {
    var id int
    var name string
    if err := rows.Scan(&id, &name); err != nil {
        return err
    }
    // process row...
}
if err := rows.Err(); err != nil {
    return err
}

// Single row with retry around scan
var count int
err = guard.ScanRow(ctx, "count_users",
    func(ctx context.Context, db *sql.DB) *sql.Row {
        return db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users")
    },
    func(row *sql.Row) error {
        return row.Scan(&count)
    },
)
```

### Transaction Example

```go
// Transaction: retry only applies to BeginTx, NOT to your function
// If your function fails, the transaction rolls back (no retry of fn)
err := guard.WithTx(ctx, nil, func(ctx context.Context, tx *sql.Tx) error {
    // Deduct balance (IMPORTANT: ensure operations are idempotent or use this pattern)
    _, err := tx.ExecContext(ctx, 
        "UPDATE accounts SET balance = balance - $1 WHERE id = $2", 
        100, fromID)
    if err != nil {
        return err // triggers rollback
    }

    // Add balance
    _, err = tx.ExecContext(ctx, 
        "UPDATE accounts SET balance = balance + $1 WHERE id = $2", 
        100, toID)
    return err // nil = commit, error = rollback
})
```

### WithRetry for Custom Operations

```go
// Use WithRetry for complex multi-step operations
err := guard.WithRetry(ctx, "batch_process", func(ctx context.Context, db *sql.DB) error {
    // This entire function is retried on transient errors
    // WARNING: Must be idempotent if retried!
    
    rows, err := db.QueryContext(ctx, "SELECT id FROM pending_items LIMIT 100")
    if err != nil {
        return err
    }
    defer rows.Close()

    // Process items...
    return nil
})
```

### Health Check for /healthz Endpoint

```go
import (
    "encoding/json"
    "net/http"
)

func healthHandler(guard *postgrily.DBGuard) http.HandlerFunc {
    return func(w http.ResponseWriter, r *http.Request) {
        health := guard.Health()
        
        w.Header().Set("Content-Type", "application/json")
        if !health.OK {
            w.WriteHeader(http.StatusServiceUnavailable)
        }
        
        json.NewEncoder(w).Encode(health)
    }
}

// Register: http.HandleFunc("/healthz", healthHandler(guard))
```

## How It Works

### Retry and Backoff

When a transient error occurs, goPostgrily retries with **exponential backoff**:

```
Attempt 0: immediate
Attempt 1: BaseBackoff (100ms default)
Attempt 2: BaseBackoff * 2 (200ms)
Attempt 3: BaseBackoff * 4 (400ms)
...
Capped at MaxBackoff (3s default)
```

If `Jitter: true`, each wait time is randomized ±20% to prevent thundering herd.

**Total max wait time** with defaults (6 retries, 100ms base, 3s max):
~100ms + 200ms + 400ms + 800ms + 1600ms + 3000ms ≈ 6.1 seconds

### Context Deadline Interaction

- **Context deadline always wins**: If your context expires, retry stops immediately
- Retries **do not extend** the context deadline
- Set `MaxRetries` considering your typical context timeout

Example: If context has 5s deadline and each attempt takes 1s with 500ms backoff:
- Attempt 0: 0-1s
- Backoff: 1-1.5s  
- Attempt 1: 1.5-2.5s
- Backoff: 2.5-3.5s
- Attempt 2: 3.5-4.5s
- Backoff: 4.5-5.5s → **context deadline exceeded**, retry stops

### Transient vs Non-Retryable Errors

**Transient errors** (retried when `RetryOnlyTransient: true`):
- `sql.ErrConnDone` - connection was closed
- Network errors: "connection refused", "timeout", "broken pipe", "EOF"
- "too many connections", "i/o timeout", "server closed"

**Non-retryable errors** (never retried):
- `context.Canceled`, `context.DeadlineExceeded`
- `sql.ErrNoRows` - valid query result, not an error
- Constraint violations (unique, foreign key)
- SQL syntax errors
- Permission denied errors

When `RetryOnlyTransient: false` (default), ALL errors except context errors are retried.

### Circuit Breaker

The circuit breaker prevents your application from overwhelming a failing database:

```
┌────────┐   failure   ┌────────┐   BreakerOpenDuration   ┌───────────┐
│ CLOSED │────────────▶│  OPEN  │────────────────────────▶│ HALF-OPEN │
└────────┘  threshold  └────────┘                         └───────────┘
     ▲                      │                                  │  │
     │                      │                                  │  │
     │                      │ rejects all                      │  │
     │                      │ requests                    success  failure
     │                      ▼                                  │  │
     └─────────────────────────────────────────────────────────┘  │
                                                                   │
     ┌─────────────────────────────────────────────────────────────┘
     │
     ▼
   Opens again
```

**States:**
1. **Closed** (normal): Requests flow through, failures are counted
2. **Open** (failing): After `BreakerFailureThreshold` consecutive failures, rejects all requests with `ErrBreakerOpen`
3. **Half-Open** (recovery): After `BreakerOpenDuration`, allows ONE request through:
   - Success → Closed (reset failure count)
   - Failure → Open (restart timer)

### Health States

| State | `OK` | Meaning |
|-------|------|---------|
| `"ok"` | true | Last operation succeeded, breaker closed |
| `"degraded"` | true | Breaker in half-open state, testing recovery |
| `"down"` | false | Last operation failed, breaker closed |
| `"breaker_open"` | false | Breaker open, rejecting requests |

## Configuration Reference

```go
type Config struct {
    // REQUIRED
    DSN string // PostgreSQL connection string

    // CONNECTION POOL (applied to underlying sql.DB)
    MaxOpenConns    int           // Default: 25. Max simultaneous connections.
    MaxIdleConns    int           // Default: 5. Idle connections to keep.
    ConnMaxLifetime time.Duration // Default: 5m. Max lifetime of a connection.
    ConnMaxIdleTime time.Duration // Default: 1m. Max idle time before closing.

    // RETRY/BACKOFF
    MaxRetries  int           // Default: 6. Attempts = MaxRetries + 1.
    BaseBackoff time.Duration // Default: 100ms. Initial retry delay.
    MaxBackoff  time.Duration // Default: 3s. Cap on retry delay.
    Jitter      bool          // Default: false. Add ±20% randomization.

    // TIMEOUT
    PingTimeout time.Duration // Default: 2s. Timeout for Ping() operations.

    // CIRCUIT BREAKER
    BreakerEnabled          bool          // Default: false. Enable circuit breaker.
    BreakerFailureThreshold int           // Default: 5. Failures before opening.
    BreakerOpenDuration     time.Duration // Default: 10s. Time to stay open.

    // ERROR HANDLING
    RetryOnlyTransient bool // Default: false. Only retry transient errors.
}
```

### Recommended Production Settings

```go
cfg := postgrily.Config{
    DSN: os.Getenv("DATABASE_URL"),
    
    // Pool: tune based on your workload
    MaxOpenConns:    25,   // Start here, monitor, adjust
    MaxIdleConns:    10,   // Keep some warm connections
    ConnMaxLifetime: 30 * time.Minute, // Rotate connections
    ConnMaxIdleTime: 5 * time.Minute,
    
    // Retries: be aggressive for transient issues
    MaxRetries:         6,
    BaseBackoff:        100 * time.Millisecond,
    MaxBackoff:         5 * time.Second,
    Jitter:             true,  // Always enable in production
    RetryOnlyTransient: true,  // Don't retry syntax errors!
    
    // Circuit breaker: prevent cascade failures
    BreakerEnabled:          true,
    BreakerFailureThreshold: 5,
    BreakerOpenDuration:     30 * time.Second,
    
    PingTimeout: 5 * time.Second,
}
```

### Pool Sizing Guidelines

| Scenario | MaxOpenConns | MaxIdleConns |
|----------|--------------|--------------|
| Single microservice | 10-25 | 5-10 |
| High-throughput API | 50-100 | 25-50 |
| Background worker | 5-10 | 2-5 |
| Development | 5 | 2 |

**Formula:** `MaxOpenConns = (core_count * 2) + disk_spindles`

Remember: PostgreSQL default `max_connections = 100`. With N services, each can have at most `100/N` connections.

## Logging Guidance

goPostgrily **does not log by default** - you control all logging:

```go
// Wrap operations to add logging
result, err := guard.Exec(ctx, query, args...)
if err != nil {
    // Log the error with your logger
    slog.Error("database operation failed",
        "operation", "exec",
        "error", err,
        // NEVER log query args - may contain sensitive data!
    )
    return err
}

// Log health check results
health := guard.Health()
if !health.OK {
    slog.Warn("database health degraded",
        "state", health.State,
        "consecutive_failures", health.ConsecutiveFailures,
        "last_error", health.LastError,
    )
}
```

**Security note:** Never log the DSN (contains credentials) or query arguments (may contain PII).

## FAQ / Troubleshooting

### "Why is my operation not retried?"

1. **Error is not transient** - With `RetryOnlyTransient: true`, only network errors are retried. Syntax errors, constraint violations, and permission errors are not.

2. **Context cancelled** - Check if your context has a deadline or was cancelled.

3. **MaxRetries reached** - Check your retry count and backoff settings.

4. **Circuit breaker open** - Check `guard.Health().State == "breaker_open"`.

```go
// Debug: check why
err := guard.Exec(ctx, "...")
if errors.Is(err, postgrily.ErrBreakerOpen) {
    log.Println("Breaker is open - database is considered down")
}
if errors.Is(err, postgrily.ErrNonRetryable) {
    log.Println("Error was not retryable (constraint/syntax/permission)")
}
if errors.Is(err, context.DeadlineExceeded) {
    log.Println("Context deadline exceeded before retry could complete")
}
```

### "Why is the breaker open?"

The breaker opens after `BreakerFailureThreshold` (default: 5) consecutive failures.

```go
health := guard.Health()
log.Printf("Consecutive failures: %d", health.ConsecutiveFailures)
log.Printf("Last error: %s", health.LastError)
```

**To recover:**
1. Wait for `BreakerOpenDuration` (default: 10s)
2. The next request will attempt (half-open state)
3. If successful, breaker closes

### "How do I disable jitter?"

```go
cfg := postgrily.Config{
    Jitter: false, // This is the default
}
```

**Note:** In production with multiple instances, jitter is recommended to prevent thundering herd on recovery.

### "How to avoid retrying non-idempotent operations?"

**Best practice:** Make all database operations idempotent.

```go
// BAD: Not idempotent - retry could double-count
guard.Exec(ctx, "UPDATE counters SET value = value + 1 WHERE id = $1", id)

// GOOD: Idempotent with unique constraint
guard.Exec(ctx, `
    INSERT INTO events (event_id, processed) 
    VALUES ($1, true) 
    ON CONFLICT (event_id) DO NOTHING
`, eventID)

// GOOD: Use transactions for non-idempotent multi-step operations
guard.WithTx(ctx, nil, func(ctx context.Context, tx *sql.Tx) error {
    // Transaction body is NOT retried - only BeginTx is retried
    // If this fails, it rolls back without retry
    return tx.ExecContext(ctx, "UPDATE counters SET value = value + 1 WHERE id = $1", id)
})
```

### "How do I use parameterized queries correctly?"

**Always use parameterized queries to prevent SQL injection:**

```go
// CORRECT: Use $1, $2, etc. for PostgreSQL
guard.Exec(ctx, "INSERT INTO users (name, email) VALUES ($1, $2)", name, email)
guard.Query(ctx, "SELECT * FROM users WHERE id = $1", userID)

// WRONG: String concatenation - SQL INJECTION RISK!
guard.Exec(ctx, "INSERT INTO users (name) VALUES ('" + name + "')") // NEVER DO THIS
guard.Query(ctx, fmt.Sprintf("SELECT * FROM users WHERE id = %d", userID)) // AVOID
```

### "What happens if my transaction function panics?"

goPostgrily **does not recover panics** - they propagate up. Use `defer` if you need panic recovery:

```go
guard.WithTx(ctx, nil, func(ctx context.Context, tx *sql.Tx) (err error) {
    defer func() {
        if r := recover(); r != nil {
            err = fmt.Errorf("panic in transaction: %v", r)
        }
    }()
    // ... your code
    return nil
})
```

## API Surface

### Exported Types

| Type | Description |
|------|-------------|
| `Config` | Configuration for DBGuard |
| `DBGuard` | Main wrapper providing resilience features |
| `HealthState` | Current health status with JSON tags |

### Exported Functions

| Function | Description |
|----------|-------------|
| `New(cfg Config) (*DBGuard, error)` | Create new guarded connection |

### DBGuard Methods

| Method | Description |
|--------|-------------|
| `DB() *sql.DB` | Access underlying sql.DB |
| `Close() error` | Close the database connection |
| `Health() HealthState` | Get current health state |
| `Ping(ctx) error` | Check connection (updates health) |
| `Exec(ctx, query, args...) (sql.Result, error)` | Execute with retry |
| `Query(ctx, query, args...) (*sql.Rows, error)` | Query with retry |
| `QueryRow(ctx, query, args...) *sql.Row` | Single row (no retry) |
| `ScanRow(ctx, opName, rowFn, scanFn) error` | Query+scan with retry |
| `WithRetry(ctx, opName, fn) error` | Custom operation with retry |
| `WithTx(ctx, opts, fn) error` | Transaction with rollback |

### Sentinel Errors

| Error | When |
|-------|------|
| `ErrBreakerOpen` | Circuit breaker is open |
| `ErrDBDown` | Database confirmed unreachable |
| `ErrNonRetryable` | Error should not be retried |
| `ErrInvalidConfig` | Configuration validation failed |

## Compatibility

| Component | Version |
|-----------|---------|
| Go | 1.26+ |
| PostgreSQL | 9.5+ (tested with 12-16) |
| Driver | pgx/v5 stdlib |

## Security Considerations

See [SECURITY_REVIEW.md](SECURITY_REVIEW.md) for detailed security analysis.

Key points:
- **Never log DSN** - contains credentials
- **Use parameterized queries** - prevent SQL injection
- **Set context timeouts** - prevent unbounded operations
- **Consider idempotency** - retries can duplicate side effects

## License

MIT
