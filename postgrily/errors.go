package postgrily

import "errors"

// Sentinel errors for common failure scenarios.
var (
	// ErrBreakerOpen is returned when the circuit breaker is open and rejecting calls.
	ErrBreakerOpen = errors.New("postgrily: circuit breaker open")

	// ErrDBDown is returned when the database is confirmed unreachable.
	ErrDBDown = errors.New("postgrily: database down")

	// ErrNonRetryable is returned when an error should not be retried.
	ErrNonRetryable = errors.New("postgrily: non-retryable error")

	// ErrInvalidConfig is returned when configuration validation fails.
	ErrInvalidConfig = errors.New("postgrily: invalid configuration")
)
