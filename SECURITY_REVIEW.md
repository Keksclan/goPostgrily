# Security Review: goPostgrily

**Review Date:** 2026-02-23  
**Library Version:** v1.x  
**Reviewer:** Security Review

## Threat Model

### Assets

| Asset | Description | Sensitivity |
|-------|-------------|-------------|
| Database Credentials | DSN contains username/password | High |
| Query Data | User data passed as query parameters | High (may contain PII) |
| Query Results | Data returned from database | High (may contain PII) |
| Connection State | Pool configuration, health metrics | Low |

### Trust Boundaries

1. **Application → goPostgrily**: Library trusts all input from application
2. **goPostgrily → PostgreSQL**: Driver handles protocol security
3. **goPostgrily → Application**: Library returns errors that may contain internal details

### Threat Actors

1. **Malicious User Input**: Attacker provides crafted input to application
2. **Network Attacker**: Attacker on network path between app and database
3. **Log Reader**: Attacker with access to application logs
4. **Memory Inspector**: Attacker with process memory access (e.g., core dump)

## Findings

| ID | Severity | Category | Description | Impacted Area | Recommendation | Status |
|----|----------|----------|-------------|---------------|----------------|--------|
| SEC-001 | Low | Credentials | DSN not logged by library | Config | Library correctly never logs DSN. Document this for consumers. | Not an issue |
| SEC-002 | Medium | Information Disclosure | Error messages may expose query/table structure | Error wrapping | Error messages show operation context but not DSN. Consumers should sanitize before logging. | By design |
| SEC-003 | Low | DoS | Retry loop bounded by MaxRetries and context | WithRetry | Correctly bounded. No unbounded retries possible. | Not an issue |
| SEC-004 | Low | DoS | Backoff timers properly stopped | WithRetry | Timer.Stop() called on context cancellation. No goroutine leaks. | Not an issue |
| SEC-005 | Low | Race Condition | Circuit breaker uses mutex | Breaker | All state access under lock. Properly concurrent-safe. | Not an issue |
| SEC-006 | Low | Resource Leak | Transaction rollback on all error paths | WithTx | Correctly rolls back on fn error and context cancellation. | Not an issue |
| SEC-007 | Info | SQL Injection | Library passes queries as-is to driver | Query execution | Cannot prevent injection. Document parameterized query requirement. | Documented |
| SEC-008 | Medium | Idempotency | WithRetry may repeat non-idempotent operations | WithRetry | Documented warning. Consumers must ensure idempotency or use WithTx. | Documented |
| SEC-009 | Low | Resource Leak | sql.Rows must be closed by caller | Query | Documented in GoDoc and examples. | Documented |
| SEC-010 | Info | Panic Safety | Library never panics | All | Verified: no panic() calls in library code. All errors returned. | Verified |

## Detailed Analysis

### SEC-001: Credential Handling ✓

**Finding:** The library correctly avoids logging or exposing the DSN.

**Analysis:**
- DSN is stored in `Config.DSN` and passed to `sql.Open()`
- Error messages from `New()` use `%w` wrapping of driver errors, which may contain hostname but not credentials
- Health state (`HealthState.LastError`) stores `err.Error()` but this comes from query errors, not DSN parsing
- No logging is performed by the library

**Recommendation for Consumers:**
```go
// NEVER log the config
log.Printf("Config: %+v", cfg) // DANGEROUS - exposes DSN!

// Instead, log only safe fields
log.Printf("MaxRetries: %d, BreakerEnabled: %v", cfg.MaxRetries, cfg.BreakerEnabled)
```

### SEC-002: Error Information Disclosure

**Finding:** Error messages include operation names and wrapped driver errors.

**Analysis:**
Error format: `postgrily: {operation}: {context}: {underlying_error}`

Example outputs:
- `postgrily: exec: max retries exceeded: connection refused`
- `postgrily: begin_tx: context done while waiting to retry: context deadline exceeded (last error: connection reset)`

**Risk:** Errors may reveal:
- Table/query structure (if driver includes it)
- Network topology (hostnames in connection errors)
- Internal operation names

