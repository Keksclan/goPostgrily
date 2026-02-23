package postgrily

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func TestIsTransient_NilError(t *testing.T) {
	if isTransient(nil) {
		t.Error("isTransient(nil) = true, want false")
	}
}

func TestIsTransient_ContextCanceled(t *testing.T) {
	if isTransient(context.Canceled) {
		t.Error("isTransient(context.Canceled) = true, want false")
	}
}

func TestIsTransient_ContextDeadlineExceeded(t *testing.T) {
	if isTransient(context.DeadlineExceeded) {
		t.Error("isTransient(context.DeadlineExceeded) = true, want false")
	}
}

func TestIsTransient_SqlErrConnDone(t *testing.T) {
	if !isTransient(sql.ErrConnDone) {
		t.Error("isTransient(sql.ErrConnDone) = false, want true")
	}
}

func TestIsTransient_SqlErrNoRows(t *testing.T) {
	if isTransient(sql.ErrNoRows) {
		t.Error("isTransient(sql.ErrNoRows) = true, want false")
	}
}

func TestIsTransient_TransientSubstrings(t *testing.T) {
	transientErrors := []string{
		"connection refused",
		"CONNECTION REFUSED", // case insensitive
		"dial tcp: connection reset by peer",
		"read: connection timed out",
		"write: broken pipe",
		"unexpected EOF",
		"no connection to host",
		"server closed connection",
		"network is unreachable",
		"i/o timeout",
		"temporary failure in name resolution",
		"too many connections",
	}

	for _, msg := range transientErrors {
		err := errors.New(msg)
		if !isTransient(err) {
			t.Errorf("isTransient(%q) = false, want true", msg)
		}
	}
}

func TestIsTransient_NonTransient(t *testing.T) {
	nonTransientErrors := []string{
		"unique violation",
		"foreign key constraint",
		"syntax error",
		"permission denied",
		"table does not exist",
		"invalid input syntax",
	}

	for _, msg := range nonTransientErrors {
		err := errors.New(msg)
		if isTransient(err) {
			t.Errorf("isTransient(%q) = true, want false", msg)
		}
	}
}

func TestIsTransient_WrappedContext(t *testing.T) {
	wrapped := errors.Join(errors.New("operation failed"), context.Canceled)
	if isTransient(wrapped) {
		t.Error("isTransient(wrapped context.Canceled) = true, want false")
	}
}

func TestIsTransient_WrappedConnDone(t *testing.T) {
	wrapped := errors.Join(errors.New("operation failed"), sql.ErrConnDone)
	if !isTransient(wrapped) {
		t.Error("isTransient(wrapped sql.ErrConnDone) = false, want true")
	}
}
