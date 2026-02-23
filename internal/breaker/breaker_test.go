package breaker

import (
	"testing"
	"time"
)

func TestBreaker_InitialState(t *testing.T) {
	b := New(3, 10*time.Second)
	if b.State() != StateClosed {
		t.Errorf("initial state = %v, want StateClosed", b.State())
	}
	if b.ConsecutiveFailures() != 0 {
		t.Errorf("initial failures = %d, want 0", b.ConsecutiveFailures())
	}
}

func TestBreaker_AllowWhenClosed(t *testing.T) {
	b := New(3, 10*time.Second)
	if !b.Allow() {
		t.Error("Allow() = false, want true when closed")
	}
}

func TestBreaker_OpenAfterThreshold(t *testing.T) {
	b := New(3, 10*time.Second)

	// Record failures up to threshold
	b.RecordFailure()
	b.RecordFailure()
	if b.State() != StateClosed {
		t.Errorf("after 2 failures: state = %v, want StateClosed", b.State())
	}

	// Third failure should open the breaker
	opened := b.RecordFailure()
	if !opened {
		t.Error("RecordFailure() on threshold did not return true")
	}
	if b.State() != StateOpen {
		t.Errorf("after 3 failures: state = %v, want StateOpen", b.State())
	}
}

func TestBreaker_RejectWhenOpen(t *testing.T) {
	b := New(3, 10*time.Second)

	// Open the breaker
	for i := 0; i < 3; i++ {
		b.RecordFailure()
	}

	if b.Allow() {
		t.Error("Allow() = true, want false when open")
	}
}

func TestBreaker_TransitionToHalfOpen(t *testing.T) {
	b := New(3, 100*time.Millisecond)

	// Track simulated time
	now := time.Now()
	b.SetNowFunc(func() time.Time { return now })

	// Open the breaker
	for i := 0; i < 3; i++ {
		b.RecordFailure()
	}

	if b.State() != StateOpen {
		t.Errorf("state = %v, want StateOpen", b.State())
	}

	// Advance time past open duration
	now = now.Add(200 * time.Millisecond)

	// Should transition to half-open
	if b.State() != StateHalfOpen {
		t.Errorf("after timeout: state = %v, want StateHalfOpen", b.State())
	}

	// Should allow one request
	if !b.Allow() {
		t.Error("Allow() = false, want true in half-open")
	}
}

func TestBreaker_CloseOnSuccessFromHalfOpen(t *testing.T) {
	b := New(3, 100*time.Millisecond)

	now := time.Now()
	b.SetNowFunc(func() time.Time { return now })

	// Open the breaker
	for i := 0; i < 3; i++ {
		b.RecordFailure()
	}

	// Advance to half-open
	now = now.Add(200 * time.Millisecond)
	_ = b.State() // Trigger state check

	// Record success
	b.RecordSuccess()

	if b.State() != StateClosed {
		t.Errorf("after success in half-open: state = %v, want StateClosed", b.State())
	}
	if b.ConsecutiveFailures() != 0 {
		t.Errorf("failures after success = %d, want 0", b.ConsecutiveFailures())
	}
}

func TestBreaker_ReopenOnFailureFromHalfOpen(t *testing.T) {
	b := New(3, 100*time.Millisecond)

	now := time.Now()
	b.SetNowFunc(func() time.Time { return now })

	// Open the breaker
	for i := 0; i < 3; i++ {
		b.RecordFailure()
	}

	// Advance to half-open
	now = now.Add(200 * time.Millisecond)
	_ = b.State() // Trigger state check

	// Record failure in half-open
	reopened := b.RecordFailure()
	if !reopened {
		t.Error("RecordFailure() in half-open did not return true")
	}
	if b.State() != StateOpen {
		t.Errorf("after failure in half-open: state = %v, want StateOpen", b.State())
	}
}

func TestBreaker_SuccessResetFailureCount(t *testing.T) {
	b := New(5, 10*time.Second)

	// Record some failures (not enough to open)
	b.RecordFailure()
	b.RecordFailure()
	if b.ConsecutiveFailures() != 2 {
		t.Errorf("failures = %d, want 2", b.ConsecutiveFailures())
	}

	// Success should reset count
	b.RecordSuccess()
	if b.ConsecutiveFailures() != 0 {
		t.Errorf("failures after success = %d, want 0", b.ConsecutiveFailures())
	}
}

func TestBreaker_Reset(t *testing.T) {
	b := New(3, 10*time.Second)

	// Open the breaker
	for i := 0; i < 3; i++ {
		b.RecordFailure()
	}

	if b.State() != StateOpen {
		t.Errorf("state = %v, want StateOpen", b.State())
	}

	// Reset
	b.Reset()

	if b.State() != StateClosed {
		t.Errorf("after reset: state = %v, want StateClosed", b.State())
	}
	if b.ConsecutiveFailures() != 0 {
		t.Errorf("after reset: failures = %d, want 0", b.ConsecutiveFailures())
	}
}

func TestState_String(t *testing.T) {
	tests := []struct {
		state    State
		expected string
	}{
		{StateClosed, "closed"},
		{StateOpen, "open"},
		{StateHalfOpen, "half_open"},
		{State(99), "unknown"},
	}

	for _, tt := range tests {
		if got := tt.state.String(); got != tt.expected {
			t.Errorf("%d.String() = %q, want %q", tt.state, got, tt.expected)
		}
	}
}
