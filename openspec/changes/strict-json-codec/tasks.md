# Tasks

## 1. codec 0.2.0 (pull request 1)

- [ ] 1.1 Add `ErrTrailingData` to `codec/errors.go` and the post-decode `Token` check to `JSON.Decode` per design.md Decision 1. Verify with tests for a second value, a stray byte, trailing whitespace (accepted), an empty body (still io.EOF as today), a body streamed from a reader, a reader failing after the value (its error returned unchanged, not ErrTrailingData), and that the error holds the offset but none of the body.
- [ ] 1.2 Export `Unwrap` per Decision 3 and use it inside the chain in place of the unexported helper. Verify with tests for a wrapped, a doubly wrapped (Ordered unwraps rather than nests) and an unwrapped codec.
- [ ] 1.3 Update `codec/README.md` (JSON codec behaviour, `ErrTrailingData`, `Unwrap`) and the `JSON.Decode` godoc and bump `codec/VERSION` to 0.2.0. Verify the tables have no backticks in cells and the release check's floor accepts the version.
- [ ] 1.4 Run the verification chain from `codec/` and `make sweep`. Verify each exits 0.

## 2. Dependents (pull request 2, after codec/v0.2.0 is published)

- [ ] 2.1 Wait for `codec/v0.2.0` to be tagged. httpnegotiation: require it; re-export `ErrTrailingData` beside its other re-exported codec sentinels; add a trailing-data binding test (400 `malformed_body`, the codec's error reachable with `errors.Is`) and a test where a body limit trips in the tail and the 413 survives; update its README; bump `VERSION` to 0.5.0. Verify its verification chain passes.
- [ ] 2.2 broadcast: require codec 0.2.0; remove the `json.Valid` check and wrap any failed JSON decode in `ErrInvalidJSON` per Decision 2; invert the `+json` subtest of `TestTrailingDataFailsEverySubscriber`; add tests for broken JSON and for trailing data into a proto target, both matching `ErrInvalidJSON`; name unreadable codecs through `codec.Unwrap` with a test for an `Ordered` codec's name; reword the `ErrInvalidJSON` and `ErrUnreadableCodec` godoc, README rows and the `decode` comments; bump `VERSION` to the next minor above whatever is published when this lands (check for fix-broadcast-frame-path). Verify its verification chain passes.
- [ ] 2.3 queue: the same as 2.2, inverting `TestCodecsPlusJSONTrailingData` (`queue/VERSION` to 0.2.0, or above what's published). Verify its verification chain passes.
- [ ] 2.4 httprestclient: a README note that a response body with trailing data fails to decode under codec 0.2.0, per Decision 4; `VERSION` 0.4.4. Verify the tables' column counts and its verification chain.
- [ ] 2.5 Run `make sweep`. If it fails, fix and repeat the touched modules' chains and this sweep until it passes.
