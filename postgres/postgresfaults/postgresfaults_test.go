package postgresfaults_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/faults"
	"go.saifmahmud.name/pkg/postgres/postgresfaults"
)

func TestFromMappedCodes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		code     string
		sentinel error
		category faults.Category
	}{
		{code: "23505", sentinel: faults.ErrUniqueViolation, category: faults.Constraint},
		{code: "23503", sentinel: faults.ErrForeignKeyViolation, category: faults.Constraint},
		{code: "23001", sentinel: faults.ErrForeignKeyViolation, category: faults.Constraint},
		{code: "23502", sentinel: faults.ErrNotNullViolation, category: faults.Constraint},
		{code: "23514", sentinel: faults.ErrCheckViolation, category: faults.Constraint},
		{code: "23P01", sentinel: postgresfaults.ErrExclusionViolation, category: faults.Constraint},
		{code: "22P02", sentinel: faults.ErrInvalidValue, category: faults.Input},
		{code: "22001", sentinel: faults.ErrValueTooLong, category: faults.Input},
		{code: "22003", sentinel: faults.ErrValueOutOfRange, category: faults.Input},
		{code: "40001", sentinel: postgresfaults.ErrSerializationFailure, category: faults.Contention},
		{code: "40P01", sentinel: faults.ErrDeadlock, category: faults.Contention},
		{code: "55P03", sentinel: faults.ErrLockNotAvailable, category: faults.Contention},
		{code: "57014", sentinel: postgresfaults.ErrQueryCanceled, category: faults.Timeout},
		{code: "57P01", sentinel: faults.ErrShutdown, category: faults.Unavailable},
		{code: "57P02", sentinel: faults.ErrShutdown, category: faults.Unavailable},
		{code: "57P03", sentinel: postgresfaults.ErrStarting, category: faults.Unavailable},
		{code: "57P05", sentinel: postgresfaults.ErrIdleTimeout, category: faults.Unavailable},
		{code: "25P03", sentinel: postgresfaults.ErrIdleTimeout, category: faults.Unavailable},
		{code: "25006", sentinel: faults.ErrReadOnly, category: faults.Unavailable},
		{code: "53300", sentinel: faults.ErrTooManyConnections, category: faults.Capacity},
		{code: "42P01", sentinel: faults.ErrUndefinedTable, category: faults.Missing},
		{code: "42703", sentinel: faults.ErrUndefinedColumn, category: faults.Missing},
		{code: "42501", sentinel: faults.ErrAccessDenied, category: faults.Denied},
		{code: "28000", sentinel: faults.ErrAccessDenied, category: faults.Denied},
		{code: "28P01", sentinel: faults.ErrAccessDenied, category: faults.Denied},
	}

	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			t.Parallel()

			err := postgresfaults.From(fmt.Errorf("querying: %w", &pgconn.PgError{Code: tt.code}))

			fault, isFault := asFault(err)

			require.True(t, isFault)
			assert.Equal(t, tt.code, fault.FaultCode())
			assert.Equal(t, tt.category, fault.Category())

			for _, sentinel := range sentinels {
				assert.Equal(t, errors.Is(sentinel, tt.sentinel), errors.Is(err, sentinel), "errors.Is(%q)", sentinel)
			}

			category, found := faults.CategoryOf(err)

			assert.True(t, found)
			assert.Equal(t, tt.category, category)
		})
	}
}

