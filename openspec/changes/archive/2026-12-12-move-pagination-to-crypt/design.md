# Design

## Context

See proposal.md for why. Today `EncodeCursor` writes a version byte, the key and direction as JSON, and an HMAC-SHA256 tag in unpadded URL-safe base64. The tag covers the version, the length-prefixed scope and the payload; the scope itself isn't sent (`http/httppagination/cursor.go`). `Signer` wraps a configvalue reloader over httppagination's own key list (`signer.go`).

`crypt.Keyring.Sign(ctx, purpose, payload, ttl)` returns a compact JWS (HS256) over a JWT whose `aud` is the purpose and whose `dat` claim is the payload in standard base64, with a thumbprint `kid`. A zero ttl sets no `exp`. `Verify` checks headers, key, signature, purpose and then expiry, and fails with `crypt.ErrInvalid` or `crypt.ErrExpired`.

httprouter's `pagination.Pages.Signer` passes the signer to `CursorQuery.Resolve`, whose `CursorPage` keeps it to sign the neighbouring cursors.

## Goals / Non-Goals

**Goals:**
- One key list per app: cursors verify under crypt's keys and nothing else.
- Same client-visible behaviour apart from the cursor bytes: scope binding, no expiry, one `invalid_cursor` for every failure.

**Non-Goals:**
- A compact MAC primitive on crypt, or any other change to crypt.
- Reading cursors in the old format during a transition.
- Cursor expiry.

## Decisions

### 1. Plain `crypt.Sign` with a fixed purpose

Cursors are signed with `Keyring.Sign(ctx, "httppagination", payload, 0)` and opened with `Keyring.Verify(ctx, "httppagination", text)`. The purpose is a package constant, so a token the keyring signed for any other use fails as a cursor, and a cursor can't be replayed into another use. It's a wire constant, as crypt's HKDF info strings are: changing it invalidates every issued cursor. The README marks the purpose as reserved, so an app doesn't pick it for its own tokens. It stays short rather than namespaced (`go.saifmahmud.name/pkg/http/httppagination cursor`) because `aud` travels in every cursor.

Alternative considered: adding a compact MAC to crypt (`Keyring.MAC`/`CheckMAC` over a per-purpose HKDF subkey). That would keep today's cursor length and format. It was turned down because it adds crypt API for a single caller, and cursor length isn't a constraint worth new API: see Risks.

### 2. The scope goes in the payload as a hash

crypt sends the purpose in `aud`, so using the scope as the purpose would ship the path and every filter value in each cursor. Instead the payload gains the SHA-256 of the scope, as Scope builds it:

```
payload JSON: {"k": <key>, "d": "next"|"prev", "s": <sha256(scope), base64 by json/v2>}
```

`DecodeCursor` verifies the token first, then decodes the payload strictly (unknown members rejected, as today) and compares `s` with the hash of the request's scope. The hash is inside the signed payload, so a plain byte comparison is enough: the server is the only one who can produce a valid `s`, and nothing secret is being compared.

Alternative considered: putting the scope in the purpose (`"httppagination " + scope`). It needs no payload field, but it puts the listing's path and filter values on the wire and grows the cursor with the query string.

### 3. Errors and expiry

Every failure from `Verify`, from the payload decode and from the scope comparison wraps `ErrInvalidCursor`, as today. `Verify`'s errors aren't told apart: `ErrExpired` can't arise for a token signed with ttl 0, and a single wrap keeps the "one failure, no hint" contract in `docs/pagination.md`. `Opened.Previous` is ignored, because a cursor signed under a previous key needs no action.

### 4. API shape

`EncodeCursor[K](ctx, k *crypt.Keyring, scope, c)` and `DecodeCursor[K](ctx, k *crypt.Keyring, scope, text)` take the keyring where they took the signer. `CursorQuery.Resolve` takes the keyring where it took the signer, and `CursorPage` keeps the keyring instead of the signer.

`Signer`, `New`, `Params`, `Module`, `Config`, `ErrNoKeys`, `ErrShortKey`, `minKeySize`, the version byte and `tagSize` are deleted. httppagination keeps no fx Module: the app lists `crypt.Module`, which provides the keyring.

httprouter's `Pages.Signer` becomes `Pages.Keyring *crypt.Keyring`, and the nil guard and its panic message read "keyring".

### 5. Dependency

httppagination requires crypt (go.saifmahmud.name/pkg/crypt), and through it lestrrat-go/jwx/v3. That's the point of the change: signing is a solved problem crypt already solves. httppagination is one package and `cursor.go` imports crypt, so every importer of httppagination compiles crypt and jwx, offset-only users included. httprouter requires crypt directly: `pagination.Pages` declares a `*crypt.Keyring` field and its tests build one. Apps that import httprouter but not its pagination subpackage compile neither; they only gain go.mod and go.sum entries.

