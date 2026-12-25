# Proposal

## Why

`App.Command` takes a use line and a short description. A command that needs anything else cobra offers, such as a long
description, examples or aliases, has to set it on the returned command afterwards, or be written by hand with a `RunE`
that does nothing but call `App.Run`.

## What Changes

- `App` gains `CommandFrom`, which takes a `*cobra.Command` the program has described and the command's fx options,
  makes the command run the app built from them, and returns the same command.
- A command given without `Args` takes no arguments, as one from `Command` does. cobra's own default would accept any
  and ignore them.
- A command that already has a `Run` or `RunE` makes `CommandFrom` panic, with an error matching a new `ErrRunSet`,
  rather than lose what it was meant to do.
- `App.Command` keeps its signature and behaviour, and is now built on `CommandFrom`.
- `pkg docs layout` names `CommandFrom` in its recipe for a command, and the comment in both scaffolds that calls
  `Command` and `Run` the one way to run an app no longer lists methods.

- The docs recommend building a program's root and commands with `kernel.App` instead of writing them by hand:
  `kernel`'s README, the `pkg docs layout` recipe, and `cli`'s README, whose fx example writes its command by hand
  today.

A command whose options depend on its arguments or flags still calls `App.Run` from its own `RunE`.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `kernel`: a program can describe a command with cobra's own fields and have it run a fixed app.

## Impact

- `kernel`: exported API grows (`App.CommandFrom`, `ErrRunSet`); nothing existing changes. Minor bump.
- `cmd/pkg`: the text `pkg docs layout` prints and one comment in each scaffold's `internal/app/app.go`; no command,
  flag or scaffolded code changes. Patch bump. A new scaffold fetches the latest `kernel`, and both release from the
  same merge.
- `cli`: README only; its exported API and behaviour don't change. Patch bump.
- Dependencies: none added or removed.
- Existing programs, the release tool and the scaffold's commands are unaffected.
