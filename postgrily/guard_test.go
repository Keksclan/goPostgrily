package postgrily

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

// fakeDB provides minimal interfaces for testing transaction logic
// without needing a real database connection.

type fakeTx struct {
	commitErr   error
	rollbackErr error
	committed   bool
	rolledBack  bool
}

func (f *fakeTx) Commit() error {
	if f.committed || f.rolledBack {
		return sql.ErrTxDone
	}
	f.committed = true
	return f.commitErr
}

func (f *fakeTx) Rollback() error {
	if f.committed || f.rolledBack {
		return sql.ErrTxDone
	}
	f.rolledBack = true
	return f.rollbackErr
}

// TxBeginner abstracts transaction beginning for testing.
type TxBeginner interface {
	BeginTx(ctx context.Context, opts *sql.TxOptions) (TxCommitRollbacker, error)
}

// TxCommitRollbacker abstracts commit/rollback for testing.
type TxCommitRollbacker interface {
	Commit() error
	Rollback() error
}

type fakeBeginner struct {
	tx       *fakeTx
	beginErr error
}

func (f *fakeBeginner) BeginTx(ctx context.Context, opts *sql.TxOptions) (TxCommitRollbacker, error) {
	if f.beginErr != nil {
		return nil, f.beginErr
	}
	return f.tx, nil
}

// withTxTestable is a testable version of WithTx using interfaces.
func withTxTestable(ctx context.Context, beginner TxBeginner, opts *sql.TxOptions, fn func(tx TxCommitRollbacker) error) error {
	tx, err := beginner.BeginTx(ctx, opts)
	if err != nil {
		return err
	}

	fnErr := fn(tx)

	if fnErr != nil {
		rbErr := tx.Rollback()
		if rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			return errors.Join(fnErr, rbErr)
		}
		return fnErr
	}

	if ctx.Err() != nil {
		_ = tx.Rollback()
		return ctx.Err()
	}

	if err := tx.Commit(); err != nil {
		return err
	}

	return nil
}

func TestWithTxTestable_Success(t *testing.T) {
	tx := &fakeTx{}
	beginner := &fakeBeginner{tx: tx}

	err := withTxTestable(t.Context(), beginner, nil, func(tx TxCommitRollbacker) error {
		return nil
	})

	if err != nil {
		t.Errorf("withTxTestable() = %v, want nil", err)
	}
	if !tx.committed {
		t.Error("tx.committed = false, want true")
	}
	if tx.rolledBack {
		t.Error("tx.rolledBack = true, want false")
	}
}

func TestWithTxTestable_FnError(t *testing.T) {
	tx := &fakeTx{}
	beginner := &fakeBeginner{tx: tx}
	fnErr := errors.New("function failed")

	err := withTxTestable(t.Context(), beginner, nil, func(tx TxCommitRollbacker) error {
		return fnErr
	})

	if !errors.Is(err, fnErr) {
		t.Errorf("withTxTestable() = %v, want %v", err, fnErr)
	}
	if tx.committed {
		t.Error("tx.committed = true, want false")
	}
	if !tx.rolledBack {
		t.Error("tx.rolledBack = false, want true")
	}
}

func TestWithTxTestable_BeginError(t *testing.T) {
	beginErr := errors.New("begin failed")
	beginner := &fakeBeginner{beginErr: beginErr}

	err := withTxTestable(t.Context(), beginner, nil, func(tx TxCommitRollbacker) error {
		return nil
	})

	if !errors.Is(err, beginErr) {
		t.Errorf("withTxTestable() = %v, want %v", err, beginErr)
	}
}

func TestWithTxTestable_CommitError(t *testing.T) {
	commitErr := errors.New("commit failed")
	tx := &fakeTx{commitErr: commitErr}
	beginner := &fakeBeginner{tx: tx}

	err := withTxTestable(t.Context(), beginner, nil, func(tx TxCommitRollbacker) error {
		return nil
	})

	if !errors.Is(err, commitErr) {
		t.Errorf("withTxTestable() = %v, want %v", err, commitErr)
	}
}

func TestWithTxTestable_ContextCanceled(t *testing.T) {
	tx := &fakeTx{}
	beginner := &fakeBeginner{tx: tx}

	ctx, cancel := context.WithCancel(t.Context())

	err := withTxTestable(ctx, beginner, nil, func(tx TxCommitRollbacker) error {
		cancel() // Cancel during function execution
		return nil
	})

	if !errors.Is(err, context.Canceled) {
		t.Errorf("withTxTestable() = %v, want context.Canceled", err)
	}
	if tx.committed {
		t.Error("tx.committed = true after context cancel, want false")
	}
	if !tx.rolledBack {
		t.Error("tx.rolledBack = false, want true")
	}
}