**Mitigation:** Consumers should sanitize errors before logging to external systems:
```go
// Sanitize before external logging
if err != nil {
    slog.Error("operation failed", "error_type", reflect.TypeOf(err).String())
    // Don't log full error to external systems
}
```

### SEC-003 & SEC-004: DoS via Retry Loop ✓

**Finding:** Retry mechanism is properly bounded.

**Analysis:**
```go
// Bounded by MaxRetries
for attempt := range g.config.MaxRetries + 1 {
    // Check context before each attempt
    if err := ctx.Err(); err != nil {
        return err // Exits immediately
    }
    
    // Timer properly cleaned up
    timer := time.NewTimer(wait)
    select {
    case <-ctx.Done():
        timer.Stop() // ✓ Timer stopped
        return err
    case <-timer.C:
        // Continue
    }
}
```

**Verification:**
- Maximum attempts = `MaxRetries + 1` (default: 7)
- Context cancellation checked at loop start and during wait
- Timer explicitly stopped on context cancellation
- No busy loops (always waits or returns)

### SEC-005: Circuit Breaker Concurrency ✓

**Finding:** Circuit breaker is properly synchronized.

**Analysis:**
```go
type Breaker struct {
    mu sync.Mutex // Protects all fields
    // ...
}

func (b *Breaker) Allow() bool {
    b.mu.Lock()
    defer b.mu.Unlock()
    // State read/write under lock
}

func (b *Breaker) RecordFailure() bool {
    b.mu.Lock()
    defer b.mu.Unlock()
    // State modification under lock
}
```

**Verification:**
- All public methods acquire mutex before accessing state
- State transitions (closed→open, open→half-open, half-open→closed) are atomic
- No TOCTOU (time-of-check-time-of-use) vulnerabilities

**Note on Half-Open Race:**
In half-open state, multiple concurrent requests may be allowed through before one records success/failure. This is acceptable behavior for circuit breakers and documented.

### SEC-006: Transaction Safety ✓

**Finding:** Transactions are properly cleaned up.

**Analysis:**
```go
func (g *DBGuard) WithTx(ctx context.Context, opts *sql.TxOptions, fn func(...) error) error {
    // Begin with retry
    tx, err := db.BeginTx(ctx, opts)
    
    fnErr := fn(ctx, tx)
    
    if fnErr != nil {
        rbErr := tx.Rollback() // ✓ Rollback on error
        // Error handling...
    }
    
    if ctx.Err() != nil {
        _ = tx.Rollback() // ✓ Rollback on context cancel
        return err
    }
    
    return tx.Commit()
}
```

**Verification:**
- Transaction rolls back on: (1) fn error, (2) context cancellation before commit
- Rollback errors are reported but don't mask original error
- No path leaves transaction uncommitted/unrolled-back

**Note:** Panics in `fn` will NOT trigger rollback. This is documented as expected behavior.

### SEC-007: SQL Injection

**Finding:** Library cannot prevent SQL injection.

**Analysis:**
The library passes queries directly to the database driver:
```go
func (g *DBGuard) Exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
    result, err = db.ExecContext(ctx, query, args...)
}
```

**Risk:** If consumers construct queries via string concatenation:
```go
// VULNERABLE
guard.Exec(ctx, "SELECT * FROM users WHERE name = '" + userInput + "'")
```

**Mitigation:** Documentation and examples emphasize parameterized queries:
```go
// SAFE
guard.Exec(ctx, "SELECT * FROM users WHERE name = $1", userInput)
```

### SEC-008: Retry Idempotency Warning

**Finding:** WithRetry may execute non-idempotent operations multiple times.

**Scenario:**
```go
guard.WithRetry(ctx, "increment", func(ctx context.Context, db *sql.DB) error {
    _, err := db.ExecContext(ctx, "UPDATE counters SET value = value + 1 WHERE id = 1")
    return err
})
```
If the UPDATE succeeds but the connection drops before acknowledgment, the operation will be retried, incrementing twice.

**Mitigation (documented):**
1. Use idempotent operations (ON CONFLICT, idempotency keys)
2. Use `WithTx` for non-idempotent operations (no retry of body)

### SEC-009: Rows Resource Leak

**Finding:** `Query` returns `*sql.Rows` that must be closed by caller.

