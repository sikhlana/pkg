// Package redisfaults turns Redis error replies, and go-redis's nil reply and failed transaction, into faults: a
// named sentinel per common failure, the shared faults.Category saying how to retry, and a message that never
// repeats the reply's text, which can quote the command's keys and values. Sentinels for failures other stores
// report too live in faults; those only Redis reports live here.
package redisfaults

import (
	"errors"
	"strings"

	"github.com/redis/go-redis/v9"

	"go.saifmahmud.name/pkg/faults"
)

// From turns err into an *Error when its chain holds redis.Nil, redis.TxFailedErr, or a redis.Error reply whose
// code word, the one Code returns, is mapped exactly: BUSY doesn't match BUSYKEY. The one mapped ERR reply is
// max clients. The *Error unwraps to err, so matches on go-redis's errors still work, and its message replaces err's.
//
// Anything else is returned as it is: nil, any other reply, ERR included, an error whose chain already holds an
// *Error, and an error that holds no Redis reply, whatever its message says.
//
// Call From where the call is made: context wrapped around go-redis's error before From stays in the chain but not
// in the message.
func From(err error) error {
	if err == nil {
		return nil
	}

	if _, isFault := errors.AsType[*Error](err); isFault {
		return err
	}

	// Both are replies to go-redis, so they're matched before the reply's code word, which they don't have.
	switch {
	case errors.Is(err, redis.Nil):
		return &Error{sentinel: ErrNil, code: nilCode, category: faults.Missing, err: err}
	case errors.Is(err, redis.TxFailedErr):
		return &Error{sentinel: ErrTxFailed, code: txFailedCode, category: faults.Contention, err: err}
	}

	reply, isReply := errors.AsType[redis.Error](err)

	if !isReply {
		return err
	}

	code, rest := codeWord(reply)
	m, mapped := classify(code, rest)

	if !mapped {
		return err
	}

	return &Error{sentinel: m.sentinel, code: code, category: m.category, err: err}
}

// Code returns the code word of the Redis error reply in err's chain, such as WRONGTYPE or ERR, mapped or not, or ""
// when the chain holds no reply or its first word isn't shaped like a code: upper-case letters, digits and
// underscores, starting with a letter. A script's or a module's reply can start with data. redis.Nil and
// redis.TxFailedErr aren't server replies, so they give "", though their faults' codes are NIL and TXFAILED.
func Code(err error) string {
	reply, isReply := errors.AsType[redis.Error](err)

	if !isReply {
		return ""
	}

	code, _ := codeWord(reply)

	return code
}

// codeWord splits a reply into its code word and the rest of its text, and returns "" for the code when the first
// word isn't shaped like one.
func codeWord(reply redis.Error) (string, string) {
	word, rest, _ := strings.Cut(reply.Error(), " ")

	if !isCode(word) {
		return "", ""
	}

	return word, rest
}

// isCode reports whether s is shaped like a Redis error code, such as ERR, WRONGTYPE or NOPERM.
func isCode(s string) bool {
	if s == "" || s[0] < 'A' || s[0] > 'Z' {
		return false
	}

	for _, r := range s {
		switch {
		case r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
		default:
			return false
		}
	}

	return true
}

// mapping is what a mapped code turns into: its sentinel and its category.
type mapping struct {
	sentinel error
	category faults.Category
}

// classify returns the mapping of a reply's code word, given the rest of its text for the one ERR reply that's
// mapped and for what an EXECABORT quotes, and false for anything else.
func classify(code, rest string) (mapping, bool) {
	switch code {
	case "WRONGTYPE":
		return mapping{sentinel: ErrWrongType, category: faults.Constraint}, true
	case "BUSYGROUP":
		return mapping{sentinel: ErrBusyGroup, category: faults.Constraint}, true
	case "NOGROUP":
		return mapping{sentinel: ErrNoGroup, category: faults.Missing}, true
	case "NOSCRIPT":
		return mapping{sentinel: ErrNoScript, category: faults.Missing}, true
	case "EXECABORT":
		return mapping{sentinel: ErrExecAbort, category: abortCategory(rest)}, true
	case "CROSSSLOT":
		return mapping{sentinel: ErrCrossSlot, category: faults.Input}, true
	case "OOM":
		return mapping{sentinel: ErrOutOfMemory, category: faults.Capacity}, true
	case "BUSY":
		return mapping{sentinel: ErrBusy, category: faults.Capacity}, true
	case "LOADING":
		return mapping{sentinel: ErrLoading, category: faults.Unavailable}, true
	case "READONLY":
		return mapping{sentinel: faults.ErrReadOnly, category: faults.Unavailable}, true
	case "MASTERDOWN":
		return mapping{sentinel: ErrMasterDown, category: faults.Unavailable}, true
	case "NOREPLICAS":
		return mapping{sentinel: ErrNoReplicas, category: faults.Unavailable}, true
	case "TRYAGAIN":
		return mapping{sentinel: ErrTryAgain, category: faults.Unavailable}, true
	case "CLUSTERDOWN":
		return mapping{sentinel: ErrClusterDown, category: faults.Unavailable}, true
	case "NOAUTH", "WRONGPASS", "NOPERM":
		return mapping{sentinel: faults.ErrAccessDenied, category: faults.Denied}, true
	case "ERR":
		// A cluster node says "max number of clients + cluster connections reached" instead.
		return mapping{sentinel: faults.ErrTooManyConnections, category: faults.Capacity},
			strings.HasPrefix(rest, "max number of clients")
	}

	return mapping{}, false
}

// abortCategory returns the category of a discarded transaction, given the rest of its reply. When Redis refused EXEC
// itself, the reply quotes why, and the category is that refusal's. When it refused a queued command, the reply says
// only "because of previous errors", whether the command was invalid or the server couldn't take it for now, so the
// category is Unknown.
func abortCategory(rest string) faults.Category {
	cause, quoted := strings.CutPrefix(rest, "Transaction discarded because of: ")

	if !quoted {
		return faults.Unknown
	}

	code, causeRest, _ := strings.Cut(cause, " ")
	m, mapped := classify(code, causeRest)

	if !mapped {
		return faults.Unknown
	}

	return m.category
}