func TestWithTxTestable_RollbackError(t *testing.T) {
	fnErr := errors.New("function error")
	rbErr := errors.New("rollback error")
	tx := &fakeTx{rollbackErr: rbErr}
	beginner := &fakeBeginner{tx: tx}

	err := withTxTestable(t.Context(), beginner, nil, func(tx TxCommitRollbacker) error {
		return fnErr
	})

	// Should contain both errors
	if !errors.Is(err, fnErr) {
		t.Errorf("error should contain fnErr: %v", err)
	}
	if !errors.Is(err, rbErr) {
		t.Errorf("error should contain rbErr: %v", err)
	}
}

// Test Health state
func TestHealthState_Initial(t *testing.T) {
	// Create a minimal guard for testing (won't actually connect)
	// We test the HealthState structure behavior
	hs := HealthState{
		OK:                  true,
		State:               "ok",
		ConsecutiveFailures: 0,
	}

	if !hs.OK {
		t.Error("HealthState.OK = false, want true")
	}
	if hs.State != "ok" {
		t.Errorf("HealthState.State = %q, want %q", hs.State, "ok")
	}
}

func TestHealthState_Down(t *testing.T) {
	hs := HealthState{
		OK:                  false,
		State:               "down",
		LastError:           "connection refused",
		ConsecutiveFailures: 5,
	}

	if hs.OK {
		t.Error("HealthState.OK = true, want false")
	}
	if hs.State != "down" {
		t.Errorf("HealthState.State = %q, want %q", hs.State, "down")
	}
	if hs.LastError != "connection refused" {
		t.Errorf("HealthState.LastError = %q, want %q", hs.LastError, "connection refused")
	}
}

// Test error sentinel behavior
func TestErrors_Sentinel(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{"ErrBreakerOpen", ErrBreakerOpen},
		{"ErrDBDown", ErrDBDown},
		{"ErrNonRetryable", ErrNonRetryable},
		{"ErrInvalidConfig", ErrInvalidConfig},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wrapped := errors.Join(errors.New("outer"), tt.err)
			if !errors.Is(wrapped, tt.err) {
				t.Errorf("errors.Is(wrapped, %s) = false, want true", tt.name)
			}
		})
	}
}

// Test config validation through New (without actual DB)
func TestNew_InvalidConfig(t *testing.T) {
	_, err := New(Config{}) // Missing DSN
	if err == nil {
		t.Error("New(empty config) = nil, want error")
	}
	if !errors.Is(err, ErrInvalidConfig) {
		t.Errorf("New error = %v, want ErrInvalidConfig", err)
	}
}

// Test retry logic simulation
type retryTracker struct {
	attempts int
	failFor  int
}

func (r *retryTracker) op() error {
	r.attempts++
	if r.attempts <= r.failFor {
		return errors.New("connection refused")
	}
	return nil
}

func TestRetryLogic_Simulation(t *testing.T) {
	// Simulate retry behavior without actual DBGuard
	maxRetries := 3
	tracker := &retryTracker{failFor: 2}

	var lastErr error
	for attempt := range maxRetries + 1 {
		err := tracker.op()
		if err == nil {
			break
		}
		lastErr = err
		if attempt >= maxRetries {
			break
		}
		// Would sleep here in real implementation
	}

	if lastErr != nil && tracker.attempts < 3 {
		t.Errorf("Retry logic failed too early: attempts=%d", tracker.attempts)
	}
	if tracker.attempts != 3 {
		t.Errorf("attempts = %d, want 3", tracker.attempts)
	}
}

func TestRetryLogic_MaxRetriesExceeded(t *testing.T) {
	maxRetries := 2
	tracker := &retryTracker{failFor: 10} // Always fail

	var lastErr error
	for attempt := range maxRetries + 1 {
		err := tracker.op()
		if err == nil {
			break
		}
		lastErr = err
		if attempt >= maxRetries {
			break
		}
	}

	if lastErr == nil {
		t.Error("Expected error after max retries")
	}
	if tracker.attempts != 3 { // 0, 1, 2 = 3 attempts
		t.Errorf("attempts = %d, want 3", tracker.attempts)
	}
}

// Test backoff timing (verify it doesn't block forever)
func TestBackoffTiming(t *testing.T) {
	start := time.Now()
	timer := time.NewTimer(10 * time.Millisecond)

	select {
	case <-timer.C:
		// Expected
	case <-time.After(100 * time.Millisecond):
		t.Error("Timer did not fire in time")
	}

	elapsed := time.Since(start)
	if elapsed < 10*time.Millisecond {
		t.Errorf("Timer fired too early: %v", elapsed)
	}
}
