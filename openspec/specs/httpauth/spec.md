# httpauth Specification

## Purpose

Lets handlers require or accept a bearer token on their routes, verified as an access key the service issued or a JWT
from an issuer the code declares, whose keys and claims the operator configures, and read the caller's principal, of
the consumer's own type, from the request's context.

## Requirements

### Requirement: A guard puts the authenticated principal on the request's context

A guard attached to a route SHALL put the value its authenticator returns for the request's bearer token on the
request's context, where the handler SHALL read it back as the consumer's own type. Values of different types SHALL NOT
collide. Reading a type no guard put there SHALL report that it's absent.

#### Scenario: The handler reads the principal

- **GIVEN** a route guarded by a key authenticator whose lookup returns the principal for user 42
- **WHEN** a request sends that key as `Authorization: Bearer <key>`
- **THEN** the handler reads the principal for user 42 from the request's context

#### Scenario: Another type is absent

- **GIVEN** a guard whose principal type is `Principal`
- **WHEN** the handler reads a different type from the context
- **THEN** it's reported absent

### Requirement: A required guard refuses a request without a bearer token

A required guard SHALL refuse a request without a bearer token with a 401 problem carrying `WWW-Authenticate: Bearer`,
without an `error` parameter. The `Bearer` scheme SHALL match ignoring case. An `Authorization` header with another
scheme SHALL count as no token.

#### Scenario: No Authorization header

- **GIVEN** a route behind a required guard
- **WHEN** a request sends no `Authorization` header
- **THEN** it's answered 401 with `WWW-Authenticate: Bearer` and the handler doesn't run

#### Scenario: Another scheme

- **GIVEN** a route behind a required guard
- **WHEN** a request sends `Authorization: Basic dXNlcjpwYXNz`
- **THEN** it's answered 401 with `WWW-Authenticate: Bearer`

#### Scenario: The scheme ignores case

- **GIVEN** a route behind a required guard and a valid key
- **WHEN** a request sends `Authorization: bearer <key>`
- **THEN** the handler runs with the key's principal

### Requirement: An optional guard lets a request without a token through

An optional guard SHALL let a request without a bearer token reach the handler with no principal on its context. It
SHALL refuse an invalid token as a required guard does.

#### Scenario: Anonymous request

- **GIVEN** a route behind an optional guard
- **WHEN** a request sends no `Authorization` header
- **THEN** the handler runs and finds no principal on the context

#### Scenario: Invalid token on an optional route

- **GIVEN** a route behind an optional guard
- **WHEN** a request sends a bearer token no authenticator accepts
- **THEN** it's answered 401 with `WWW-Authenticate: Bearer error="invalid_token"`

### Requirement: Every invalid token gets the same refusal

A guard SHALL answer every bearer token it can't accept with the same 401 problem, carrying
`WWW-Authenticate: Bearer error="invalid_token"`. This covers an empty token, a token no authenticator matches, and a
malformed, forged, expired, unknown or revoked one. The problem SHALL NOT say which check failed.

#### Scenario: Malformed and unknown tokens look alike

- **GIVEN** a route guarded by a key authenticator
- **WHEN** one request sends a key with a wrong checksum and another a well-formed key the lookup doesn't know
- **THEN** both are answered with the same status, headers and problem body

#### Scenario: Empty token

- **GIVEN** a route behind a required guard
- **WHEN** one request sends `Authorization: Bearer` and another `Authorization: Bearer ` with nothing after it
- **THEN** both are answered 401 with `WWW-Authenticate: Bearer error="invalid_token"`

### Requirement: A token goes to the first authenticator that matches it

A guard over several authenticators SHALL hand a token to the first, in the order given, that matches it, and to no
other. A key authenticator SHALL match exactly its prefix, an underscore and 36 base62 characters. A JWT verifier SHALL
match a token with exactly two dots whose payload, read before verifying, has an `iss` equal to its issuer's. A token no
authenticator matches SHALL be an invalid token.

