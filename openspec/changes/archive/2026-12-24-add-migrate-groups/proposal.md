# Proposal

## Why

`migrate` has one command that applies every database it's given. A service with separate jobs, such as a `migrate`
command for its own database and a `migrate-tenant` one for its tenants', has to wire each command's databases apart and
write the tenant runner itself. A CLI tool that keeps its state in a database needs the opposite: its migrations applied
before whatever command the user runs, which the module can't do at all.

## What Changes

- **Named groups.** An app defines each thing it migrates once, as a named group: where the migrations go, and the sets
  that go there. A group's destination is one database, or a list of databases found at run time, such as one per
  tenant. Two groups can use one database with different sets. Defining a group migrates nothing.
- **Commands pick their groups.** `ProvideRunner` takes the names of the groups its command applies, in order, so each
  command migrates its own and a list of tenants needs no runner of the app's own. Only the groups named are built.
- **Start hooks pick theirs.** `ProvideStartHook` takes names the same way and applies those groups while the app
  starts, before any of the command's work. Listed in the shared options it covers every command; listed in one, only
  that one. A failure stops the command before it does anything.
- **A failed group stops the later ones** in the same command or hook, since a later group can depend on an earlier one,
  as a list of tenants kept in the main database does. Inside a group of many databases, one failure still doesn't stop
  the rest.
- **BREAKING** against the module as built, which isn't released: `ProvideGroup` replaces `ProvideDatabase`, `Group`
  replaces `Database`, `Migrator.UpAll` takes groups, and `ProvideRunner` takes names. Databases no longer run in name
  order, and one failing now stops those after it.

Sets, their checks, version tables, the lock, and `Up`, `UpEach` and `Versions` don't change.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `migrate`: a command applies the groups it names, in order, rather than every configured database; a group can list
  its databases at run time; and a start hook can apply groups before a command's work.

## Impact

- `migrate`: its exported API changes, as above. It stays a singleton with a `Module`, developer `Settings`, no `Config`
  and a one-shot runner opted in with `ProvideRunner`, and gains a start hook opted in with `ProvideStartHook`. 0.1.0
  isn't published, so the change ships in it rather than in a breaking release after it.
- `cmd/pkg`: its generated module index follows the README's overview paragraph, inside the patch bump it already has.
- Dependencies: none added or removed.
- Docs: the module's README, its root README row and `docs/migrate.md`.
