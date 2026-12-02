# Spec Delta

## ADDED Requirements

### Requirement: The TLS reload interval is developer wiring

A server's TLS reload interval SHALL be settable when the server is built, as developer wiring and not operator config, and SHALL be passed to tlsconfig unchanged. A server built without it SHALL use tlsconfig's default. Under fx, a decoration of the Provider that adds the setting SHALL apply it to every server within the decoration's reach. A negative interval SHALL fail the build with tlsconfig's negative-reload-interval error.

#### Scenario: A short interval
- **WHEN** a server with TLS enabled is built with a reload interval of 100 milliseconds, its key pair files are replaced, and a client connects after 100 milliseconds
- **THEN** the connection is served with the new certificate

#### Scenario: No interval set
- **WHEN** a server with TLS enabled is built without a reload interval, and its key pair files are replaced
- **THEN** a client connecting straight away is served with the old certificate

#### Scenario: Through a decoration
- **WHEN** an app decorates the Provider to set a reload interval, and server `api` with TLS enabled is built by the module
- **THEN** `api` refreshes its key pair at that interval

#### Scenario: A negative interval
- **WHEN** a server with TLS enabled is built with a reload interval of -1s
- **THEN** the build fails with an error matching tlsconfig's negative-reload-interval error

### Requirement: A server's TLS settings load without reading files

A server's TLS section SHALL take `cert`, `key` and `client_ca` as inline PEM or `file:` URIs, through the config file or their env names, and SHALL NOT accept `reload_interval`, `cert_file`, `key_file` or `client_ca_file`. Loading the config SHALL NOT read any file. Files SHALL be read only when a server with TLS enabled is built.

#### Scenario: URIs from the environment
- **WHEN** the env names of a server's `tls.cert` and `tls.key` are `file:` URIs of a valid key pair, TLS is enabled, and the config is loaded and the server built
- **THEN** the server presents that pair

#### Scenario: Loading reads no TLS files
- **WHEN** a config whose server has TLS enabled, with `cert` and `key` naming files that don't exist, is loaded
- **THEN** the load succeeds, and building the server fails with an error naming both the certificate and key paths

#### Scenario: A reload interval in the config file
- **WHEN** the config file sets `reload_interval` in a server's TLS section
- **THEN** loading the config fails naming the key as unknown

#### Scenario: A removed _file key in the config file
- **WHEN** the config file sets `cert_file` in a server's TLS section
- **THEN** loading the config fails naming the key as unknown
