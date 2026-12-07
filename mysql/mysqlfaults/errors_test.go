package mysqlfaults_test

import (
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/faults"
	"go.saifmahmud.name/pkg/mysql/mysqlfaults"
)

var (
	_ faults.Categorizer = (*mysqlfaults.Error)(nil)
	_ faults.FaultCoder  = (*mysqlfaults.Error)(nil)
)

func TestErrorMessage(t *testing.T) {
	t.Parallel()

	fault := mysqlfaults.From(&mysql.MySQLError{
		Number:  1062,
		Message: "Duplicate entry 'alice@example.com' for key 'users.email'",
	})

	require.EqualError(t, fault, "unique violation (MySQL error 1062)")
	assert.NotContains(t, fault.Error(), "alice@example.com")
}

func TestErrorMessageDropsTheValue(t *testing.T) {
	t.Parallel()

	tests := []struct {
		number  uint16
		message string
		value   string
		want    string
	}{
		{
			number:  1364,
			message: "Field 'api_key' doesn't have a default value",
			value:   "api_key",
			want:    "not null violation (MySQL error 1364)",
		},
		{
			number:  1292,
			message: "Incorrect datetime value: '2026-13-01' for column 'at' at row 1",
			value:   "2026-13-01",
			want:    "invalid value (MySQL error 1292)",
		},
		{
			number:  1265,
			message: "Data truncated for column 'status' at row 1",
			value:   "status",
			want:    "invalid value (MySQL error 1265)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			t.Parallel()

			fault := mysqlfaults.From(&mysql.MySQLError{Number: tt.number, Message: tt.message})

			require.EqualError(t, fault, tt.want)
			assert.NotContains(t, fault.Error(), tt.value)
		})
	}
}

func TestErrorUnwrap(t *testing.T) {
	t.Parallel()

	myErr := &mysql.MySQLError{Number: 1062, Message: "Duplicate entry 'alice@example.com' for key 'users.email'"}

	fault, isFault := asFault(mysqlfaults.From(myErr))

	require.True(t, isFault)
	assert.Same(t, myErr, fault.Unwrap())
}

// The interfaces httpproblem reads a problem's members through, mirrored so this module needn't import it.
type (
	coder interface {
		error
		Code() string
	}
	statusCoder interface {
		error
		StatusCode() int
	}
	titler interface {
		error
		Title() string
	}
	detailer interface {
		error
		Detail() string
	}
	typer interface {
		error
		Type() string
	}
	instancer interface {
		error
		Instance() string
	}
	extender interface {
		error
		Extensions() map[string]any
	}
)

func TestErrorAddsNothingToProblems(t *testing.T) {
	t.Parallel()

	myErr := &mysql.MySQLError{Number: 1062, Message: "Duplicate entry 'alice@example.com' for key 'users.email'"}
	fault := mysqlfaults.From(myErr)

	for name, err := range map[string]error{"fault": fault, "driver error": myErr} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.NotImplements(t, (*coder)(nil), err)
			assert.NotImplements(t, (*statusCoder)(nil), err)
			assert.NotImplements(t, (*titler)(nil), err)
			assert.NotImplements(t, (*detailer)(nil), err)
			assert.NotImplements(t, (*typer)(nil), err)
			assert.NotImplements(t, (*instancer)(nil), err)
			assert.NotImplements(t, (*extender)(nil), err)
		})
	}
}
