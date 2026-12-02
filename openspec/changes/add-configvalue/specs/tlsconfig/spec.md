# Spec Delta

## MODIFIED Requirements

### Requirement: The client key pair refreshes from its files

During a handshake in which the server asks for a client certificate, when at least the reload interval has passed since the key pair files were last checked, the client SHALL re-read them and, if their contents changed and parse as a key pair, SHALL present the new pair from that handshake on. Within the interval it SHALL present the pair it has without reading the files. When the files can't be read, don't parse, or hold a pair whose leaf has expired or isn't valid yet, it SHALL keep presenting the last good pair and try again at the next check. The reload interval SHALL be as the reload interval requirement sets it. Refreshing SHALL need nothing started or run by the client module.

#### Scenario: Files replaced, interval elapsed
- **WHEN** the client's key pair files are replaced with a new pair and the client handshakes with a server that requires a client certificate 30 seconds after the pair was loaded
- **THEN** the server sees the new certificate

#### Scenario: Files replaced, interval not elapsed
- **WHEN** the files are replaced and the client handshakes 29 seconds after the pair was loaded
- **THEN** the server sees the old certificate

#### Scenario: The certificate written before the key
- **WHEN** the certificate file is replaced but the key file still holds the old key, and the client handshakes after the interval
- **THEN** the server sees the old certificate and the handshake succeeds, and once the key file is replaced to match, a handshake after another interval presents the new certificate

#### Scenario: An expired pair
- **WHEN** the client's key pair files are replaced with a pair whose leaf has expired, and the client handshakes after the interval
- **THEN** the server sees the old certificate

#### Scenario: A negative interval
- **WHEN** the code building a client's TLS configuration sets the reload interval to -1s
- **THEN** building fails with an error matching the negative-reload-interval error

### Requirement: The server key pair refreshes from its files

During a handshake, when at least the reload interval has passed since the files were last checked, the server SHALL re-read the certificate and key files and, if their contents changed and parse as a key pair, SHALL present the new pair from that handshake on. Within the interval it SHALL present the pair it has without reading the files. The reload interval SHALL be as the reload interval requirement sets it. Refreshing SHALL need nothing started or run by the server module.

#### Scenario: Files replaced, interval elapsed
- **WHEN** the certificate and key files are replaced with a new pair and a client handshakes after the reload interval has passed
- **THEN** it receives the new certificate

#### Scenario: Files replaced, interval not elapsed
- **WHEN** the files are replaced and a client handshakes before the reload interval has passed since the last check
- **THEN** it receives the old certificate

#### Scenario: The default interval
- **WHEN** no reload interval is set when building, the files are replaced, and clients handshake 29 seconds and 31 seconds after the pair was loaded
- **THEN** the first receives the old certificate and the second the new one

#### Scenario: A negative interval
- **WHEN** the code building a server's TLS configuration sets the reload interval to -1s
- **THEN** building fails with an error matching the negative-reload-interval error

## ADDED Requirements

### Requirement: The reload interval is developer wiring

The reload interval for key pairs and CAs SHALL default to 30 seconds and MAY be set by the code building the TLS configuration. It SHALL NOT be operator config. A negative interval SHALL fail building the TLS configuration with an error matching the module's negative-reload-interval error, even when the configuration has nothing to read.

#### Scenario: An interval set when building
- **WHEN** the code building a server's TLS configuration sets the reload interval to 10 seconds, and the key pair files are replaced
- **THEN** a handshake 5 seconds after loading sees the old pair and one 10 seconds after loading sees the new pair

#### Scenario: A negative interval with nothing to read
- **WHEN** the code building an enabled client's TLS configuration, with no CA and no key pair, sets the reload interval to -1s
- **THEN** building fails with an error matching the negative-reload-interval error

#### Scenario: A client CA file with an interval set when building
- **WHEN** the code building a client's TLS configuration sets the reload interval to 10 seconds, and the CA file is replaced with a new CA
- **THEN** a server from the new CA is accepted on a handshake 10 seconds after loading

### Requirement: TLS material is given inline or by URI

The certificate, key, CA and client CA SHALL each be settable under `cert`, `key`, `ca` and `client_ca` as inline PEM or a `file:` URI. Every requirement about a file applies to a `file:` URI. Inline PEM SHALL never refresh, and an error that names a file's path SHALL name an inline setting by its key instead.

#### Scenario: An inline key pair
- **WHEN** an enabled server config sets `cert` and `key` to inline PEM for a valid pair
- **THEN** clients receive that certificate

#### Scenario: A key pair by URI
- **WHEN** an enabled server config sets `cert` and `key` to `file:` URIs, the files are replaced with a new pair, and a client handshakes after the reload interval
- **THEN** it receives the new certificate

#### Scenario: An inline key beside a missing certificate file
- **WHEN** an enabled server config sets `cert` to a `file:` URI naming a file that doesn't exist and `key` to inline PEM
- **THEN** building the TLS configuration fails with an error naming the certificate path and the `key` setting, and containing none of the key
