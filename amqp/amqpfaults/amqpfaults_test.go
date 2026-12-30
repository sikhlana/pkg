package amqpfaults_test

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"testing"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/amqp/amqpfaults"
	"go.saifmahmud.name/pkg/faults"
)

func TestFromMappedCodes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		code     int
		sentinel error
		category faults.Category
	}{
		{code: 320, sentinel: amqpfaults.ErrConnectionForced, category: faults.Unavailable},
		{code: 541, sentinel: amqpfaults.ErrInternalError, category: faults.Unavailable},
		{code: 405, sentinel: amqpfaults.ErrResourceLocked, category: faults.Contention},
		{code: 506, sentinel: amqpfaults.ErrResourceError, category: faults.Capacity},
		{code: 406, sentinel: amqpfaults.ErrPreconditionFailed, category: faults.Constraint},
		{code: 311, sentinel: amqpfaults.ErrContentTooLarge, category: faults.Input},
		{code: 404, sentinel: amqpfaults.ErrNotFound, category: faults.Missing},
		{code: 402, sentinel: amqpfaults.ErrInvalidPath, category: faults.Missing},
		{code: 403, sentinel: faults.ErrAccessDenied, category: faults.Denied},
		{code: 530, sentinel: faults.ErrAccessDenied, category: faults.Denied},
	}

	for _, tt := range tests {
		code := strconv.Itoa(tt.code)

		t.Run(code, func(t *testing.T) {
			t.Parallel()

			err := amqpfaults.From(fmt.Errorf("declaring queue: %w", &amqp.Error{Code: tt.code, Server: true}))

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

	t.Run("a missing queue", func(t *testing.T) {
		t.Parallel()

		err := amqpfaults.From(&amqp.Error{Code: amqp.NotFound, Server: true})

		code, _ := faults.CodeOf(err)
		category, _ := faults.CategoryOf(err)

		require.ErrorIs(t, err, amqpfaults.ErrNotFound)
		assert.Equal(t, "404", code)
		assert.Equal(t, faults.Missing, category)
	})

	t.Run("a redeclare with different arguments", func(t *testing.T) {
		t.Parallel()

		err := amqpfaults.From(&amqp.Error{Code: amqp.PreconditionFailed, Server: true})

		category, _ := faults.CategoryOf(err)

		require.ErrorIs(t, err, amqpfaults.ErrPreconditionFailed)
		assert.False(t, category.Transient())
	})

	t.Run("the broker closes the connection", func(t *testing.T) {
		t.Parallel()

		err := amqpfaults.From(&amqp.Error{Code: amqp.ConnectionForced, Server: true})

		category, _ := faults.CategoryOf(err)

		require.ErrorIs(t, err, amqpfaults.ErrConnectionForced)
		assert.True(t, category.Transient())
	})

	t.Run("publishing on a closed channel", func(t *testing.T) {
		t.Parallel()

		err := amqpfaults.From(fmt.Errorf("publishing: %w", amqp.ErrClosed))

		fault, isFault := asFault(err)

		require.True(t, isFault)
		require.ErrorIs(t, err, amqpfaults.ErrClosed)
		require.ErrorIs(t, err, amqp.ErrClosed)
		assert.Equal(t, "CLOSED", fault.FaultCode())
		assert.Equal(t, faults.Unavailable, fault.Category())
		assert.Equal(t, "504", amqpfaults.Code(err))
	})

	t.Run("reading the reason", func(t *testing.T) {
		t.Parallel()

		reason := "NOT_FOUND - no queue 'orders' in vhost 'shop'"
		err := amqpfaults.From(&amqp.Error{Code: amqp.NotFound, Reason: reason, Server: true})

		amqpErr, isAMQPErr := errors.AsType[*amqp.Error](err)

		require.True(t, isAMQPErr)
		assert.Equal(t, reason, amqpErr.Reason)
		assert.NotContains(t, err.Error(), "orders")
	})
}

func TestFromPassesThrough(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
	}{
		{name: "a protocol error", err: &amqp.Error{Code: amqp.UnexpectedFrame, Server: true}},
		{name: "a server's channel error", err: &amqp.Error{Code: amqp.ChannelError, Server: true}},
		{name: "channel ids exhausted", err: amqp.ErrChannelMax},
		{name: "no consumers", err: &amqp.Error{Code: amqp.NoConsumers, Server: true}},
		{name: "a context error", err: fmt.Errorf("publishing: %w", context.Canceled)},
		{name: "an ordinary error", err: errors.New("dialing")},
		{name: "an error wrapping a graceful close", err: fmt.Errorf("consuming: %w", errGracefulClose)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Same(t, tt.err, amqpfaults.From(tt.err))
		})
	}
}

func TestFromNil(t *testing.T) {
	t.Parallel()

	require.NoError(t, amqpfaults.From(nil))
	require.NoError(t, amqpfaults.From(errGracefulClose), "NotifyClose after a normal close")
}

func TestFromTwice(t *testing.T) {
	t.Parallel()

	fault := amqpfaults.From(&amqp.Error{Code: amqp.NotFound, Server: true})
	wrapped := fmt.Errorf("declaring queue: %w", fault)

	assert.Same(t, fault, amqpfaults.From(fault))
	assert.Same(t, wrapped, amqpfaults.From(wrapped))
}

func TestFromReturn(t *testing.T) {
	t.Parallel()

	t.Run("an unroutable message", func(t *testing.T) {
		t.Parallel()

		err := amqpfaults.FromReturn(amqp.Return{ReplyCode: amqp.NoRoute, ReplyText: "NO_ROUTE", RoutingKey: "orders"})

		fault, isFault := asFault(err)

		require.True(t, isFault)
		require.ErrorIs(t, err, amqpfaults.ErrNoRoute)
		assert.Equal(t, "312", fault.FaultCode())
		assert.Equal(t, faults.Missing, fault.Category())
		require.NoError(t, fault.Unwrap())
		require.EqualError(t, err, "no route (AMQP 312)")
	})

	t.Run("an unmapped return", func(t *testing.T) {
		t.Parallel()

		err := amqpfaults.FromReturn(amqp.Return{ReplyCode: amqp.NoConsumers})

		fault, isFault := asFault(err)

		require.True(t, isFault)
		assert.Equal(t, "313", fault.FaultCode())
		assert.Equal(t, faults.Unknown, fault.Category())
		require.NoError(t, fault.Unwrap())

		for _, sentinel := range sentinels {
			assert.NotErrorIs(t, err, sentinel)
		}
	})
}

func TestCode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want string
	}{
		{name: "mapped", err: &amqp.Error{Code: amqp.NotFound}, want: "404"},
		{
			name: "a protocol error",
			err:  fmt.Errorf("publishing: %w", &amqp.Error{Code: amqp.UnexpectedFrame}),
			want: "505",
		},
		{name: "closed", err: amqp.ErrClosed, want: "504"},
		{name: "a fault", err: amqpfaults.From(&amqp.Error{Code: amqp.ResourceLocked}), want: "405"},
		{name: "no AMQP error", err: errors.New("dialing"), want: ""},
		{name: "nil", err: nil, want: ""},
		{name: "a graceful close", err: errGracefulClose, want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, amqpfaults.Code(tt.err))
		})
	}
}