#### Scenario: Keys and JWTs on one route

- **GIVEN** a route guarded by a key authenticator for `acme_pat` and a JWT verifier, both returning the same type
- **WHEN** one request sends an `acme_pat` key and another a JWT the verifier accepts
- **THEN** each reaches the handler with the principal its own authenticator returned

#### Scenario: Overlapping prefixes

- **GIVEN** key authenticators for the prefixes `acme` and `acme_pat`, in that order
- **WHEN** a request sends a valid `acme_pat` key
- **THEN** the `acme_pat` authenticator handles it

#### Scenario: Two issuers on one route

- **GIVEN** a route guarded by verifiers for the issuers `users` and `services`, in that order
- **WHEN** a request sends a valid token issued by `services`
- **THEN** the `services` verifier handles it and the handler runs

#### Scenario: An issuer the guard doesn't list

- **GIVEN** a route guarded by a verifier for the issuer `users` only
- **WHEN** a request sends a token whose `iss` names another issuer
- **THEN** it's answered 401 with `error="invalid_token"`

### Requirement: A failure to check a token is neither a refusal nor a pass

When a token can't be checked, because the consumer's lookup or resolver fails for a reason other than refusing the
token, the guard SHALL NOT let the request through and SHALL NOT answer 401. The request SHALL fail with that error,
unchanged, so it renders with its own status, or a 500 without one. A lookup or resolver refuses a token by returning
an error that matches the module's invalid-token sentinel.

#### Scenario: The database is down

- **GIVEN** a key authenticator whose lookup fails with a connection error
- **WHEN** a request sends a well-formed key
- **THEN** it's answered 500, not 401, and the handler doesn't run

#### Scenario: The lookup refuses

- **GIVEN** a lookup that returns an error matching the invalid-token sentinel for an unknown hash
- **WHEN** a request sends a well-formed key with that hash
- **THEN** it's answered 401 with `WWW-Authenticate: Bearer error="invalid_token"`

#### Scenario: The resolver's own status

- **GIVEN** a resolver that returns an error with status 403 for a suspended account
- **WHEN** that account's valid token is sent
- **THEN** it's answered 403

### Requirement: Access keys are generated in a prefixed, checksummed format

A generated key SHALL be its prefix, an underscore, 30 random base62 characters and a 6-character base62 CRC32 (IEEE) of
everything before it, zero-padded. Every generation SHALL draw new randomness. Generation SHALL also return the key's
hash to store and a display hint, the prefix, `_...` and the key's last four characters.

#### Scenario: Shape of a generated key

- **GIVEN** the prefix `acme_pat`
- **WHEN** a key is generated
- **THEN** it's `acme_pat_` followed by 36 base62 characters, whose last 6 are the base62 CRC32 of what precedes them
- **AND** its hint is `acme_pat_...` followed by the key's last four characters

#### Scenario: Keys differ

- **WHEN** two keys are generated with one prefix
- **THEN** they differ, and so do their hashes

### Requirement: A key prefix is validated

A key prefix SHALL be a lowercase letter followed by lowercase letters, digits and single underscores, ending in a
letter or digit, at most 32 characters. Any other prefix SHALL fail, matching an exported sentinel, before any key is
generated or checked.

#### Scenario: A prefix with a trailing underscore

- **WHEN** a key format is built with the prefix `acme_`
- **THEN** it fails with the invalid-prefix sentinel

#### Scenario: A prefix with capitals

- **WHEN** a key format is built with the prefix `Acme`
- **THEN** it fails with the invalid-prefix sentinel

### Requirement: A key with a bad checksum is refused without a lookup

A key authenticator SHALL check a matched key's checksum before calling the consumer's lookup. A key whose checksum
doesn't match SHALL be an invalid token, and the lookup SHALL NOT run.

#### Scenario: One character changed

- **GIVEN** a valid key with one character of its random part changed
- **WHEN** a request sends it
- **THEN** it's answered 401 with `error="invalid_token"` and the lookup isn't called

