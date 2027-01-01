package httpnegotiation

import (
	"errors"
	"net/http"
	"strconv"

	"go.saifmahmud.name/pkg/codec"
)

// statusError is a sentinel carrying the HTTP status a client should get for it.
type statusError struct {
	msg  string
	code int
}

// Error returns the sentinel's message.
func (e *statusError) Error() string {
	return e.msg
}

// StatusCode returns the HTTP status the error renders with.
func (e *statusError) StatusCode() int {
	return e.code
}

var (
	// ErrMalformedBody is a request body its codec couldn't decode. It carries StatusCode 400.
	ErrMalformedBody error = &statusError{msg: "malformed body", code: http.StatusBadRequest}

	// ErrUnsupportedMediaType is a request body no codec claiming its media type can decode into the target it's
	// bound into. It carries StatusCode 415.
	ErrUnsupportedMediaType error = &statusError{msg: "unsupported media type", code: http.StatusUnsupportedMediaType}

	// ErrNotAcceptable is a request whose Accept header matches no codec able to encode the response, or can't be
	// parsed. It carries StatusCode 406.
	ErrNotAcceptable error = &statusError{msg: "not acceptable", code: http.StatusNotAcceptable}

	// ErrNoCodec is responding through a Negotiator with no codec that writes, or without a Negotiator at all. It
	// carries no status, so it renders as a 500: it's the server's fault, not the client's.
	ErrNoCodec = errors.New("no codec")

	// ErrDuplicateMediaType is codec.ErrDuplicateMediaType, the same value, so errors.Is matches either name: two
	// codecs of equal order claiming overlapping media types. It carries the media type and both codecs.
	ErrDuplicateMediaType = codec.ErrDuplicateMediaType

	// ErrInvalidMediaType is codec.ErrInvalidMediaType, the same value, so errors.Is matches either name: a codec
	// claiming a media type no body could match, one that doesn't parse as type/subtype, carries parameters, or has *
	// as its type. It carries the claim and the codec.
	ErrInvalidMediaType = codec.ErrInvalidMediaType

	// ErrTrailingData is codec.ErrTrailingData, the same value, so errors.Is matches either name: a JSON body with
	// more than whitespace after its value. Binding reports it as the Cause of an *Error matching ErrMalformedBody.
	ErrTrailingData = codec.ErrTrailingData
)

// Error is a negotiation failure the client caused. It renders through http/httpproblem as a problem with the
// status of Err and a code clients switch on: malformed_body for a 400, unsupported_media_type for a 415, with a
// supported member, and not_acceptable for a 406, with an available member. The decoder's message never reaches the
// problem. errors.Is matches both Err and Cause.
type Error struct {
	// Err is the sentinel: ErrMalformedBody, ErrUnsupportedMediaType or ErrNotAcceptable.
	Err error

	// MediaType is the request body's media type for a 400 or a 415, and the request's Accept header for a 406, its
	// lines joined when it came as several.
	MediaType string

	// Types lists the media types a codec would decode into the target for a 415, and those the value could be
	// encoded in for a 406. Empty for a 400.
	Types []string

	// Cause is the decoder's error for a 400, or the Accept header's parse error for a 406. Nil otherwise.
	Cause error
}

// Error returns the sentinel's message, the media type and the cause, for logs and spans; a client never sees it.
func (e *Error) Error() string {
	msg := e.Err.Error()

	if e.MediaType != "" {
		msg += ": " + strconv.Quote(e.MediaType)
	}

	if e.Cause != nil {
		msg += ": " + e.Cause.Error()
	}

	return msg
}

// StatusCode returns the status of Err.
func (e *Error) StatusCode() int {
	if s, ok := errors.AsType[*statusError](e.Err); ok {
		return s.code
	}

	return 0
}

// Code returns malformed_body, unsupported_media_type or not_acceptable, by Err.
func (e *Error) Code() string {
	switch {
	case errors.Is(e.Err, ErrMalformedBody):
		return "malformed_body"
	case errors.Is(e.Err, ErrUnsupportedMediaType):
		return "unsupported_media_type"
	case errors.Is(e.Err, ErrNotAcceptable):
		return "not_acceptable"
	default:
		return ""
	}
}

// Extensions returns the problem's supported member for a 415, or its available member for a 406, holding Types.
func (e *Error) Extensions() map[string]any {
	types := e.Types

	if types == nil {
		types = []string{}
	}

	switch {
	case errors.Is(e.Err, ErrUnsupportedMediaType):
		return map[string]any{"supported": types}
	case errors.Is(e.Err, ErrNotAcceptable):
		return map[string]any{"available": types}
	default:
		return nil
	}
}

// Unwrap returns Err and, when set, Cause.
func (e *Error) Unwrap() []error {
	if e.Cause == nil {
		return []error{e.Err}
	}

	return []error{e.Err, e.Cause}
}