**Analysis:**
```go
rows, err := guard.Query(ctx, "SELECT ...")
// If caller forgets: defer rows.Close()
// Connection may leak until GC
```

**Mitigation:** 
- GoDoc explicitly states "Note: Rows must be closed by the caller"
- All examples show `defer rows.Close()` pattern
- Comment in code emphasizes this

### SEC-010: No Panics ✓

**Finding:** Library maintains "no panics" contract.

**Verification:**
- Searched codebase: no `panic()` calls
- All error paths return errors
- Invalid config returns `ErrInvalidConfig`
- Nil checks where appropriate (e.g., `if g.db == nil` in Close)

## Safe Usage Checklist

### For Application Developers

- [ ] **Use parameterized queries**: Always use `$1, $2, ...` placeholders
- [ ] **Set context timeouts**: Never use `context.Background()` without timeout for operations
- [ ] **Close sql.Rows**: Always `defer rows.Close()` after Query()
- [ ] **Handle errors**: Check and handle all returned errors
- [ ] **Use least privilege DB role**: Connect with minimal required permissions
- [ ] **Enable TLS**: Use `sslmode=require` or `sslmode=verify-full` in DSN
- [ ] **Don't log DSN**: Never log Config struct or DSN string
- [ ] **Sanitize error logs**: Redact sensitive data before logging errors
- [ ] **Ensure idempotency**: Operations in WithRetry must be idempotent
- [ ] **Use WithTx for atomicity**: Non-idempotent multi-step operations belong in WithTx

### For Infrastructure/DevOps

- [ ] **Secure credentials**: Use secrets management, not hardcoded DSN
- [ ] **Rotate credentials**: Plan for credential rotation without restart
- [ ] **Monitor health endpoint**: Alert on `breaker_open` state
- [ ] **Set max_connections**: PostgreSQL limit > sum of all service MaxOpenConns
- [ ] **Network security**: Database should not be internet-accessible
- [ ] **Audit logging**: Enable PostgreSQL audit logging for sensitive tables

### Configuration Security

```go
// Example: Secure production configuration
cfg := postgrily.Config{
    // Load DSN from environment/secrets manager
    DSN: os.Getenv("DATABASE_URL"), // Must include sslmode=require
    
    // Limit connections to prevent resource exhaustion
    MaxOpenConns: 25,
    MaxIdleConns: 10,
    
    // Set reasonable timeouts
    ConnMaxLifetime: 30 * time.Minute,
    ConnMaxIdleTime: 5 * time.Minute,
    PingTimeout:     5 * time.Second,
    
    // Enable circuit breaker for stability
    BreakerEnabled:          true,
    BreakerFailureThreshold: 5,
    BreakerOpenDuration:     30 * time.Second,
    
    // Only retry transient errors
    RetryOnlyTransient: true,
    
    // Enable jitter to prevent thundering herd
    Jitter: true,
}
```

### Context Timeout Best Practice

```go
// Always set operation timeout
ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
defer cancel()

_, err := guard.Exec(ctx, "INSERT INTO ...")
```

## Recommendations Summary

### For Library Maintainers

1. **Maintain "no panics" contract** - Critical for production stability
2. **Never log internally** - Let consumers control logging
3. **Preserve error wrapping** - Use `%w` for proper error chain
4. **Keep security docs updated** - Update SECURITY_REVIEW.md with changes

### For Consumers

1. **Read this document** before production deployment
2. **Follow the Safe Usage Checklist** above
3. **Test failure scenarios** - Verify circuit breaker and retry behavior
4. **Monitor health endpoint** - Integrate with alerting

## Conclusion

goPostgrily follows security best practices for a database wrapper library:

- ✅ No credential logging
- ✅ Bounded retry loops
- ✅ Proper resource cleanup
- ✅ Concurrent-safe circuit breaker
- ✅ No panics
- ✅ Context cancellation respected

The main security responsibilities fall on consumers:
- Using parameterized queries (SQL injection prevention)
- Setting appropriate timeouts
- Ensuring operation idempotency
- Proper credential management
- Sanitizing error logs

No critical or high-severity issues requiring code fixes were identified.
