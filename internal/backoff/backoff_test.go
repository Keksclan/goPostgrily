package backoff

import (
	"testing"
	"time"
)

func TestCalculate_ExponentialGrowth(t *testing.T) {
	base := 100 * time.Millisecond
	maxBackoff := 10 * time.Second

	tests := []struct {
		attempt  int
		expected time.Duration
	}{
		{0, 100 * time.Millisecond},  // base
		{1, 200 * time.Millisecond},  // base * 2
		{2, 400 * time.Millisecond},  // base * 4
		{3, 800 * time.Millisecond},  // base * 8
		{4, 1600 * time.Millisecond}, // base * 16
		{5, 3200 * time.Millisecond}, // base * 32
		{6, 6400 * time.Millisecond}, // base * 64
		{7, 10 * time.Second},        // capped at max
		{10, 10 * time.Second},       // still capped
	}

	for _, tt := range tests {
		result := Calculate(tt.attempt, base, maxBackoff, false)
		if result != tt.expected {
			t.Errorf("Calculate(%d, %v, %v, false) = %v, want %v",
				tt.attempt, base, maxBackoff, result, tt.expected)
		}
	}
}

func TestCalculate_CapAtMax(t *testing.T) {
	base := 100 * time.Millisecond
	maxBackoff := 500 * time.Millisecond

	// attempt 3: 100 * 8 = 800ms, but capped at 500ms
	result := Calculate(3, base, maxBackoff, false)
	if result != maxBackoff {
		t.Errorf("Calculate(3, %v, %v, false) = %v, want %v (max)",
			base, maxBackoff, result, maxBackoff)
	}
}

func TestCalculate_NegativeAttempt(t *testing.T) {
	base := 100 * time.Millisecond
	maxBackoff := 10 * time.Second

	result := Calculate(-1, base, maxBackoff, false)
	if result != base {
		t.Errorf("Calculate(-1, ...) = %v, want %v (base)", result, base)
	}
}

func TestCalculate_JitterBounds(t *testing.T) {
	base := 100 * time.Millisecond
	maxBackoff := 10 * time.Second

	// Run multiple times to test jitter bounds (±20%)
	for i := 0; i < 100; i++ {
		result := Calculate(0, base, maxBackoff, true)
		minBound := time.Duration(float64(base) * 0.8)
		maxBound := time.Duration(float64(base) * 1.2)

		if result < minBound || result > maxBound {
			t.Errorf("Calculate with jitter = %v, want between %v and %v",
				result, minBound, maxBound)
		}
	}
}

func TestCalculate_JitterVariation(t *testing.T) {
	base := 100 * time.Millisecond
	maxBackoff := 10 * time.Second

	// Collect results to verify there's variation
	results := make(map[time.Duration]bool)
	for i := 0; i < 50; i++ {
		result := Calculate(0, base, maxBackoff, true)
		results[result] = true
	}

	// With jitter, we should get multiple different values
	if len(results) < 2 {
		t.Errorf("Expected jitter to produce variation, but got only %d unique values", len(results))
	}
}

func TestCalculate_ZeroBase(t *testing.T) {
	result := Calculate(5, 0, time.Second, false)
	if result != 0 {
		t.Errorf("Calculate with zero base = %v, want 0", result)
	}
}
