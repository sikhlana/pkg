package httpclienttest

import (
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/stretchr/testify/assert"

	"go.saifmahmud.name/pkg/http/httpnegotiation"
)

// Answer is how a [Fake] answers the requests matching a pattern. Only this package's constructors make one: [Status],
// [Body], [Value], [FailedConnection], [Delay], [Sequence] and [Func].
type Answer interface {
	// respond answers orig, matched being the copy the pattern matched, with its path wildcards and a fresh body.
	respond(f *Fake, matched, orig *http.Request) (*http.Response, error)
}

// Response is an [Answer] with a status, headers and, for [Body] and [Value], a body. A HEAD request gets its status and
// headers without the body, as a server answers one.
type Response struct {
	code        int
	header      http.Header
	contentType string
	body        []byte
	value       any
	raw         bool
	encode      bool
}

// Status answers with code and an empty body.
func Status(code int) Response {
	return Response{code: code}
}

// Body answers with code, and b unchanged under contentType, whatever the fake's codecs. An empty contentType sends
// no Content-Type.
func Body(code int, contentType string, b []byte) Response {
	return Response{code: code, contentType: contentType, body: b, raw: true}
}

// Value answers with code and v encoded as a server's [httpnegotiation.Respond] would encode it: by the fake's codec
// best matching the request's Accept header among those able to encode v, or the first such codec without one, under
// that codec's media type. A request whose Accept header matches no such codec fails the test, naming the header and
// the types on offer, and the client gets an error matching [httpnegotiation.ErrNotAcceptable] and no response. Any
// other failure to encode, a fake without codecs included, fails the test the same way with the encoder's error.
func Value(code int, v any) Response {
	return Response{code: code, value: v, encode: true}
}

// WithHeader returns a copy of the response with value added to the header name, for a Retry-After or the like.
//
// Without a Content-Length of its own, a response carries its body's length. One set here is sent as it is to a HEAD
// request, whose response reports it as its length, and on a 304, so a test can give a size without the body. On any
// other response a Content-Length that isn't the body's length fails the test, naming the method, URL and pattern, and
// the client gets an error matching [ErrNotFaked].
func (a Response) WithHeader(name, value string) Response {
	a.header = a.header.Clone()

	if a.header == nil {
		a.header = http.Header{}
	}

	a.header.Add(name, value)

	return a
}

// respond writes the response into a recorder and returns the recorder's result as the transport's response to orig.
func (a Response) respond(f *Fake, matched, orig *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()

	maps.Copy(rec.Header(), a.header.Clone())

	switch {
	case a.encode:
		n := f.codecs()
		x := exchange{request: matched.WithContext(httpnegotiation.NewContext(matched.Context(), n)), response: rec}

		if err := httpnegotiation.Respond(x, a.code, a.value); err != nil {
			return nil, f.encodingFailed(orig, a.value, err)
		}
	case a.raw:
		if a.contentType != "" {
			rec.Header().Set("Content-Type", a.contentType)
		}

		rec.WriteHeader(a.code)
		_, _ = rec.Write(a.body)
	default:
		rec.WriteHeader(a.code)
	}

	resp := rec.Result()
	resp.Request = orig

	size := rec.Body.Len()

	switch length := resp.Header.Get("Content-Length"); {
	case length == "":
		resp.ContentLength = int64(size)
		resp.Header.Set("Content-Length", strconv.Itoa(size))
	case orig.Method == http.MethodHead:
		// The length of the body a GET would get, which Result has read from the header.
	case a.code == http.StatusNotModified:
		// The length of the body the client already has. net/http's client leaves it in the header alone.
		resp.ContentLength = 0
	case resp.ContentLength != int64(size):
		return nil, f.noAnswer(matched, orig, fmt.Sprintf("the answer's Content-Length %q isn't its body's length, %d",
			length, size))
	}

	if orig.Method == http.MethodHead {
		resp.Body = http.NoBody
	}

	return resp, nil
}

