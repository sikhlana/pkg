# Tasks

## 1. Fail a stream that ends unfinished (one pull request)

- [ ] 1.1 Declare `ErrStreamIncomplete` in `llm/llmclient/errors.go` per design.md Decision 4, its godoc saying when `Client.Stream` returns it, that the result still carries the usage and model that arrived, and that it has no category. Add the core tests over `fakeModel`:
  - `client_test.go`: a model that hands over pieces, then returns usage and a model name with no error, `Stop` or `FinishReason`, fails with the sentinel, with the pieces delivered and the result intact; one that sets only `FinishReason` succeeds;
  - `faults_test.go`: the error reports no category;
  - `usage_test.go`: the recorder's call carries the sentinel, and the span and duration metric carry `error.type` `stream_incomplete`.

  Verify each compiles and fails because `Stream` returns nil, so no `error.type` is recorded either, except the `FinishReason` case, which already passes.
- [ ] 1.2 Add the provider tests, each through a local host and a real `Client`:
  - `openai/openai_test.go`: a piece and then the end of the body, which needs a respond func that leaves out `sse`'s `[DONE]`; a piece and then `[DONE]`; and a piece with finish reason `stop` whose body ends before the usage, which succeeds with `StopEnd` and `UsageReported` false;
  - `anthropic/anthropic_test.go`: `message_start` with 120 input tokens and a text delta, then the end of the body, with the usage kept on the result.

  Verify the three unfinished cases fail with a nil error and the missing-usage case passes.
- [ ] 1.3 Add the check to `Client.Stream` in `client.go` per Decisions 1 and 2, before the error is classified and recorded, and the `stream_incomplete` case to `errorType` in `usage.go`. Update the godoc of `Client.Stream`, `Model.Stream`, `StreamResult` and `Stop` to state the contract. Verify every test from 1.1 and 1.2 passes, along with the module's existing tests, unedited.
- [ ] 1.4 Update `llm/llmclient/README.md`: an "Upgrading to 0.4.0" note saying which hosts and custom providers now fail, how a caller keeps the text, that the call is still recorded as failed when it does, and that a queue handler returning the error has the whole call retried up to `MaxAttempts`, so one using such a host matches the sentinel instead; the `Client.Stream`, `Model`, `Stop` and `StreamResult` rows; a row for `ErrStreamIncomplete`; `stream_incomplete` in the `error.type` list; the sentinel in the "Left uncategorised" list; and, in the custom provider section, that a stream must report a `Stop` or a `FinishReason`. Leave the overview paragraph alone, since `cmd/pkg` bakes it in. Verify `make check-readmes` and `make check-generated` pass.
- [ ] 1.5 Bump `llm/llmclient/VERSION` to 0.4.0 (minor: a new export, and a stream that returned nil can now fail). Verify gorelease accepts 0.4.0.
- [ ] 1.6 Run the verification chain on `llm/llmclient`: `make -C llm/llmclient fix`, `lint`, `test`, then `vulncheck`. Verify each exits 0 and that `go.mod` and `go.sum` haven't changed.
- [ ] 1.7 Run `make sweep` from the root. If it fails, fix and repeat 1.6 and 1.7 until it passes.
