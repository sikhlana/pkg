package postgresfaults_test

import (
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/faults"
	"go.saifmahmud.name/pkg/postgres/postgresfaults"
)

var (
	_ faults.Categorizer = (*postgresfaults.Error)(nil)
	_ faults.FaultCoder  = (*postgresfaults.Error)(nil)
)

func TestErrorMessage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want string
	}{
		{
			name: "with a constraint",
			err: &pgconn.PgError{
				Code:           "23505",
				ConstraintName: "users_email_key",
				Message:        `duplicate key value violates unique constraint "users_email_key"`,
				Detail:         "Key (email)=(alice@example.com) already exists.",
			},
			want: "unique violation (SQLSTATE 23505, constraint users_email_key)",
		},
		{
			name: "without a constraint",
			err:  &pgconn.PgError{Code: "40P01", Message: "deadlock detected"},
			want: "deadlock (SQLSTATE 40P01)",
		},
		{
			name: "mapped by its class",
			err:  &pgconn.PgError{Code: "23000", Message: "integrity constraint violation"},
			want: "constraint (SQLSTATE 23000)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fault := postgresfaults.From(tt.err)

			require.EqualError(t, fault, tt.want)
			assert.NotContains(t, fault.Error(), "alice@example.com")
		})
	}
}

func TestErrorConstraint(t *testing.T) {
	t.Parallel()

	fault, isFault := asFault(postgresfaults.From(&pgconn.PgError{
		Code:           "23503",
		ConstraintName: "orders_user_id_fkey",
	}))

	require.True(t, isFault)
	assert.Equal(t, "orders_user_id_fkey", fault.Constraint())

	fault, isFault = asFault(postgresfaults.From(&pgconn.PgError{Code: "40P01"}))

	require.True(t, isFault)
	assert.Empty(t, fault.Constraint())
}

func TestErrorUnwrap(t *testing.T) {
	t.Parallel()

	pgErr := &pgconn.PgError{Code: "23505", Detail: "Key (email)=(alice@example.com) already exists."}

	fault, isFault := asFault(postgresfaults.From(pgErr))

	require.True(t, isFault)
	assert.Same(t, pgErr, fault.Unwrap())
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

	pgErr := &pgconn.PgError{Code: "23505", ConstraintName: "users_email_key"}
	fault := postgresfaults.From(pgErr)

	for name, err := range map[string]error{"fault": fault, "driver error": pgErr} {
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
