package faults_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"go.saifmahmud.name/pkg/faults"
)

func TestSentinelsAreDistinct(t *testing.T) {
	t.Parallel()

	sentinels := []error{
		faults.ErrUniqueViolation,
		faults.ErrForeignKeyViolation,
		faults.ErrNotNullViolation,
		faults.ErrCheckViolation,
		faults.ErrInvalidValue,
		faults.ErrValueTooLong,
		faults.ErrValueOutOfRange,
		faults.ErrDeadlock,
		faults.ErrLockNotAvailable,
		faults.ErrShutdown,
		faults.ErrReadOnly,
		faults.ErrTooManyConnections,
		faults.ErrNoRows,
		faults.ErrUndefinedTable,
		faults.ErrUndefinedColumn,
		faults.ErrAccessDenied,
	}

	for i, a := range sentinels {
		t.Run(a.Error(), func(t *testing.T) {
			t.Parallel()

			for j, b := range sentinels {
				assert.Equal(t, i == j, errors.Is(a, b), "errors.Is(%q, %q)", a, b)
			}
		})
	}
}
