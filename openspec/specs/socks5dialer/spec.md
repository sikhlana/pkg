# socks5dialer Specification

## Purpose

Connects an app's clients through a SOCKS5 proxy, such as a VPN's sidecar or an egress proxy, with credentials that can rotate.

## Requirements

### Requirement: Connections go through the proxy

A dialer on the socks5 backend SHALL open each connection through its proxy, and SHALL leave resolving host names to the proxy.

#### Scenario: A host only the proxy knows

- **GIVEN** a server whose name resolves only for the proxy
- **WHEN** a client whose config gives that name connects through the dialer
- **THEN** it reaches the server

#### Scenario: The proxy refuses

- **WHEN** the proxy's rules refuse an address
- **THEN** the dial fails, naming the dialer, the address and the proxy's reason

### Requirement: The section is checked

The section SHALL take the proxy's address, a user and a password. Checking it SHALL fail, each under its key, for an address
that isn't a host and a port from 1 to 65535, a user of more than 255 bytes, and a password without a user, reporting every
problem at once.

#### Scenario: Every problem at once

- **WHEN** a section has no address and a password without a user
- **THEN** checking it reports both, each under its own key

### Requirement: The password is read for every connection

The password SHALL be read from its config value as connections are made, so a rotated file is used without a restart. One that's
empty or longer than 255 bytes SHALL fail whatever first asks for the dialer, under `password`, and SHALL NOT take the last good
one's place when the file rotates. With no user, the dialer SHALL offer the proxy no credentials. No error or record SHALL hold the
password.

#### Scenario: A rotated password

- **WHEN** the password file changes and the proxy accepts only the new password
- **THEN** a connection made after the reload interval goes through

#### Scenario: A file read while it's being replaced

- **GIVEN** a dialer whose password file was good when it was first read
- **WHEN** the file is empty as it's read again
- **THEN** connections go on being made with the last good password, and a record says so

#### Scenario: A password SOCKS5 has no room for

- **WHEN** the password is longer than 255 bytes, and a client asks for the dialer
- **THEN** the client's build fails under `password`, and the error says neither what the password is nor how long

#### Scenario: A rejected password

- **WHEN** the proxy rejects the password
- **THEN** the dial fails, and its error doesn't hold the password

### Requirement: Startup proves the proxy is there

Proving a socks5 dialer at startup SHALL mean opening a connection to its proxy and closing it again. It SHALL NOT check the
credentials, which a proxy only checks for a real connection.

#### Scenario: A proxy that's down

- **WHEN** an app starts with a client using a dialer whose proxy refuses connections
- **THEN** startup fails, naming the dialer and the proxy's address