### Requirement: Keys are looked up by their SHA-256 hash

A key authenticator SHALL call the consumer's lookup with the SHA-256 of the whole key, the same hash generation
returned for it, and SHALL use the value the lookup returns as the principal.

#### Scenario: The stored hash finds the key

- **GIVEN** a key generated with its hash stored by the consumer, and a lookup that finds rows by hash
- **WHEN** a request sends the key
- **THEN** the lookup receives the stored hash and the handler runs with the row's principal

### Requirement: Code declares each JWT issuer and the operator configures it

Code SHALL declare each JWT issuer by name, with its leeway, where zero means none, and the JWT config's `issuers` SHALL
hold an entry for each under its name, with a required `jwks_url`, a required `issuer` and at least one non-empty entry
in `audiences`; entries MAY share a `jwks_url`. A declared issuer with no entry SHALL fail startup with an exported
sentinel, naming it. When the app starts with at least one issuer asked for, each one no handler asked for SHALL be
logged at warn, naming it.

#### Scenario: A missing audience

- **GIVEN** the declared issuer `auth`, whose entry has no `audiences`
- **WHEN** the config is validated
- **THEN** it fails under `issuers.auth.audiences`

#### Scenario: An empty audience

- **GIVEN** the declared issuer `auth`, whose entry has `audiences: [""]`
- **WHEN** the config is validated
- **THEN** it fails under `issuers.auth.audiences[0]`

#### Scenario: Two issuers share a JWKS

- **GIVEN** the declared issuers `google` and `google-legacy`, whose entries have one `jwks_url` and the two `iss`
  spellings
- **WHEN** handlers ask for both and the app starts
- **THEN** startup succeeds, the JWKS is fetched once, and tokens from either issuer verify

#### Scenario: An unconfigured issuer

- **GIVEN** the declared issuer `partner` and no entry named `partner`
- **WHEN** the app starts, whether or not a handler asks for `partner`
- **THEN** startup fails with the unconfigured-issuer sentinel, naming `partner`

#### Scenario: An entry no handler uses

- **GIVEN** the declared issuers `auth` and `partner`, each with an entry, and handlers asking only for `auth`
- **WHEN** the app starts
- **THEN** a warning names `partner`

#### Scenario: No issuer asked for

- **GIVEN** the declared issuer `auth`, its entry, and a command that builds the verifiers only for the readiness check
- **WHEN** the app starts
- **THEN** nothing is logged about unused issuers, and the readiness check passes

#### Scenario: Leeway in a config file

- **GIVEN** the declared issuer `auth`
- **WHEN** an app loads a config file whose `auth` entry sets `leeway`
- **THEN** loading fails with configloader's unknown-keys error, naming `issuers.auth.leeway`

### Requirement: A JWT verifies only against an asymmetric key from its issuer's JWKS

A JWT SHALL be accepted only when its `kid` names an RSA, EC or OKP key in its issuer's JWKS that signed it, with an
algorithm that suits the key's type and matches the key's own `alg` when the key states one. Symmetric keys in a JWKS
SHALL be ignored, and the `none` algorithm SHALL never verify. A token without a `kid` SHALL be invalid and SHALL NOT
cause a refresh.

#### Scenario: An HMAC token signed with a public key

- **GIVEN** an issuer whose JWKS holds an RSA key
- **WHEN** a token is sent with `alg: HS256`, signed using that RSA key's public bytes as an HMAC secret
- **THEN** it's answered 401 with `error="invalid_token"`

#### Scenario: An unsigned token

- **WHEN** a token with `alg: none` is sent
- **THEN** it's answered 401 with `error="invalid_token"`

#### Scenario: A valid ES256 token

- **GIVEN** an issuer whose JWKS holds a P-256 key with `alg: ES256`
- **WHEN** a token signed by it, with valid claims, is sent
- **THEN** the handler runs

#### Scenario: A token without a key ID

