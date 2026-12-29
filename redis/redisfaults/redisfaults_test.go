package redisfaults_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/faults"
	"go.saifmahmud.name/pkg/redis/redisfaults"
)

func TestFromMappedReplies(t *testing.T) {
	t.Parallel()

	tests := []struct {
		reply    string
		code     string
		sentinel error
		category faults.Category
	}{
		{
			reply:    "WRONGTYPE Operation against a key holding the wrong kind of value",
			code:     "WRONGTYPE",
			sentinel: redisfaults.ErrWrongType,
			category: faults.Constraint,
		},
		{
			reply:    "BUSYGROUP Consumer Group name already exists",
			code:     "BUSYGROUP",
			sentinel: redisfaults.ErrBusyGroup,
			category: faults.Constraint,
		},
		{
			reply:    "NOGROUP No such key 'orders' or consumer group 'billing'",
			code:     "NOGROUP",
			sentinel: redisfaults.ErrNoGroup,
			category: faults.Missing,
		},
		{
			reply:    "NOSCRIPT No matching script. Please use EVAL.",
			code:     "NOSCRIPT",
			sentinel: redisfaults.ErrNoScript,
			category: faults.Missing,
		},
		{
			reply:    "EXECABORT Transaction discarded because of previous errors.",
			code:     "EXECABORT",
			sentinel: redisfaults.ErrExecAbort,
			category: faults.Unknown,
		},
		{
			reply:    "CROSSSLOT Keys in request don't hash to the same slot",
			code:     "CROSSSLOT",
			sentinel: redisfaults.ErrCrossSlot,
			category: faults.Input,
		},
		{
			reply:    "OOM command not allowed when used memory > 'maxmemory'.",
			code:     "OOM",
			sentinel: redisfaults.ErrOutOfMemory,
			category: faults.Capacity,
		},
		{
			reply:    "BUSY Redis is busy running a script.",
			code:     "BUSY",
			sentinel: redisfaults.ErrBusy,
			category: faults.Capacity,
		},
		{
			reply:    "ERR max number of clients reached",
			code:     "ERR",
			sentinel: faults.ErrTooManyConnections,
			category: faults.Capacity,
		},
		{
			reply:    "ERR max number of clients + cluster connections reached",
			code:     "ERR",
			sentinel: faults.ErrTooManyConnections,
			category: faults.Capacity,
		},
		{
			reply:    "LOADING Redis is loading the dataset in memory",
			code:     "LOADING",
			sentinel: redisfaults.ErrLoading,
			category: faults.Unavailable,
		},
		{
			reply:    "READONLY You can't write against a read only replica.",
			code:     "READONLY",
			sentinel: faults.ErrReadOnly,
			category: faults.Unavailable,
		},
		{
			reply:    "MASTERDOWN Link with MASTER is down and replica-serve-stale-data is set to 'no'.",
			code:     "MASTERDOWN",
			sentinel: redisfaults.ErrMasterDown,
			category: faults.Unavailable,
		},
		{
			reply:    "NOREPLICAS Not enough good replicas to write.",
			code:     "NOREPLICAS",
			sentinel: redisfaults.ErrNoReplicas,
			category: faults.Unavailable,
		},
		{
			reply:    "TRYAGAIN Multiple keys request during rehashing of slot",
			code:     "TRYAGAIN",
			sentinel: redisfaults.ErrTryAgain,
			category: faults.Unavailable,
		},
		{
			reply:    "CLUSTERDOWN The cluster is down",
			code:     "CLUSTERDOWN",
			sentinel: redisfaults.ErrClusterDown,
			category: faults.Unavailable,
		},
		{
			reply:    "NOAUTH Authentication required.",
			code:     "NOAUTH",
			sentinel: faults.ErrAccessDenied,
			category: faults.Denied,
		},
		{
			reply:    "WRONGPASS invalid username-password pair or user is disabled.",
			code:     "WRONGPASS",
			sentinel: faults.ErrAccessDenied,
			category: faults.Denied,
		},
		{
			reply:    "NOPERM User alice has no permissions to run the 'flushall' command",
			code:     "NOPERM",
			sentinel: faults.ErrAccessDenied,
			category: faults.Denied,
		},
	}

	for _, tt := range tests {
		t.Run(tt.reply, func(t *testing.T) {
			t.Parallel()

			err := redisfaults.From(fmt.Errorf("getting session: %w", replyError(tt.reply)))

			fault, isFault := asFault(err)

			require.True(t, isFault)
			assert.Equal(t, tt.code, fault.FaultCode())
			assert.Equal(t, tt.category, fault.Category())
			assert.Equal(t, tt.code, redisfaults.Code(err))

			for _, sentinel := range sentinels {
				assert.Equal(t, errors.Is(sentinel, tt.sentinel), errors.Is(err, sentinel), "errors.Is(%q)", sentinel)
			}
		})
	}
}

