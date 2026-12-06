# Tasks

## 1. httpserver

- [x] 1.1 Add `Server.Handler()` returning the handler the server serves. Its godoc says it includes the telemetry, excludes what `Serve` adds per connection (the client IP resolver, TLS, timeouts), that an in-process caller adds the resolver with `clientip.NewContext`, and that it's meant for in-process serving such as tests. Verify with tests for an instrumented server, a server with no telemetry (`Handler()` is the handler the Provider was given), and no resolver outside serving.
- [x] 1.2 Add `Server.Handler` to `http/httpserver/README.md`'s Exported Members. Verify the table format.
- [x] 1.3 Bump `http/httpserver/VERSION` minor (0.8.0 to 0.9.0). Verify the file holds `0.9.0`.
- [x] 1.4 In `http/httpserver`: `modernize -fix ./...`, `golangci-lint run --fix ./...`, a no-fix re-run if files changed, `go test ./...`, then `govulncheck ./...`. Verify every step exits 0.
- [x] 1.5 Run `go test -short ./...` across every module in `go.work`. If it fails, fix and repeat 1.4 and 1.5.

## 2. httproutertest (second pull request: waits for httpserver 0.9.0's release)

- [ ] 2.1 Once httpserver 0.9.0 is released, require it in `testing/httproutertest/go.mod`, plus `otel/sdk` for the tests, then `go mod tidy`. Verify the only direct-require changes are httpserver v0.9.0 and the otel packages the new tests import (`otel`, `otel/sdk`, `otel/trace`); every other line tidy changes is `// indirect`.
- [ ] 2.2 Serve the captured server's `Handler()` instead of the decoration's handler argument, keeping the decoration for the Config. Update the package doc and `New`'s godoc. Verify with tests for a traced handler test, a public server and the trusted client address on the span, and that the existing tests still pass.
- [ ] 2.3 Update `testing/httproutertest/README.md` to say the server's telemetry is served when the app has it. Verify it.
- [ ] 2.4 Rewrite `docs/http.md`'s "The handler is captured, not rebuilt" paragraph: the decoration records the Config, and the harness serves `Server.Handler()`, telemetry included. Point it at this change's archive. Verify no sentence still says the decoration's handler is served.
- [ ] 2.5 Bump `testing/httproutertest/VERSION` minor (0.1.0 to 0.2.0): it raises its httpserver requirement. Verify the file holds `0.2.0`.
- [ ] 2.6 In `testing/httproutertest`: `modernize -fix ./...`, `golangci-lint run --fix ./...`, a no-fix re-run if files changed, `go test ./...`, then `govulncheck ./...`. Verify every step exits 0.
- [ ] 2.7 Run `go test -short ./...` across every module in `go.work`. If it fails, fix and repeat 2.6 and 2.7.