- **GIVEN** an issuer whose JWKS holds one key
- **WHEN** a token signed by that key but with no `kid` header is sent
- **THEN** it's answered 401 with `error="invalid_token"` and the JWKS isn't fetched again

### Requirement: A JWT's registered claims are checked before consumer code runs

A JWT SHALL be refused unless its `iss` equals the issuer's `issuer`, its `aud` holds one of the issuer's `audiences`, it
carries an `exp` that hasn't passed, and its `nbf`, when present, has passed, both within the issuer's leeway. These
checks SHALL run before the claims are decoded for the consumer or its resolver is called.

#### Scenario: A token for another service

- **GIVEN** an issuer with `audiences: [sites-api]`
- **WHEN** a correctly signed token with `aud: billing-api` is sent
- **THEN** it's answered 401 with `error="invalid_token"` and the resolver isn't called

#### Scenario: Expired within leeway

- **GIVEN** an issuer declared with a 30s leeway
- **WHEN** a token that expired 10 seconds ago is sent
- **THEN** it's accepted

#### Scenario: Expired past leeway

- **GIVEN** an issuer declared with a 30s leeway
- **WHEN** a token that expired a minute ago is sent
- **THEN** it's answered 401 with `error="invalid_token"`

#### Scenario: No expiry

- **WHEN** a correctly signed token with no `exp` is sent
- **THEN** it's answered 401 with `error="invalid_token"`

### Requirement: Claims reach the consumer's type directly or through its resolver

A verified JWT's payload SHALL decode either into the principal type itself, or into a claims type the consumer's
resolver function turns into the principal. Unknown members SHALL be ignored and missing ones left zero. A resolver's
errors SHALL be treated as a key lookup's are.

#### Scenario: Claims decode into the principal

- **GIVEN** a principal type with a `sub`-tagged field
- **WHEN** a valid token with `sub: user-42` is sent
- **THEN** the handler reads a principal whose field holds `user-42`

#### Scenario: A resolver loads the user

- **GIVEN** a resolver that looks up the user by the claims' subject
- **WHEN** a valid token for a known subject is sent
- **THEN** the handler reads the principal the resolver returned

### Requirement: An unknown key ID refreshes the issuer's keys at most once a minute

A JWT whose `kid` isn't in its issuer's cached JWKS SHALL cause one refresh of that JWKS, shared by concurrent requests,
at most once a minute per JWKS. Until the minute is up, unknown key IDs SHALL get the last refresh's outcome. After a
failed refresh, that's a 503 problem with `Retry-After`. After a successful one, a key ID still missing makes the token
invalid.

#### Scenario: A rotated key

- **GIVEN** an issuer that starts signing with a new key it has just added to its JWKS
- **WHEN** a token signed with the new key is sent
- **THEN** the JWKS is fetched again and the handler runs

#### Scenario: Random key IDs

- **GIVEN** an issuer whose JWKS was refreshed successfully less than a minute ago
- **WHEN** many tokens with made-up key IDs are sent
- **THEN** each is answered 401 with `error="invalid_token"` and the JWKS isn't fetched again

#### Scenario: The refresh failed

- **GIVEN** an issuer whose forced refresh failed less than a minute ago
- **WHEN** another token with an unknown key ID is sent
- **THEN** it's answered 503 with `Retry-After` and the JWKS isn't fetched again

### Requirement: An issuer is unavailable until its keys are first fetched

Startup SHALL NOT wait for any JWKS. Until an asked-for issuer's JWKS is first fetched, its tokens SHALL get a 503 problem
whose `Retry-After` is the whole seconds to the next attempt, at least 1, naming nothing internal, and the readiness
check SHALL fail, naming the issuer. A failed first fetch SHALL be retried with a backoff of at most 30 seconds. Each run
of fetch failures SHALL be logged at warn once.

#### Scenario: The identity provider is down at startup

