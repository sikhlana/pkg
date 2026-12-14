// Package llmclient gives an fx app named clients for one model on one host, over providers registered by name: the
// openai and anthropic subpackages, or the app's own. Every client completes, streams and asks for structured answers
// validated against their schema, records every call's usage through OpenTelemetry and an optional [Recorder], paces
// its calls, sends its HTTP through an http/httpclient client of the same name, and re-reads a file-backed API key as
// it rotates. An [Embedder] does the same for embeddings.
package llmclient
