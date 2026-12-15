package llmclient

import (
	"cmp"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"go.saifmahmud.name/pkg/faults"
)

// The fault codes of failures the client or its provider names itself, rather than by an HTTP status.
const (
	codeContentFilter  = "CONTENT_FILTER"
	codeInvalidAnswer  = "INVALID_ANSWER"
	codeTruncated      = "TRUNCATED"
	codeInvalidRequest = "INVALID_REQUEST"

	// codeContentFilterProvider is the provider error code of a prompt the content filter refused, as OpenAI sends it.
	codeContentFilterProvider = "content_filter"

	// codeRateLimitExceeded is OpenAI's error code for a rate limit, which it sends with a 429 or mid-stream.
	codeRateLimitExceeded = "rate_limit_exceeded"

	// codeStreamError is a provider error with neither an error status nor a type, such as a mid-stream one.
	codeStreamError = "STREAM_ERROR"
)

// statusOverloaded is Anthropic's overloaded status, which net/http doesn't name.
const statusOverloaded = 529

// exhaustedCredit reports whether a provider error's type or code means exhausted credit or a reached spend limit,
// whatever status it comes with: OpenAI's insufficient_quota type and code and its billing and spend-limit codes,
// sent with a 429, Anthropic's billing_error type, documented with a 402, and Anthropic's codes for a spend cap (429)
// or a linked organisation's billing (402).
func exhaustedCredit(name string) bool {
	switch name {
	case "insufficient_quota",
		"credit_balance_exhausted",
		"organization_spend_limit_exceeded",
		"project_spend_limit_exceeded",
		"api_key_spend_limit_exceeded",
		"organization_usage_limit_exceeded",
		"billing_error",
		"enforced_spend_limit_reached",
		"contract_spend_limit_reached",
		"linked_organization_spend_limit_reached",
		"linked_organization_billing_unavailable":
		return true
	default:
		return false
	}
}

// fault is a per-call failure given its sentinel, fault code and category. It keeps the error it classified, so
// errors.Is matches the sentinel and errors.AsType still reaches the cause, an SDK error included.
type fault struct {
	sentinel error
	code     string
	category faults.Category
	err      error
}

// Error is the classified error's message with the fault code appended, unless the message already ends with it, as
// a mid-stream error's does with its type.
func (f *fault) Error() string {
	msg := f.err.Error()

	if strings.HasSuffix(msg, " "+f.code) {
		return msg
	}

	return msg + " (" + f.code + ")"
}

// Unwrap returns the sentinel and the classified error.
func (f *fault) Unwrap() []error {
	return []error{f.sentinel, f.err}
}

// Category returns the failure's fault category.
func (f *fault) Category() faults.Category {
	return f.category
}

// FaultCode returns the failure's fault code: a fixed name for one the client or its provider named, or the HTTP
// status the provider answered with.
func (f *fault) FaultCode() string {
	return f.code
}

// sentinelFault is a sentinel that carries its own category wherever it sits in a chain, with its fault code.
type sentinelFault struct {
	sentinel error
	code     string
}

// sentinelFaults returns the sentinels that carry their own category, in the order classify checks them.
func sentinelFaults() []sentinelFault {
	return []sentinelFault{
		{ErrContentFiltered, codeContentFilter},
		{ErrInvalidAnswer, codeInvalidAnswer},
		{ErrTruncated, codeTruncated},
		{ErrEmptyFinalMessage, codeInvalidRequest},
		{ErrUnsupportedSetting, codeInvalidRequest},
		{ErrStreamOnly, codeInvalidRequest},
	}
}

