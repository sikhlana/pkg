package redisfaults_test

import (
	"errors"

	"github.com/redis/go-redis/v9"

	"go.saifmahmud.name/pkg/faults"
	"go.saifmahmud.name/pkg/redis/redisfaults"
)

// replyError is a Redis error reply as go-redis returns one: its message is the server's reply, and its RedisError
// method makes it a redis.Error. go-redis's own reply type is internal.
type replyError string

func (e replyError) Error() string {
	return string(e)
}

func (replyError) RedisError() {}

var _ redis.Error = replyError("")

// asFault returns the *redisfaults.Error in err's chain.
func asFault(err error) (*redisfaults.Error, bool) {
	return errors.AsType[*redisfaults.Error](err)
}

// sentinels is every sentinel a Redis fault can match, shared or this package's own.
var sentinels = []error{
	faults.ErrReadOnly,
	faults.ErrTooManyConnections,
	faults.ErrAccessDenied,
	redisfaults.ErrNil,
	redisfaults.ErrTxFailed,
	redisfaults.ErrWrongType,
	redisfaults.ErrBusyGroup,
	redisfaults.ErrNoGroup,
	redisfaults.ErrNoScript,
	redisfaults.ErrExecAbort,
	redisfaults.ErrCrossSlot,
	redisfaults.ErrOutOfMemory,
	redisfaults.ErrBusy,
	redisfaults.ErrLoading,
	redisfaults.ErrMasterDown,
	redisfaults.ErrNoReplicas,
	redisfaults.ErrTryAgain,
	redisfaults.ErrClusterDown,
}
