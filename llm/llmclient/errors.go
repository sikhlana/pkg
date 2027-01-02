package llmclient

import (
	"errors"
	"fmt"
	"net/http"

	"go.saifmahmud.name/pkg/fx/fxwiring"
)

var (
	// ErrUndeclared fails startup for a client or an embedder whose config's provider names none registered. The error
	// names the client, the provider and the registered providers. It's fxwiring's sentinel.
	ErrUndeclared = fxwiring.ErrUndeclared

	// ErrChoiceRequired fails startup for a client or an embedder whose config names no provider while several are
	// registered. The error names the client and the registered providers. It's fxwiring's sentinel.
	ErrChoiceRequired = fxwiring.ErrChoiceRequired

	// ErrNothingDeclared fails startup for a client or an embedder when no provider is registered, whatever its config
	// names, and fails [New] and [NewEmbedder] given no [Params.Provider]. The error names the client. It's fxwiring's
	// sentinel.
	ErrNothingDeclared = fxwiring.ErrNothingDeclared

	// ErrInvalidBuild fails startup, in every command, for a [ProvideClient], [ProvideStreamClient] or
	// [ProvideEmbedder] constructor that isn't a func returning a [Spec], optionally followed by an error, such as one
	// returning a bare [Config]. The error names the client and the types. It's fxwiring's sentinel.
	ErrInvalidBuild = fxwiring.ErrInvalidBuild

	// ErrDuplicateProvider fails startup for a provider name registered twice, whether or not a client uses it. The
	// error names the provider.
	ErrDuplicateProvider = errors.New("provider registered twice")

	// ErrInvalidName fails startup for a client, embedder or provider given an empty name, or one with a character
	// other than a lowercase letter, a digit, "-" or "_", and fails [New] and [NewEmbedder] given one. The error
	// carries the name. It's fxwiring's sentinel, so it also matches another module's invalid name.
	ErrInvalidName = fxwiring.ErrInvalidName

	// ErrUnsupportedSetting reports a setting the client or its provider can't honour: at startup for a config value or
	// a setting, such as an option another provider takes or a nonzero Settings.HTTP.Timeout, and on a call for a
	// request field the model's capabilities lack, or a structured request carrying tools. The error names the setting
	// and, where it's the provider's, the provider.
	ErrUnsupportedSetting = errors.New("unsupported setting")

	// ErrContentFiltered is returned by [Client.Complete] and [Client.Stream] when the provider declined to answer: a
	// content-filter stop or a refusal of the answer, whose response or stream result still carries the usage, since
	// the call was billed, or a refusal of the prompt itself, such as OpenAI's 400 with code content_filter, whose usage
	// is zero.
	ErrContentFiltered = errors.New("answer stopped by the provider's content filter")

	// ErrEmptyFinalMessage is returned by [Client.Complete] and [Client.Stream], before anything is sent, when the
	// request has no messages, or its last message has no text and no images.
	ErrEmptyFinalMessage = errors.New("final message is empty")

	// ErrNoChoices is returned by [Client.Complete] when the provider answered with no choice. The response still
	// carries the usage.
	ErrNoChoices = errors.New("completion returned no choices")

	// ErrStreamIncomplete is returned by [Client.Stream] when the stream ended with no error and with neither a [Stop]
	// nor a finish reason, whatever the provider, so the pieces handed over may be only part of the answer. The result
	// still carries the usage and model that arrived. It has no fault category, as a connection dropped part-way through
	// a stream doesn't.
	ErrStreamIncomplete = errors.New("stream ended before the answer finished")

	// ErrStreamOnly is returned by [Client.Complete] on a client built stream-only.
	ErrStreamOnly = errors.New("client is stream-only")

	// ErrInvalidAnswer is returned by [Client.Structured] when the retried answer still violates its schema or doesn't
	// decode. It wraps the *llmschema.ValidationError or the decode error, so errors.AsType reaches the violations.
	ErrInvalidAnswer = errors.New("answer doesn't match its schema")

	// ErrTruncated is returned by [Client.Structured], without a retry, when the answer stopped at the output cap.
	ErrTruncated = errors.New("answer cut off at the output cap")

	// ErrEmptyAPIKey fails [New] and [NewEmbedder] for a file-backed API key that's empty when the client is built,
	// such as a secret not yet written, and rejects one that rotates to an empty file, such as one read mid-write: the
	// last good key stays in use and the rejection is logged through the client's logger.
	ErrEmptyAPIKey = errors.New("empty api key")

	// ErrEmbeddingMismatch is returned by [Embedder.Embed] when the model's answer doesn't hold exactly one vector per
	// input, whatever the provider. The usage is still returned, since the call was billed.
	ErrEmbeddingMismatch = errors.New("embeddings don't match the inputs")

	// ErrRejected is a request the provider refused with a 400, 413, 422 or another 4xx no other sentinel takes, such
	// as a schema it can't take. Its category is Input.
	ErrRejected = errors.New("request rejected by the provider")

	// ErrModelNotFound is a 404 from the provider: a retired or misspelt model, or a base_url with the wrong path. Its
	// category is Unavailable, since every call fails the same way until the config changes.
	ErrModelNotFound = errors.New("model not found")

	// ErrDenied is a 401, 402 or 403 from the provider, such as a revoked key or exhausted credit, or exhausted credit
	// or a reached spend limit reported with any other status, mid-stream included: OpenAI's insufficient_quota,
	// Anthropic's billing_error, or one of Anthropic's spend-limit error codes. Its category is Unavailable, since every
	// call fails the same way until the key or the account changes.
	ErrDenied = errors.New("denied by the provider")

	// ErrRateLimited is a 429 from the provider, or a rate-limit error with no error status, such as mid-stream. Its
	// category is Capacity.
	ErrRateLimited = errors.New("rate limited by the provider")

	// ErrOverloaded is Anthropic's 529, or an overloaded error with no error status, such as mid-stream. Its category
	// is Capacity.
	ErrOverloaded = errors.New("provider overloaded")

	// ErrProviderUnavailable is a 409 or a 5xx no other sentinel takes from the provider, or any other error it reports
	// with no error status, such as mid-stream. Its category is Unavailable.
	ErrProviderUnavailable = errors.New("provider unavailable")

	// ErrInvalidRequest is a call refused before anything was sent for a reason no other sentinel names, such as a
	// schema that can't be built, compiled or shaped, or tool parameters that can't be encoded. The fault matching it
	// wraps the cause, so errors.Is still reaches llmschema's sentinels. Its category is Input and its fault code
	// INVALID_REQUEST.
	ErrInvalidRequest = errors.New("invalid request")

	// ErrProviderTimeout is a 408 or 504 from the provider, or a timeout error with no error status, such as
	// mid-stream. Its category is Timeout.
	ErrProviderTimeout = errors.New("provider timed out")
)

