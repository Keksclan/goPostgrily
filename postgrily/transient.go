package postgrily

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// transientSubstrings are error message substrings that indicate transient errors.
var transientSubstrings = []string{
	"connection refused",
	"connection reset",
	"connection timed out",
	"timeout",
	"broken pipe",
	"EOF",
	"no connection",
	"server closed",
	"network is unreachable",
	"i/o timeout",
	"temporary failure",
	"too many connections",
}

// isTransient determines if an error is transient and should be retried.
// Context cancellation and deadline exceeded are NOT transient.
// sql.ErrConnDone is considered transient (connection was closed).
func isTransient(err error) bool {
	if err == nil {
		return false
	}

	// Context errors are not retryable
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}

	// sql.ErrConnDone is transient - connection was closed
	if errors.Is(err, sql.ErrConnDone) {
		return true
	}

	// sql.ErrNoRows is NOT transient - it's a valid query result
	if errors.Is(err, sql.ErrNoRows) {
		return false
	}

	// Check error message for transient indicators
	errMsg := strings.ToLower(err.Error())
	for _, substr := range transientSubstrings {
		if strings.Contains(errMsg, strings.ToLower(substr)) {
			return true
		}
	}

	return false
}