func TestFromSpecScenarios(t *testing.T) {
	t.Parallel()

	t.Run("a duplicate key", func(t *testing.T) {
		t.Parallel()

		err := postgresfaults.From(&pgconn.PgError{Code: "23505"})

		code, _ := faults.CodeOf(err)
		category, _ := faults.CategoryOf(err)

		require.ErrorIs(t, err, faults.ErrUniqueViolation)
		assert.Equal(t, "23505", code)
		assert.Equal(t, faults.Constraint, category)
	})

	t.Run("a server starting up", func(t *testing.T) {
		t.Parallel()

		err := postgresfaults.From(&pgconn.PgError{Code: "57P03"})

		category, _ := faults.CategoryOf(err)

		require.ErrorIs(t, err, postgresfaults.ErrStarting)
		assert.Equal(t, faults.Unavailable, category)
	})

	t.Run("a deadlock", func(t *testing.T) {
		t.Parallel()

		err := postgresfaults.From(&pgconn.PgError{Code: "40P01"})

		category, _ := faults.CategoryOf(err)

		require.ErrorIs(t, err, faults.ErrDeadlock)
		assert.True(t, category.Transient())
	})

	t.Run("reading the driver error", func(t *testing.T) {
		t.Parallel()

		detail := "Key (email)=(alice@example.com) already exists."
		err := postgresfaults.From(&pgconn.PgError{Code: "23505", Detail: detail})

		pgErr, isPgErr := errors.AsType[*pgconn.PgError](err)

		require.True(t, isPgErr)
		assert.Equal(t, detail, pgErr.Detail)
	})
}

func TestFromClassFallback(t *testing.T) {
	t.Parallel()

	tests := []struct {
		code     string
		category faults.Category
	}{
		{code: "08006", category: faults.Unavailable},
		{code: "22012", category: faults.Input},
		{code: "23000", category: faults.Constraint},
		{code: "28001", category: faults.Denied},
		{code: "53100", category: faults.Capacity},
	}

	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			t.Parallel()

			err := postgresfaults.From(&pgconn.PgError{Code: tt.code})

			fault, isFault := asFault(err)

			require.True(t, isFault)
			assert.Equal(t, tt.code, fault.FaultCode())
			assert.Equal(t, tt.category, fault.Category())

			for _, sentinel := range sentinels {
				assert.NotErrorIs(t, err, sentinel)
			}
		})
	}
}

func TestFromPassesThrough(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
	}{
		{name: "statement completion unknown", err: &pgconn.PgError{Code: "40003"}},
		{name: "protocol violation", err: &pgconn.PgError{Code: "08P01"}},
		{name: "transaction resolution unknown", err: &pgconn.PgError{Code: "08007"}},
		{name: "configuration limit exceeded", err: &pgconn.PgError{Code: "53400"}},
		{name: "outside the known classes", err: &pgconn.PgError{Code: "42601"}},
		{name: "a context error", err: fmt.Errorf("querying: %w", context.Canceled)},
		{name: "an ordinary error", err: errors.New("dialing")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Same(t, tt.err, postgresfaults.From(tt.err))
		})
	}
}

func TestFromNil(t *testing.T) {
	t.Parallel()

	assert.NoError(t, postgresfaults.From(nil))
}

func TestFromTwice(t *testing.T) {
	t.Parallel()

	fault := postgresfaults.From(&pgconn.PgError{Code: "23505"})
	wrapped := fmt.Errorf("creating user: %w", fault)

	assert.Same(t, fault, postgresfaults.From(fault))
	assert.Same(t, wrapped, postgresfaults.From(wrapped))
}

func TestFromNoRows(t *testing.T) {
	t.Parallel()

	for name, err := range map[string]error{"sql": sql.ErrNoRows, "pgx": pgx.ErrNoRows} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			fault := postgresfaults.From(err)

			code, _ := faults.CodeOf(fault)
			category, _ := faults.CategoryOf(fault)

			require.ErrorIs(t, fault, faults.ErrNoRows)
			require.ErrorIs(t, fault, sql.ErrNoRows)
			assert.Equal(t, "NO_ROWS", code)
			assert.Equal(t, faults.Missing, category)
			require.EqualError(t, fault, "no rows (NO_ROWS)")
			assert.Empty(t, postgresfaults.Code(fault))
		})
	}
}

func TestCode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want string
	}{
		{name: "mapped", err: &pgconn.PgError{Code: "23505"}, want: "23505"},
		{name: "unmapped", err: fmt.Errorf("parsing: %w", &pgconn.PgError{Code: "42601"}), want: "42601"},
		{name: "a fault", err: postgresfaults.From(&pgconn.PgError{Code: "40P01"}), want: "40P01"},
		{name: "no Postgres error", err: errors.New("dialing"), want: ""},
		{name: "nil", err: nil, want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, postgresfaults.Code(tt.err))
		})
	}
}
