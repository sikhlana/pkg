package mysqlfaults_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/faults"
	"go.saifmahmud.name/pkg/mysql/mysqlfaults"
)

func TestFromMappedNumbers(t *testing.T) {
	t.Parallel()

	tests := []struct {
		number   uint16
		message  string
		sentinel error
		category faults.Category
	}{
		{number: 1062, sentinel: faults.ErrUniqueViolation, category: faults.Constraint},
		{number: 1451, sentinel: faults.ErrForeignKeyViolation, category: faults.Constraint},
		{number: 1452, sentinel: faults.ErrForeignKeyViolation, category: faults.Constraint},
		{number: 1216, sentinel: faults.ErrForeignKeyViolation, category: faults.Constraint},
		{number: 1217, sentinel: faults.ErrForeignKeyViolation, category: faults.Constraint},
		{number: 1048, sentinel: faults.ErrNotNullViolation, category: faults.Constraint},
		{number: 1364, sentinel: faults.ErrNotNullViolation, category: faults.Constraint},
		{number: 3819, sentinel: faults.ErrCheckViolation, category: faults.Constraint},
		{number: 1366, sentinel: faults.ErrInvalidValue, category: faults.Input},
		{number: 1292, sentinel: faults.ErrInvalidValue, category: faults.Input},
		{number: 1265, sentinel: faults.ErrInvalidValue, category: faults.Input},
		{number: 1406, sentinel: faults.ErrValueTooLong, category: faults.Input},
		{number: 1264, sentinel: faults.ErrValueOutOfRange, category: faults.Input},
		{
			number:   1690,
			message:  "BIGINT UNSIGNED value is out of range in '(`shop`.`items`.`stock` - 5)'",
			sentinel: faults.ErrValueOutOfRange,
			category: faults.Input,
		},
		{number: 1213, sentinel: faults.ErrDeadlock, category: faults.Contention},
		{number: 1205, sentinel: faults.ErrLockNotAvailable, category: faults.Contention},
		{number: 3572, sentinel: faults.ErrLockNotAvailable, category: faults.Contention},
		{number: 3024, sentinel: mysqlfaults.ErrStatementTimeout, category: faults.Timeout},
		{number: 1053, sentinel: faults.ErrShutdown, category: faults.Unavailable},
		{number: 1836, sentinel: faults.ErrReadOnly, category: faults.Unavailable},
		{
			number:   1290,
			message:  "The MySQL server is running with the --read-only option so it cannot execute this statement",
			sentinel: faults.ErrReadOnly,
			category: faults.Unavailable,
		},
		{
			number:   1290,
			message:  "The MySQL server is running with the --super-read-only option so it cannot execute this statement",
			sentinel: faults.ErrReadOnly,
			category: faults.Unavailable,
		},
		{
			number:   1290,
			message:  "The MySQL server is running with the --read-only (super) option so it cannot execute this statement",
			sentinel: faults.ErrReadOnly,
			category: faults.Unavailable,
		},
		{
			number:   1290,
			message:  "Der MySQL-Server läuft mit der Option --super-read-only und kann diese Anweisung deswegen nicht ausführen",
			sentinel: faults.ErrReadOnly,
			category: faults.Unavailable,
		},
		{number: 1040, sentinel: faults.ErrTooManyConnections, category: faults.Capacity},
		{number: 1146, sentinel: faults.ErrUndefinedTable, category: faults.Missing},
		{number: 1054, sentinel: faults.ErrUndefinedColumn, category: faults.Missing},
		{number: 1044, sentinel: faults.ErrAccessDenied, category: faults.Denied},
		{number: 1045, sentinel: faults.ErrAccessDenied, category: faults.Denied},
		{number: 1142, sentinel: faults.ErrAccessDenied, category: faults.Denied},
		{number: 1143, sentinel: faults.ErrAccessDenied, category: faults.Denied},
		{number: 1227, sentinel: faults.ErrAccessDenied, category: faults.Denied},
		{number: 1698, sentinel: faults.ErrAccessDenied, category: faults.Denied},
		{number: 3118, sentinel: faults.ErrAccessDenied, category: faults.Denied},
	}

	for _, tt := range tests {
		code := strconv.Itoa(int(tt.number))

		t.Run(code+" "+tt.message, func(t *testing.T) {
			t.Parallel()

			err := mysqlfaults.From(
				fmt.Errorf("querying: %w", &mysql.MySQLError{Number: tt.number, Message: tt.message}),
			)

			fault, isFault := asFault(err)

			require.True(t, isFault)
			assert.Equal(t, code, fault.FaultCode())
			assert.Equal(t, tt.category, fault.Category())

			for _, sentinel := range sentinels {
				assert.Equal(t, errors.Is(sentinel, tt.sentinel), errors.Is(err, sentinel), "errors.Is(%q)", sentinel)
			}
		})
	}
}