// ProviderError is a failure the provider reported, in a form that doesn't need its SDK to read. The built-in
// providers return one for every API error, mid-stream ones included, and a custom provider returns one for its own,
// so the client gives the failure its sentinel and fault category. Its message names the provider, the status and the
// type, never the provider's body, which can repeat the prompt; the SDK error, reachable with [errors.AsType], has
// it.
type ProviderError struct {
	// Provider is the provider's own name, such as openai.
	Provider string

	// StatusCode is the HTTP status the provider answered with. A mid-stream error carries the stream's own status,
	// such as 200, or 0 when the SDK reports none. Without an error status, the error is classified by Code and Type,
	// and its fault code is Code, or Type without one, or STREAM_ERROR when both are empty.
	StatusCode int

	// Type is the provider's error type when it reports one, such as overloaded_error or rate_limit_error.
	Type string

	// Code is the provider's error code when it reports one, naming one cause of the several a type covers, such as
	// OpenAI's content_filter or Anthropic's enforced_spend_limit_reached. The client reads a code it knows before the
	// type, and treats one it doesn't know as the bare type.
	Code string

	// Err is the provider's own error, such as the SDK's.
	Err error
}

// Error names the provider, the status when it's an error status, and the type and code when there are any. It never
// includes the provider's body, which can repeat the prompt.
func (e *ProviderError) Error() string {
	msg := "provider " + e.Provider + " reported an error"

	if errorStatus(e.StatusCode) {
		msg = fmt.Sprintf("provider %s answered %d", e.Provider, e.StatusCode)
	}

	switch {
	case e.Type != "" && e.Code != "":
		msg += ": " + e.Type + ", code " + e.Code
	case e.Type != "":
		msg += ": " + e.Type
	case e.Code != "":
		msg += ": code " + e.Code
	}

	return msg
}

// Unwrap returns the provider's own error.
func (e *ProviderError) Unwrap() error {
	return e.Err
}

// errorStatus reports whether status is an HTTP error status, 4xx or 5xx.
func errorStatus(status int) bool {
	return status >= http.StatusBadRequest && status < 600
}