// encodingFailed fails the test for a Value answer to r that couldn't be encoded, and returns err for the client.
func (f *Fake) encodingFailed(r *http.Request, v any, err error) error {
	if e, ok := errors.AsType[*httpnegotiation.Error](err); ok && errors.Is(err, httpnegotiation.ErrNotAcceptable) {
		assert.Failf(f.t, "not acceptable", "httpclienttest: %s %s: Accept %q matches none of %q for a %T answer",
			r.Method, r.URL, e.MediaType, e.Types, v)

		return err
	}

	assert.Failf(f.t, "encoding failed", "httpclienttest: %s %s: encoding a %T answer: %v", r.Method, r.URL, v, err)

	return fmt.Errorf("encoding a %T answer: %w", v, err)
}

// exchange is the [httpnegotiation.Exchange] a Value answer responds through.
type exchange struct {
	request  *http.Request
	response http.ResponseWriter
}

// Request returns the request being answered.
func (x exchange) Request() *http.Request {
	return x.request
}

// Response returns the recorder the answer is written to.
func (x exchange) Response() http.ResponseWriter {
	return x.response
}

// FailedConnection fails the request as a refused connection does: with a [*net.OpError] for a TCP dial wrapping
// [syscall.ECONNREFUSED], so checks for network errors, and retry policies retrying refused connections, treat it as
// real.
func FailedConnection() Answer {
	return failedConnection{}
}

// failedConnection is the Answer FailedConnection returns.
type failedConnection struct{}

// respond returns the refused dial.
func (failedConnection) respond(*Fake, *http.Request, *http.Request) (*http.Response, error) {
	return nil, &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
}

// Delay answers with a after d, or fails the request with its context's error as soon as the context ends, so a
// client's timeout and a caller's deadline apply as they would to a slow upstream. A nil a fails the test once the
// delay is over, as [Func] does for a nil pick.
func Delay(d time.Duration, a Answer) Answer {
	return delay{d: d, answer: a}
}

// delay is the Answer Delay returns.
type delay struct {
	d      time.Duration
	answer Answer
}

// respond waits out the delay, or the request's context, whichever ends first.
func (a delay) respond(f *Fake, matched, orig *http.Request) (*http.Response, error) {
	timer := time.NewTimer(a.d)
	defer timer.Stop()

	select {
	case <-timer.C:
		if a.answer == nil {
			return nil, f.noAnswer(matched, orig, "the Delay's answer is nil")
		}

		return a.answer.respond(f, matched, orig)
	case <-orig.Context().Done():
		return nil, orig.Context().Err()
	}
}

// Sequence answers the requests matching its pattern with answers in turn, one each. A request after the last answer
// is used is a stray, recorded under the sequence's pattern, and its client gets an error matching both [ErrNotFaked]
// and [ErrSequenceExhausted]. A nil answer fails the test when its turn comes, as [Func] does for a nil pick.
func Sequence(answers ...Answer) Answer {
	return &sequence{answers: answers}
}

// sequence is the Answer Sequence returns.
type sequence struct {
	mu      sync.Mutex
	answers []Answer
	next    int
}

// respond answers with the next answer, or ErrSequenceExhausted when none is left.
func (a *sequence) respond(f *Fake, matched, orig *http.Request) (*http.Response, error) {
	a.mu.Lock()

	if a.next == len(a.answers) {
		a.mu.Unlock()

		return nil, ErrSequenceExhausted
	}

	i := a.next
	next := a.answers[i]
	a.next++
	a.mu.Unlock()

	if next == nil {
		return nil, f.noAnswer(matched, orig, fmt.Sprintf("the Sequence's answer %d is nil", i+1))
	}

	return next.respond(f, matched, orig)
}

// Func answers with the Answer pick chooses from the request. pick gets the request as the pattern matched it, so
// [net/http.Request.PathValue] reads its wildcards, and its Body holds the whole request body. A nil pick, or a pick
// returning nil, fails the test, naming the method, URL and pattern, and the client gets an error matching
// [ErrNotFaked].
func Func(pick func(r *http.Request) Answer) Answer {
	return funcAnswer(pick)
}

// funcAnswer is the Answer Func returns.
type funcAnswer func(r *http.Request) Answer

// respond answers with the Answer the function picks.
func (pick funcAnswer) respond(f *Fake, matched, orig *http.Request) (*http.Response, error) {
	if pick == nil {
		return nil, f.noAnswer(matched, orig, "the Func has no pick function")
	}

	a := pick(matched)

	if a == nil {
		return nil, f.noAnswer(matched, orig, "the Func's pick returned no answer")
	}

	return a.respond(f, matched, orig)
}