## Risks / Trade-offs

- **Longer cursors.** By estimate, not measurement, a cursor grows two to four times: about 85 characters to about 330 for a small integer key, and about 185 to about 460 for a `(created_at, uuid)` key. The growth comes from the JWS header with its 43-character `kid`, crypt's base64 of the payload inside the claims, and the scope hash. → URLs and headers allow kilobytes; the test suite asserts nothing about length beyond round-tripping.
- **Cursors in flight at deploy.** While old and new replicas serve side by side, each rejects the other's cursors as `invalid_cursor`, so a client mid-scroll can restart from page one more than once until every replica runs the new version. → Called out in httppagination's README and in the Migration Plan. A cursor is a position, not a credential, so no old-format fallback is kept.
- **Dependency trees grow** by crypt, jwx and jwx's indirect requirements: every httppagination importer compiles them, offset-only users included, and httprouter requires crypt directly. That's against the constitution's "small dependency trees" principle. → Accepted because signing is crypt's job and jwx is crypt's chosen library. The alternative is splitting httppagination's cursor half, and httprouter's pagination subpackage, into their own modules, which is a larger change. It's noted as a follow-up, not part of this one.
- **Key reuse across uses.** Cursors and the app's own crypt tokens share a key list. → crypt derives a signing subkey and binds every token to its purpose, so a cursor and another token can never stand in for each other (spec scenario "Signed value from another use").

## Migration Plan

1. Merge and release httppagination 0.4.0 (tier 1).
2. Once `http/httppagination/v0.4.0` is published and in sumdb, httprouter moves to it and releases 0.13.0 (tier 2).
3. For each app paging by cursor: drop `httppagination.Module` and its config, including its keys. Don't move them into crypt: old cursors fail whatever keys are configured, and a moved key would also sign, encrypt and open every other crypt value, becoming the active key if listed first. If the app has no crypt keys yet, generate fresh ones and list `crypt.Module`. Set `Pages.Keyring`. Expect `invalid_cursor` for clients mid-scroll, on any replica running the other version, until the rollout finishes.
4. Rollback: redeploy the previous version. Cursors issued by the new version then fail on replicas running the previous one, the same way.

At archive, the durable rationale (cursor signing through crypt, the scope hash, the length trade-off) rolls into `docs/pagination.md`'s "Cursors are signed, scope-bound and unencrypted" and rotation sections. Those sections are rewritten in task 1, so the archive only checks them. Syncing deltas doesn't touch a spec's Purpose, so the archiver also rewrites `openspec/specs/httppagination/spec.md`'s Purpose line, which still says keys come from operator config.

## Review fixes

Implementation review, round 1 (all nits):

1. "Fails once" at deploy was wrong for a rolling deploy: old and new replicas reject each other's cursors until the rollout finishes. Corrected in httppagination's README, the proposal's Operators line, Risks and Migration Plan steps 3 and 4.
2. httppagination's README implied 0.4.0 works with httprouter 0.12 or earlier. MVS selects 0.4.0 app-wide and `Pages.Signer` stops compiling, so the README now says to move to httppagination 0.4.0 and httprouter 0.13.0 together.
3. The README's Standalone snippet now builds a keyring with `crypt.New` and resolves a `CursorQuery` with it, as its text promised.
4. The README's fx example listed `crypt.Module` inside the api server's module; it now lists it once at the app level, with the api module only injecting the keyring.
5. The spec delta's removed "Signing keys rotate" reason no longer cites file-key reload, which crypt's README advises against for rotation; it points at list-edit rotation.
6. `docs/pagination.md` no longer ties the purpose's being reserved to its being a wire constant; the two reasons are stated separately.

Implementation review, tier 2, round 1 (one nit):

1. httprouter's `TestCursorTamperedCursorIsInvalid` flipped the low bit of the token's last character, which in an HS256 signature can carry only padding bits, so it passed only for some tokens. It now replaces a character in the middle of the signature segment, which always changes the signature's bytes.

## What happened

- Shipped in the two planned tiers: httppagination 0.4.0 (#139, f9c3774), then httprouter 0.13.0 on this branch. No deviations from the decisions above.
- httprouter moved from httppagination v0.1.0 straight to v0.4.0; the 0.2.0 `Map` removal and the 0.3.x changes broke nothing.
- The proposal review ran three rounds; its fixes (the task 3.2 grep, the dependency cost, the migration advice, the scope test, missed godocs) are in the artifacts above.
- Follow-up, not started: split httppagination's cursor half, and httprouter's pagination package, into their own modules, so offset-only users stop compiling crypt and jwx. Worth doing only once that cost bites.
