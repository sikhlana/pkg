package httpclienttest

import "errors"

var (
	// ErrNotFaked is the error a client gets for a request the fake couldn't answer: a stray, one no pattern matches
	// and no allowed stray pattern lets through, one matched by a [Sequence] with no answers left, one whose answer
	// turned out nil, such as a [Func] picking none, and one whose answer's Content-Length contradicts its body. The
	// fake has already failed the test by then. The error carries the method and URL.
	ErrNotFaked = errors.New("request not faked")

	// ErrSequenceExhausted is the error, besides [ErrNotFaked], a client gets for a request matched by a [Sequence]
	// with no answers left.
	ErrSequenceExhausted = errors.New("sequence exhausted")
)