func TestFromSpecScenarios(t *testing.T) {
	t.Parallel()

	t.Run("a duplicate entry", func(t *testing.T) {
		t.Parallel()

		err := mysqlfaults.From(&mysql.MySQLError{Number: 1062})

		code, _ := faults.CodeOf(err)
		category, _ := faults.CategoryOf(err)

		require.ErrorIs(t, err, faults.ErrUniqueViolation)
		assert.Equal(t, "1062", code)
		assert.Equal(t, faults.Constraint, category)
	})

	t.Run("a lock wait timeout", func(t *testing.T) {
		t.Parallel()

		err := mysqlfaults.From(&mysql.MySQLError{Number: 1205})

		category, _ := faults.CategoryOf(err)

		code, _ := faults.CodeOf(err)

		require.ErrorIs(t, err, faults.ErrLockNotAvailable)
		assert.Equal(t, "1205", code)
		assert.True(t, category.Transient())
	})

	t.Run("reading the driver error", func(t *testing.T) {
		t.Parallel()

		message := "Duplicate entry 'alice@example.com' for key 'users.email'"
		err := mysqlfaults.From(&mysql.MySQLError{Number: 1062, Message: message})

		myErr, isMyErr := errors.AsType[*mysql.MySQLError](err)

		require.True(t, isMyErr)
		assert.Equal(t, message, myErr.Message)
		require.ErrorIs(t, err, &mysql.MySQLError{Number: 1062})
	})
}

func TestFromPassesThrough(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
	}{
		{
			name: "an unmapped number",
			err:  &mysql.MySQLError{Number: 1064, Message: "You have an error in your SQL syntax"},
		},
		{
			name: "another option's 1290",
			err: &mysql.MySQLError{
				Number:  1290,
				Message: "The MySQL server is running with the --secure-file-priv option so it cannot execute this statement",
			},
		},
		{name: "an invalid connection", err: mysql.ErrInvalidConn},
		{name: "a context error", err: fmt.Errorf("querying: %w", context.Canceled)},
		{name: "an ordinary error", err: errors.New("dialing")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Same(t, tt.err, mysqlfaults.From(tt.err))
		})
	}
}

func TestFromNil(t *testing.T) {
	t.Parallel()

	assert.NoError(t, mysqlfaults.From(nil))
}

func TestFromTwice(t *testing.T) {
	t.Parallel()

	fault := mysqlfaults.From(&mysql.MySQLError{Number: 1062})
	wrapped := fmt.Errorf("creating user: %w", fault)

	assert.Same(t, fault, mysqlfaults.From(fault))
	assert.Same(t, wrapped, mysqlfaults.From(wrapped))
}

func TestFromNoRows(t *testing.T) {
	t.Parallel()

	fault := mysqlfaults.From(fmt.Errorf("scanning: %w", sql.ErrNoRows))

	code, _ := faults.CodeOf(fault)
	category, _ := faults.CategoryOf(fault)

	require.ErrorIs(t, fault, faults.ErrNoRows)
	require.ErrorIs(t, fault, sql.ErrNoRows)
	require.EqualError(t, fault, "no rows (NO_ROWS)")
	assert.Equal(t, "NO_ROWS", code)
	assert.Equal(t, faults.Missing, category)
	assert.Empty(t, mysqlfaults.Code(fault))
}

func TestCode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want string
	}{
		{name: "mapped", err: &mysql.MySQLError{Number: 1062}, want: "1062"},
		{name: "unmapped", err: fmt.Errorf("parsing: %w", &mysql.MySQLError{Number: 1064}), want: "1064"},
		{name: "a fault", err: mysqlfaults.From(&mysql.MySQLError{Number: 1213}), want: "1213"},
		{name: "no MySQL error", err: mysql.ErrInvalidConn, want: ""},
		{name: "nil", err: nil, want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, mysqlfaults.Code(tt.err))
		})
	}
}
