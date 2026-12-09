# Spec Delta

## MODIFIED Requirements

### Requirement: Verification can be skipped

When skipping verification is set, the client SHALL accept any server certificate. A client config that also sets a CA, inline or as a file, SHALL fail validation with the module's CA-unused error, since the CA would never be used.

#### Scenario: An untrusted server
- **WHEN** skipping verification is set and the client handshakes with a server whose certificate chains to no trusted CA
- **THEN** the handshake succeeds

#### Scenario: A CA beside skipped verification
- **WHEN** a client config sets a CA and skipping verification
- **THEN** validation fails with the CA-unused error
