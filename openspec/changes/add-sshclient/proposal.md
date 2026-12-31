# Proposal

## Why

Programs that run commands on remote hosts, copy files to them or tunnel through them each write their own SSH setup, and
the parts that are easy to get wrong are the ones that matter: host keys go unchecked, a stalled handshake hangs, a
cancelled command keeps running, and arguments reach the remote shell unquoted. A dialer module that tunnels other
clients through a bastion comes next, and it needs a connection it can trust with production traffic.

## What Changes

- New module `ssh/sshclient`: a `Provider` that connects to an SSH server and returns a client for running commands and
  opening tunnelled connections. It's built on melbahja/goph, over a connection the module opens itself with
  `golang.org/x/crypto/ssh`, and goph's own client stays reachable for SFTP.
- Operator config, which the dialer's SSH section will be:
  - `addrs` (host:port, tried in turn) and `user`;
  - `key`, inline or a `file:` URI, with an optional `passphrase`, and `agent_socket_path` for an SSH agent. One of the
    two is required, and with both the key is offered first;
  - `known_hosts_file`, required unless `insecure_ignore_host_key` turns host key checks off. That's off by default, for
    development only, and logged as a warning on every connection.
- The connect timeout and the keepalive interval are developer settings.
- Connecting is bounded by the caller's context, and each address by the connect timeout, handshake and authentication
  included. The key and the known hosts are read for each connection, so rotated files need no restart.
- Keepalives close a connection whose server has stopped answering, so whoever holds it finds out.
- Host keys that are unknown, changed or revoked each fail with their own exported error.
- Running a command quotes every argument, stops when its context ends, never touches the caller's writers after it
  returns, and keeps the arguments out of errors.
- A caller can supply the function that opens the TCP connection, to reach a host through another tunnel.
- Out of scope:
  - reconnecting, sharing a connection and deadlines on tunnelled connections, which are the dialer's;
  - copying files as a guarantee of this module: goph's upload and download are there, with their limits in the README;
  - named clients in the fx graph, password and keyboard-interactive authentication, `ProxyJump` chains in config,
    `ssh_config` files, `~` in paths, a default known hosts path and adding hosts to a known hosts file.

## Capabilities

### New Capabilities

- `sshclient`: connecting to an SSH server from operator config with its host key checked, running commands on it, and
  opening connections through it.

### Modified Capabilities

None.

## Impact

- `ssh/sshclient`: new module at 0.1.0. Its exposure shape is a Provider. It has a `Module` and a `Config`, and no
  runner. Adds a root README row and a `go.work` registration.
- `cmd/pkg`: internals only, its generated module index. Patch bump to 0.1.7.
- New dependencies, in the new module only: `github.com/melbahja/goph` (which brings `github.com/pkg/sftp`),
  `golang.org/x/crypto`, `github.com/skeema/knownhosts` and `al.essio.dev/pkg/shellescape`, plus testcontainers-go for
  its integration tests. It also uses the published `config/configvalidator`, `config/configvalue` and `fx/fxwiring`, and
  `config/configloader` in its tests.
- No existing library module changes.