// Redis quotes the refusal when it refuses EXEC itself, as when memory runs out after the commands were queued.
func TestFromDiscardedTransactionQuotingItsCause(t *testing.T) {
	t.Parallel()

	for cause, want := range map[string]faults.Category{
		"OOM command not allowed when used memory > 'maxmemory'.": faults.Capacity,
		"READONLY You can't write against a read only replica.":   faults.Unavailable,
		"NOREPLICAS Not enough good replicas to write.":           faults.Unavailable,
		"NOPERM User alice has no permissions to run 'set'":       faults.Denied,
		"ERR unknown command 'FOO'":                               faults.Unknown,
		"MISCONF Redis is configured to save RDB snapshots":       faults.Unknown,
	} {
		t.Run(cause, func(t *testing.T) {
			t.Parallel()

			err := redisfaults.From(replyError("EXECABORT Transaction discarded because of: " + cause))

			fault, isFault := asFault(err)

			require.True(t, isFault)
			require.EqualError(t, err, "exec abort (EXECABORT)")
			assert.Equal(t, want, fault.Category())

			for _, sentinel := range sentinels {
				assert.Equal(
					t,
					errors.Is(sentinel, redisfaults.ErrExecAbort),
					errors.Is(err, sentinel),
					"errors.Is(%q)",
					sentinel,
				)
			}
		})
	}
}

func TestFromGoRedisErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		err      error
		code     string
		sentinel error
		category faults.Category
	}{
		{name: "nil reply", err: redis.Nil, code: "NIL", sentinel: redisfaults.ErrNil, category: faults.Missing},
		{
			name:     "transaction failed",
			err:      redis.TxFailedErr,
			code:     "TXFAILED",
			sentinel: redisfaults.ErrTxFailed,
			category: faults.Contention,
		},
		{
			name:     "go-redis's no script",
			err:      redis.ErrNoScript,
			code:     "NOSCRIPT",
			sentinel: redisfaults.ErrNoScript,
			category: faults.Missing,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := redisfaults.From(fmt.Errorf("getting session: %w", tt.err))

			fault, isFault := asFault(err)

			require.True(t, isFault)
			require.ErrorIs(t, err, tt.sentinel)
			require.ErrorIs(t, err, tt.err)
			assert.Equal(t, tt.code, fault.FaultCode())
			assert.Equal(t, tt.category, fault.Category())
		})
	}
}

func TestFromSpecScenarios(t *testing.T) {
	t.Parallel()

	t.Run("a replica that's loading", func(t *testing.T) {
		t.Parallel()

		err := redisfaults.From(replyError("LOADING Redis is loading the dataset in memory"))

		category, _ := faults.CategoryOf(err)

		require.ErrorIs(t, err, redisfaults.ErrLoading)
		assert.True(t, category.Transient())
	})

	t.Run("a cache miss", func(t *testing.T) {
		t.Parallel()

		err := redisfaults.From(redis.Nil)

		require.ErrorIs(t, err, redisfaults.ErrNil)
		require.ErrorIs(t, err, redis.Nil)
	})

	t.Run("a watched key changed", func(t *testing.T) {
		t.Parallel()

		err := redisfaults.From(redis.TxFailedErr)

		category, _ := faults.CategoryOf(err)

		require.ErrorIs(t, err, redisfaults.ErrTxFailed)
		assert.True(t, category.Transient())
	})

	t.Run("a reply quoting a key", func(t *testing.T) {
		t.Parallel()

		err := redisfaults.From(replyError("NOGROUP No such key 'session:42' or consumer group 'billing'"))

		require.EqualError(t, err, "no group (NOGROUP)")
		assert.NotContains(t, err.Error(), "session:42")
	})
}

func TestFromPassesThrough(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
	}{
		{name: "a longer code sharing a prefix", err: replyError("BUSYKEY Target key name already exists.")},
		{name: "a generic error", err: replyError("ERR unknown command 'FOO'")},
		{name: "a reply starting with data", err: replyError("session:42 not found")},
		{name: "an unmapped code", err: replyError("NOTBUSY No scripts in execution right now.")},
		{name: "a moved key", err: replyError("MOVED 3999 127.0.0.1:6381")},
		{
			name: "another service's error mentioning authentication",
			err:  errors.New("calling billing: unauthenticated"),
		},
		{name: "another service's error mentioning max clients", err: errors.New("ERR max number of clients reached")},
		{name: "a context error", err: fmt.Errorf("getting session: %w", context.Canceled)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.err, redisfaults.From(tt.err))
		})
	}
}

func TestFromNil(t *testing.T) {
	t.Parallel()

	assert.NoError(t, redisfaults.From(nil))
}

func TestFromTwice(t *testing.T) {
	t.Parallel()

	fault := redisfaults.From(redis.Nil)
	wrapped := fmt.Errorf("getting session: %w", fault)

	assert.Same(t, fault, redisfaults.From(fault))
	assert.Same(t, wrapped, redisfaults.From(wrapped))
}

func TestCode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want string
	}{
		{name: "mapped", err: replyError("WRONGTYPE Operation against a key"), want: "WRONGTYPE"},
		{
			name: "unmapped",
			err:  fmt.Errorf("calling: %w", replyError("NOTBUSY No scripts in execution")),
			want: "NOTBUSY",
		},
		{name: "generic", err: replyError("ERR unknown command 'FOO'"), want: "ERR"},
		{name: "a code alone", err: replyError("NOAUTH"), want: "NOAUTH"},
		{name: "a fault", err: redisfaults.From(replyError("LOADING Redis is loading")), want: "LOADING"},
		{name: "nil reply", err: redis.Nil, want: ""},
		{name: "transaction failed", err: redis.TxFailedErr, want: ""},
		{name: "a reply starting with data", err: replyError("session:42 not found"), want: ""},
		{name: "a lower-case first word", err: replyError("unauthenticated"), want: ""},
		{name: "no Redis error", err: errors.New("WRONGTYPE not a reply"), want: ""},
		{name: "nil", err: nil, want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, redisfaults.Code(tt.err))
		})
	}
}
