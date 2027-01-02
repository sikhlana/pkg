# Proposal

## Why

An app that keeps files, such as uploads, reports or a partner's drops, has no module for it here, so where they live is fixed in
its code: a directory in development can't become an SFTP server in production without a change. afero has the interface for it,
but its own SFTP driver reports success for work it didn't do, its local one can be led outside its directory by a symlink, and two
of its helpers return no error when a file can't be created. `ssh/sshclient` is out, so the SFTP side can now be built on it.

## What Changes

- New module `filesystem`. The code declares named disks, and the operator picks each one's driver and settings, as with cache's
  instances and their stores:

  ```yaml
  filesystem:
    uploads:
      driver: sftp
      sftp:
        root: /srv/uploads
        client: { addrs: [files.internal:22], user: app, key: file:///secrets/key, known_hosts_file: /etc/ssh/known_hosts }
    reports:
      driver: local
      local: { root: /var/lib/app/reports }
  ```

- A disk is a `*filesystem.FS`. It is an `afero.Fs`, and has afero's functions as methods: `ReadFile`, `WriteFile`, `WriteReader`,
  `Walk`, `Glob`, `TempFile` and the rest. Its files are readers, writers and seekers, so `io.Copy` works on them.
- It comes with two drivers, `local` and `memory`, which an app lists like any other. An app or another module registers its own
  the same way, over any `afero.Fs`, with its own config section.
- Every driver gets the same names and gives the same results for the same mistakes, so code that works on the memory driver in a
  test works on a disk. No name reaches outside the disk's root.
- A disk opens when the app starts and closes when it stops. A driver that needs a context for its own work makes one as it opens.
- New module `ssh/sshfilesystem`: the `sftp` driver, over `sshclient` and `pkg/sftp`, apart so that only apps that use it carry them. It
  connects again on the next call after a loss.
- New module `testing/filesystemtest`: a suite that proves a driver keeps the contract, and a ready disk for an app's own tests.
- Out of scope:
  - conforming to `io/fs`. Something that needs an `fs.FS` wraps a disk with afero's own `NewIOFS`;
  - a context per call. afero's methods take none;
  - S3, GCS and other object stores. An app can register one over an afero backend of its choice;
  - a default disk, a read-only disk, and a limit on what the memory driver holds;
  - writes that appear all at once, copying between disks, public URLs, and spans or metrics.

## Capabilities

### New Capabilities

- `filesystem`: the named disks an app declares, the drivers the operator chooses among, what a disk promises whatever its driver,
  and the local and memory drivers.
- `filesystemtest`: the suite that proves a driver keeps the contract, and the disk for an app's tests.
- `sshfilesystem`: a disk whose files are on an SFTP server.

### Modified Capabilities

None.

## Impact

New modules, all at 0.1.0:

- `filesystem`: a singleton, `Disks`, with a `Module`, a `Config` and no runner. `Local` and `Memory` are exported and can be built
  directly. Needs `github.com/spf13/afero`, which every app that loads its config through configloader already builds.
- `testing/filesystemtest`: a test helper, with no `Module`, `Config` or runner.
- `ssh/sshfilesystem`: a `Module` that registers the `sftp` driver, a `Config` and no runner. Needs `github.com/pkg/sftp`, and sshclient's
  `golang.org/x/crypto`.

Internals only, with no change to an exported API:

- `filesystem` 0.1.1: a README section on its test helper.
- `ssh/sshclient`, a patch: its README points to the SFTP driver where it says how to copy files.
- `cmd/pkg`, a patch in each pull request: its generated index, and where a scaffold wires a disk and its drivers.

Three root README rows, `go.work` registrations, a new `docs/filesystem.md`, a pointer in `docs/ssh.md`, which says sshclient has no SFTP,
and a sentence of `docs/layout.md`, which `ssh/sshfilesystem` makes untrue: the `driver` it serves is `sftp`, and its name starts with its
client's.

The change touches files `add-dialer`'s last tier also changes (`cmd/pkg`, `go.work`, the root README, sshclient's README and
`docs/ssh.md`), so it starts once that has merged.
