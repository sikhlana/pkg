# llmclienttest Specification

## Purpose

Gives llmclient consumers provider-shaped answers for testing/httpclienttest's fake, so their tests script OpenAI and Anthropic responses and errors and assert what the client sent.

## Requirements

### Requirement: Provider-shaped answers

The module SHALL offer, for an httpclienttest fake, answers shaped as OpenAI Chat Completions, OpenAI embeddings and Anthropic Messages responses, registered under path patterns it exports:
- text answers, tool calls, and streams ending with usage;
- refusals;
- embeddings;
- error statuses carrying the provider's error body with a given code or type;
- an Anthropic stream that ends with an error event.

#### Scenario: Text answer
- **WHEN** a test registers an OpenAI text answer `ok` under the chat pattern and sends a Chat Completions request through the fake
- **THEN** it receives a provider-shaped response carrying `ok` and the scripted usage

#### Scenario: Error body
- **WHEN** a test registers an Anthropic error answer with status 529 and type `overloaded_error`
- **THEN** the request receives status 529 with Anthropic's error body naming that type

### Requirement: Error answers don't trigger SDK retries

Every error answer SHALL tell the provider SDKs not to retry it, so a one-shot script isn't consumed by the SDK's own retries.

#### Scenario: One-shot 429
- **WHEN** a test scripts one 429 error answer
- **THEN** the response carries `x-should-retry: false`