- **GIVEN** an issuer whose JWKS URL refuses connections
- **WHEN** the app starts
- **THEN** startup completes, the readiness check fails naming the issuer, and a token for it is answered 503 with
  `Retry-After`

#### Scenario: The provider comes back

- **GIVEN** that first fetch failed
- **WHEN** the JWKS URL starts answering
- **THEN** within 30 seconds the readiness check passes and valid tokens are accepted

### Requirement: A fetched issuer survives failed refreshes and stays current

Once an issuer's JWKS has been fetched, a failed refresh SHALL keep the last good set in use and SHALL NOT fail the
readiness check. Scheduled refreshes SHALL follow the JWKS response's caching headers, run at least hourly and no more
often than every 5 minutes, so a key removed from the JWKS stops verifying within an hour.

#### Scenario: A refresh fails

- **GIVEN** an issuer whose JWKS was fetched, then whose URL starts failing
- **WHEN** a token signed with a cached key is sent
- **THEN** it's accepted and the readiness check still passes

#### Scenario: A key is removed

- **GIVEN** an issuer that removes a key from its JWKS
- **WHEN** a token signed with that key is sent more than an hour later
- **THEN** it's answered 401 with `error="invalid_token"`

### Requirement: Issuer names follow the name rule and match exactly

An issuer name SHALL be non-empty and hold only lowercase letters, digits, `-` and `_`, and SHALL match exactly.
Declaring an issuer, or asking for a verifier, under any other name SHALL fail with an error matching an exported
sentinel that carries the name. Asking for a verifier SHALL check the name's form before whether it's declared.

#### Scenario: A capital in a declaration

- **WHEN** an issuer is declared as `Auth`
- **THEN** startup fails with the invalid-name sentinel

#### Scenario: A dot in a declaration

- **WHEN** an issuer is declared as `auth.v2`
- **THEN** startup fails with the invalid-name sentinel

#### Scenario: A capital when asking

- **GIVEN** the declared issuer `auth`
- **WHEN** a handler's constructor asks for the verifier `Auth`
- **THEN** it fails with the invalid-name sentinel, failing startup

#### Scenario: Form before declaration

- **GIVEN** the declared issuer `auth` only
- **WHEN** a handler's constructor asks for the verifier `partner.v2`
- **THEN** it fails with the invalid-name sentinel, not the undeclared one

### Requirement: Only declared issuers are configured or verified

An entry under `issuers` naming no declared issuer SHALL fail startup in every command that lists the JWT module, with
an error matching an exported sentinel that names its key and the declared issuers. Asking for the verifier of an issuer
that isn't declared SHALL fail with an error matching the same sentinel.

#### Scenario: A misspelt entry

- **GIVEN** the declared issuer `auth`, and entries named `auth` and `auht`
- **WHEN** the app starts
- **THEN** startup fails with the undeclared sentinel, naming `issuers.auht` and `auth`

#### Scenario: An undeclared verifier

- **GIVEN** the declared issuer `auth` with its entry
- **WHEN** a handler's constructor asks for the verifier `partner`
- **THEN** it fails with the undeclared sentinel, failing startup

### Requirement: A guard describes its security schemes under their declared names

A guard SHALL report each of its authenticators' OpenAPI security schemes by name, and whether it's optional. A key
authenticator's scheme SHALL be named `key.<prefix>`, and a JWT verifier's `jwt.<issuer>` after the issuer's declared
name. Both SHALL be HTTP bearer schemes, with the prefix or `JWT` as the bearer format.

#### Scenario: A guard over a key and a JWT issuer

- **GIVEN** a required guard over a key authenticator for `acme_pat` and a verifier for the issuer `auth`
- **WHEN** its security schemes are read
- **THEN** they're `key.acme_pat` and `jwt.auth`, each an HTTP bearer scheme, and the guard reports it isn't optional

#### Scenario: One issuer, one scheme

- **GIVEN** the declared issuer `auth`
- **WHEN** two handlers ask for the verifier `auth`
- **THEN** both report the scheme `jwt.auth` with one definition
