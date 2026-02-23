// Package backoff provides exponential backoff calculation with optional jitter.
package backoff

import (
	"math/rand/v2"
	"time"
)

// Calculate returns the backoff duration for the given attempt.
// Formula: base * 2^attempt, capped at maxBackoff.
// If jitter is true, adds ±20% random variation.
func Calculate(attempt int, base, maxBackoff time.Duration, jitter bool) time.Duration {
	if attempt < 0 {
		attempt = 0
	}

	// Calculate exponential backoff: base * 2^attempt
	backoff := base
	for i := 0; i < attempt; i++ {
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
			break
		}
	}

	// Cap at maxBackoff
	if backoff > maxBackoff {
		backoff = maxBackoff
	}

	// Apply jitter (±20%)
	if jitter && backoff > 0 {
		// Generate a factor between 0.8 and 1.2
		factor := 0.8 + rand.Float64()*0.4
		backoff = time.Duration(float64(backoff) * factor)
	}

	return backoff
}
