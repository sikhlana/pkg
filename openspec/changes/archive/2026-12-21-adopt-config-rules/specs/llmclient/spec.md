# Spec Delta

## RENAMED Requirements

- FROM: `### Requirement: Clients are named and built from operator config`
- TO: `### Requirement: Clients are named and built from their spec`

- FROM: `### Requirement: Settings come only from config`
- TO: `### Requirement: Settings never come from the environment`

## MODIFIED Requirements

### Requirement: Clients are named and built from their spec

An app SHALL declare a client by name with a constructor returning its spec: its operator config and developer settings. The config's `provider` SHALL pick a registered provider, and `model` SHALL name the model every call sends. A missing model, an invalid client name, or an unregistered provider SHALL fail startup with an error matching an exported sentinel and naming the client. A client name declared twice SHALL fail startup naming the client. Building a client SHALL make no network call.

#### Scenario: Provider chosen by config
- **WHEN** a client's config names `anthropic` and the anthropic provider is registered
- **THEN** the client sends its calls through the anthropic provider with the configured model

#### Scenario: Unregistered provider
- **WHEN** a client's config names `gemini` and only `openai` and `anthropic` are registered
- **THEN** startup fails with the undeclared sentinel, naming the client, `gemini` and the registered providers

#### Scenario: Developer keys in a config file
- **WHEN** an app loads a client config file that sets `max_output_tokens`
- **THEN** loading fails with configloader's unknown-keys error, naming `max_output_tokens`

#### Scenario: A client named after its provider
- **WHEN** client `anthropic`'s config names the provider `anthropic`, which is registered
- **THEN** startup succeeds, and the client sends its calls through the anthropic provider

### Requirement: HTTP goes through httpclient

Each client's HTTP SHALL go through an http/httpclient client of the same name, built from the HTTP config and HTTP settings in the client's spec, so httpclient's TLS, middleware and instrumentation apply. An overall HTTP timeout set in the client's HTTP settings SHALL be refused at startup with the unsupported-setting sentinel, since the client's own timeout bounds calls.

#### Scenario: Middleware applies
- **WHEN** an app registers httpclient middleware for the client's name
- **THEN** every request the provider sends passes through that middleware

#### Scenario: An HTTP timeout
- **WHEN** a client's HTTP settings set an overall timeout of 30s
- **THEN** startup fails with the unsupported-setting sentinel, naming the client and `Settings.HTTP.Timeout`

### Requirement: Embeddings

An app SHALL be able to declare a named embedding client for any provider whose model can embed, built from a spec as a client is, with the same HTTP, key handling, usage recording, pacing and provider choice. A provider whose model can't embed (`anthropic`, or a custom provider without the capability) SHALL fail startup with the unsupported-setting sentinel.

#### Scenario: Embedding
- **WHEN** an app embeds two texts through an openai embedding client
- **THEN** it receives one vector per text and the usage is recorded

#### Scenario: Provider without embeddings
- **WHEN** an embedding client's config names `anthropic`
- **THEN** startup fails with the unsupported-setting sentinel

## ADDED Requirements

### Requirement: An unset provider resolves to the only one registered

A client or embedder whose config sets no `provider` SHALL go through the only registered provider. With several registered, an unset `provider` SHALL fail startup, and with none registered a client or embedder SHALL fail startup whatever its `provider` says, each with an error matching an exported sentinel and naming the client.

#### Scenario: One provider registered
- **WHEN** only the anthropic provider is registered and a client's config sets no `provider`
- **THEN** the client sends its calls through the anthropic provider

#### Scenario: Several providers registered
- **WHEN** the openai and anthropic providers are registered and a client's config sets no `provider`
- **THEN** startup fails with the choice-required sentinel, naming the client, `openai` and `anthropic`

#### Scenario: No provider registered
- **WHEN** no provider is registered and a client's config names `openai`
- **THEN** startup fails with the nothing-declared sentinel, naming the client

### Requirement: Names are checked at startup

A client, embedder or provider name that is empty or holds a character other than a lowercase letter, a digit, `-` or `_` SHALL fail startup with an error matching an exported sentinel that carries the name.

#### Scenario: A capital in a client's name
- **WHEN** a client is declared as `Chat`
- **THEN** startup fails with the invalid-name sentinel

#### Scenario: A dot in a provider's name
- **WHEN** a provider is registered as `local.v2`
- **THEN** startup fails with the invalid-name sentinel

### Requirement: A constructor that returns no spec fails startup

A client's or embedder's constructor that doesn't return the module's spec, such as one returning a bare config, SHALL fail startup in every command, without building any client, with an error matching an exported sentinel that names the client.

#### Scenario: A constructor returning a config
- **WHEN** client `chat` is declared with a constructor returning a config rather than a spec, and a command doesn't inject `chat`
- **THEN** that command's startup fails with an error matching the invalid-build sentinel, naming `chat`
