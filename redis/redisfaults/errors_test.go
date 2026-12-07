package redisfaults_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.saifmahmud.name/pkg/faults"
	"go.saifmahmud.name/pkg/redis/redisfaults"
)

var (
	_ faults.Categorizer = (*redisfaults.Error)(nil)
	_ faults.FaultCoder  = (*redisfaults.Error)(nil)
)

func TestErrorMessage(t *testing.T) {
	t.Parallel()

	fault := redisfaults.From(replyError("BUSYGROUP Consumer Group name already exists for key session:42"))

	require.EqualError(t, fault, "busy group (BUSYGROUP)")
	assert.NotContains(t, fault.Error(), "session:42")
}

func TestErrorUnwrap(t *testing.T) {
	t.Parallel()

	reply := replyError("WRONGTYPE Operation against a key holding the wrong kind of value")

	fault, isFault := asFault(redisfaults.From(reply))

	require.True(t, isFault)
	assert.Equal(t, reply, fault.Unwrap())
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

	reply := replyError("WRONGTYPE Operation against a key holding the wrong kind of value")
	fault := redisfaults.From(reply)

	for name, err := range map[string]error{"fault": fault, "driver error": reply} {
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