// classify returns err as a fault when it's a per-call failure with a category: a sentinel in its chain first, then
// a [*ProviderError] by a code it knows, then by its status, or by its type for one with no error status. Anything
// else, and an error already classified, is returned as it is. It runs on call paths only, so a startup error is
// never classified.
func classify(err error) error {
	if err == nil {
		return nil
	}

	if _, ok := errors.AsType[*fault](err); ok {
		return err
	}

	for _, s := range sentinelFaults() {
		if errors.Is(err, s.sentinel) {
			return &fault{sentinel: s.sentinel, code: s.code, category: faults.Input, err: err}
		}
	}

	pe, ok := errors.AsType[*ProviderError](err)

	if !ok {
		return err
	}

	// A prompt the content filter refused reads as a refusal, not a rejected request, on every provider.
	if pe.Code == codeContentFilterProvider {
		return &fault{sentinel: ErrContentFiltered, code: codeContentFilter, category: faults.Input, err: err}
	}

	code := cmp.Or(pe.Code, pe.Type, codeStreamError)

	if errorStatus(pe.StatusCode) {
		code = strconv.Itoa(pe.StatusCode)
	}

	var c class

	switch {
	// Exhausted credit fails every call until the account is topped up, whatever status it comes with, mid-stream
	// included. A known code wins over the type, since it names the cause.
	case exhaustedCredit(pe.Code), exhaustedCredit(pe.Type):
		c = class{ErrDenied, faults.Unavailable}
	case pe.Code == codeRateLimitExceeded:
		c = class{ErrRateLimited, faults.Capacity}
	case errorStatus(pe.StatusCode):
		c = byStatus(pe.StatusCode)
	default:
		c = byType(pe.Type)
	}

	return &fault{sentinel: c.sentinel, code: code, category: c.category, err: err}
}

// class is a provider failure's sentinel and category.
type class struct {
	sentinel error
	category faults.Category
}

// byStatus returns the class of a provider's error status.
func byStatus(status int) class {
	switch {
	case status == http.StatusUnauthorized, status == http.StatusPaymentRequired, status == http.StatusForbidden:
		return class{ErrDenied, faults.Unavailable}
	case status == http.StatusNotFound:
		return class{ErrModelNotFound, faults.Unavailable}
	case status == http.StatusRequestTimeout:
		return class{ErrProviderTimeout, faults.Timeout}
	case status == http.StatusConflict:
		return class{ErrProviderUnavailable, faults.Unavailable}
	case status == http.StatusGatewayTimeout:
		return class{ErrProviderTimeout, faults.Timeout}
	case status == http.StatusTooManyRequests:
		return class{ErrRateLimited, faults.Capacity}
	case status == statusOverloaded:
		return class{ErrOverloaded, faults.Capacity}
	case status < http.StatusInternalServerError:
		return class{ErrRejected, faults.Input}
	default:
		return class{ErrProviderUnavailable, faults.Unavailable}
	}
}

// byType returns the class of an error a provider reported with no error status, such as mid-stream: Anthropic's
// types and OpenAI's codes.
func byType(errorType string) class {
	switch errorType {
	case "overloaded_error":
		return class{ErrOverloaded, faults.Capacity}
	case "rate_limit_error":
		return class{ErrRateLimited, faults.Capacity}
	case "timeout_error":
		return class{ErrProviderTimeout, faults.Timeout}
	default:
		return class{ErrProviderUnavailable, faults.Unavailable}
	}
}

// invalidRequest returns err, raised on a call before anything was sent, as an INVALID_REQUEST fault: a sentinel's
// fault when it carries one, such as [ErrUnsupportedSetting], and otherwise one matching [ErrInvalidRequest], such as
// a schema that can't be built, compiled or shaped, which would fail the same way on every retry.
func invalidRequest(err error) error {
	classified := classify(err)

	if _, ok := errors.AsType[*fault](classified); ok {
		return classified
	}

	return &fault{sentinel: ErrInvalidRequest, code: codeInvalidRequest, category: faults.Input, err: err}
}

// callbackError marks an error a stream's onDelta returned, so the client hands it back as the caller returned it,
// unclassified.
type callbackError struct {
	err error
}

func (e *callbackError) Error() string {
	return e.err.Error()
}

func (e *callbackError) Unwrap() error {
	return e.err
}

// markCallback returns onDelta with its errors marked as the caller's.
func markCallback(onDelta func(string) error) func(string) error {
	return func(piece string) error {
		if err := onDelta(piece); err != nil {
			return &callbackError{err: err}
		}

		return nil
	}
}

// classifyStream is classify for a stream's error: one from the caller's onDelta comes back as the caller returned
// it, however the provider wrapped it, and is never classified.
func classifyStream(err error) error {
	if cb, ok := errors.AsType[*callbackError](err); ok {
		return cb.err
	}

	return classify(err)
}
