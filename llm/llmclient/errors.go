package llmclient

import "errors"

var (
	// ErrUnknownProvider fails startup for a client whose config names a provider nobody registered. The error names
	// the client and the provider.
	ErrUnknownProvider = errors.New("unknown provider")

	// ErrDuplicateProvider fails startup for a provider name registered twice, whether or not a client uses it. The
	// error names the provider.
	ErrDuplicateProvider = errors.New("provider registered twice")

	// ErrInvalidName fails startup for a client, embedder or provider given an empty name, or one with a character
	// other than a letter, a digit, "-", "_" or ".". The error carries the name.
	ErrInvalidName = errors.New("invalid name")

	// ErrUnsupportedSetting reports a setting the client or its provider can't honour: at startup for a config value,
	// such as an option another provider takes or a nonzero http.timeout, and on a call for a request field the model's
	// capabilities lack, or a structured request carrying tools. The error names the setting and, where it's the
	// provider's, the provider.
	ErrUnsupportedSetting = errors.New("unsupported setting")

	// ErrContentFiltered is returned by [Client.Complete] and [Client.Stream] when the provider declined to answer: a
	// content-filter stop or a refusal. The response or stream result still carries the usage, since the call was
	// billed.
	ErrContentFiltered = errors.New("answer stopped by the provider's content filter")

	// ErrEmptyFinalMessage is returned by [Client.Complete] and [Client.Stream], before anything is sent, when the
	// request has no messages, or its last message has no text and no images.
	ErrEmptyFinalMessage = errors.New("final message is empty")

	// ErrNoChoices is returned by [Client.Complete] when the provider answered with no choice. The response still
	// carries the usage.
	ErrNoChoices = errors.New("completion returned no choices")

	// ErrStreamOnly is returned by [Client.Complete] on a client built stream-only.
	ErrStreamOnly = errors.New("client is stream-only")

	// ErrInvalidAnswer is returned by [Structured] when the retried answer still violates its schema or doesn't decode.
	// It wraps the *llmschema.ValidationError or the decode error, so errors.AsType reaches the violations.
	ErrInvalidAnswer = errors.New("answer doesn't match its schema")

	// ErrTruncated is returned by [Structured], without a retry, when the answer stopped at the output cap.
	ErrTruncated = errors.New("answer cut off at the output cap")

	// ErrEmptyAPIKey fails [New] and [NewEmbedder] for a file-backed API key that's empty when the client is built,
	// such as a secret not yet written, and rejects one that rotates to an empty file, such as one read mid-write: the
	// last good key stays in use and the rejection is logged through the client's logger.
	ErrEmptyAPIKey = errors.New("empty api key")

	// ErrEmbeddingMismatch is returned by [Embedder.Embed] when the model's answer doesn't hold exactly one vector per
	// input, whatever the provider. The usage is still returned, since the call was billed.
	ErrEmbeddingMismatch = errors.New("embeddings don't match the inputs")
)
