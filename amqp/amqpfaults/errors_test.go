package amqpfaults_test

import (
	"testing"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/amqp/amqpfaults"
	"go.saifmahmud.name/pkg/faults"
)

var (
	_ faults.Categorizer = (*amqpfaults.Error)(nil)
	_ faults.FaultCoder  = (*amqpfaults.Error)(nil)
)

func TestErrorMessage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want string
	}{
		{
			name: "mapped",
			err: amqpfaults.From(&amqp.Error{
				Code:   amqp.NotFound,
				Reason: "NOT_FOUND - no queue 'orders' in vhost 'shop'",
				Server: true,
			}),
			want: "not found (AMQP 404)",
		},
		{name: "closed", err: amqpfaults.From(amqp.ErrClosed), want: "closed (CLOSED)"},
		{
			name: "an unmapped return",
			err:  amqpfaults.FromReturn(amqp.Return{ReplyCode: 313}),
			want: "unknown (AMQP 313)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			require.EqualError(t, tt.err, tt.want)
			assert.NotContains(t, tt.err.Error(), "orders")
		})
	}
}

func TestErrorUnwrap(t *testing.T) {
	t.Parallel()

	amqpErr := &amqp.Error{Code: amqp.NotFound, Reason: "NOT_FOUND - no queue 'orders' in vhost 'shop'", Server: true}

	fault, isFault := asFault(amqpfaults.From(amqpErr))

	require.True(t, isFault)
	assert.Same(t, amqpErr, fault.Unwrap())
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

	amqpErr := &amqp.Error{Code: amqp.NotFound, Reason: "NOT_FOUND - no queue 'orders'", Server: true}
	fault := amqpfaults.From(amqpErr)

	for name, err := range map[string]error{"fault": fault, "driver error": amqpErr} {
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
