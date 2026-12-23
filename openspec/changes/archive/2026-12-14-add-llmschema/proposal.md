# Proposal

## Why

Calling an LLM for structured output takes the same groundwork every time:
- a JSON schema generated from the Go type or proto message the answer parses into;
- the strict shape both providers need;
- the keywords and formats each provider won't take removed from what's sent;
- the answer checked afterwards against what the model wasn't made to enforce.

Prompts that live in files need one rendering policy too. These are the first tier of the LLM modules being ported from an earlier private codebase (llmschema and llmprompt here, then llmclient with testing/llmschematest, then llmfaults), so the client tier has a schema package to build on.

## What Changes

- New module `llm/llmschema`:
  - **Generates** a JSON schema from a Go type. It's strict when built: every object closed, every property required, and a property marked `omitempty` made nullable. It refuses open objects (maps, `any`) and recursive types.
  - **Proto support:** its subpackage `protobuf` does the same for proto messages through `proto/protoschema`. Field presence decides nullability, and comments become descriptions.
  - **Constrains** a schema at runtime: enum values, descriptions and added properties, by path.
  - **Accepts** a JSON schema fragment published elsewhere, made strict the same way.
  - **Shapes the wire form** for a provider (`openai` or `anthropic`). It removes what that provider won't take, writes each removed limit into the property's description, and keeps property order.
  - **Validates** a model's answer against the full schema, keywords and formats stripped from the wire included. It reports every violation with its JSON Pointer, in text fit to send back to the model as a single retry.
- New module `llm/llmprompt`: parses a package's markdown prompt templates from an `fs.FS` into one set, so a prompt can include another by file name. It renders them with an allowlisted, deterministic function set, and a missing map key is an error.
- Docs: a new `docs/llm.md` on strict-by-construction schemas, wire forms and validation. The stale `GOEXPERIMENT` line in `docs/http.md` is corrected.

## Capabilities

### New Capabilities

- `llmschema`: structured-output schemas generated strict from Go types and proto messages, constrained at runtime, shaped per provider for the wire, and used to validate answers.
- `llmprompt`: markdown prompt templates rendered as one set under a deterministic, missing-key-strict policy.

### Modified Capabilities

None.

## Impact

- **llm/llmschema:** new module at 0.1.0.
  - Exposure: plain functions only, in two packages:
    - `llmschema`, for Go types, fragments, runtime constraints, wire forms and validation;
    - `protobuf`, for proto messages, so callers using only Go types don't compile protobuf.
  - There's no `Module`, no `Config` and no runner.
  - Dependencies:
    - `github.com/invopop/jsonschema`, as protoschema already uses;
    - `github.com/santhosh-tekuri/jsonschema/v6` for validation;
    - `proto/protoschema` and `google.golang.org/protobuf`, both used only by `protobuf`.
- **llm/llmprompt:** new module at 0.1.0.
  - Exposure: plain functions plus a `*Set` built by `Parse`. There's no `Module`, no `Config` and no runner.
  - Dependency: `github.com/Masterminds/sprig/v3`, as the source of the allowlisted functions.
- **proto/protoschema:** unchanged; `protobuf` only calls it.
- **go.work:** gains both modules (`make gowork`).
- **Root README:** a row for each.
- **docs/http.md:** a doc fix only.
- **No existing module's API changes.**
