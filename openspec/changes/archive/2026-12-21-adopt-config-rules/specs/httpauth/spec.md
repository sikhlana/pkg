# Spec Delta

## RENAMED Requirements

- FROM: `### Requirement: The operator names each JWT issuer`
- TO: `### Requirement: Code declares each JWT issuer and the operator configures it`

## MODIFIED Requirements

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

## REMOVED Requirements

### Requirement: A guard describes its security schemes

**Reason**: Issuer names now match exactly, so its scenario folding a verifier asked for as `Auth` into the scheme `jwt.auth` no longer holds: `Auth` is refused as an invalid name. The rest of the requirement carries on, naming the scheme after the issuer's declared name, as "A guard describes its security schemes under their declared names".

**Migration**: Ask for each verifier under its issuer's declared name, in lowercase. Scheme names are unchanged for an app that already did.

## ADDED Requirements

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
