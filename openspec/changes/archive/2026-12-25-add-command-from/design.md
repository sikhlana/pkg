# Design

## Context

See proposal.md for why. Facts that shape the approach, checked against `main` and cobra v1.10.2:

- **`App.Run` is the primitive and `App.Command` a shortcut over it** (archived add-kernel, design): `Command` builds a
  `cobra.Command` with `Use`, `Short`, `cobra.NoArgs` and a `RunE` that calls `Run`.
- **`cobra.Command` is a struct with 36 exported fields,** and that struct is how cobra programs describe a command.
- **cobra lets a nil `Args` accept anything on a subcommand.** The arguments are parsed and then ignored.
- **cobra runs `RunE` in preference to `Run`** when both are set, without a word about the other.
- **Seven commands call `Run` by hand:** six in `tools/release` and the cli-tool scaffold's `hello`. Each builds its
  options inside `RunE`, from flags, arguments or `cmd.OutOrStdout()`.

## Goals / Non-Goals

**Goals:**

- Any command cobra can describe can run a fixed app without a hand-written `RunE`.
- One place sets a command's `RunE` and default argument rule, shared by `Command` and `CommandFrom`.

**Non-Goals:**

- Passing arguments or flags into the app. `Run` already does it, from a `RunE` that has them.
- Changing or deprecating `Command`, or moving existing commands to `CommandFrom`.
- Checking or defaulting any other cobra field. They mean what cobra says they mean.

## Decisions

### 1. The description is cobra's own struct (→ docs/kernel.md)

```go
func (a App) CommandFrom(cmd *cobra.Command, opts ...fx.Option) *cobra.Command
```

```go
app.CommandFrom(&cobra.Command{
	Use:     "serve",
	Aliases: []string{"server"},
	Short:   "Serve the API",
	Long:    "Serve the API until a signal stops it.",
}, serveRunners())
```

- **Rejected: a `Spec` struct in `kernel` with cobra's fields.** It would copy about 34 fields, each needing a godoc
  comment, a README row and a line that copies it, and each cobra release could add one it lacks. Its one advantage is
  that it could leave out `Run` and `RunE`, so setting them wouldn't compile; decision 3 covers that instead. `Spec`
  also means operator config beside developer settings in the modules that build named instances.
- **Rejected: a `Spec` with only the common fields.** The first command needing another field is back to a hand-written
  `RunE`, which is the problem this change removes.
- **Rejected: setting the fields on what `Command` returns.** It works, and stays possible, but splits a command's
  description between arguments and assignments.
- **Rejected: a function of the command and its arguments that returns the options.** It saves one line over a `RunE`
  calling `Run`, and gives the same job a second way to be done.

The name says what the command is made from. `CommandSpec`, the first idea, reads as if it returned a spec.

### 2. It changes the command it's given and returns it

`CommandFrom` sets `RunE`, and `Args` when nil, on `cmd` itself and returns the same pointer. A copy would be wrong: a
`cobra.Command` holds its flag sets and its subcommands, whose parent pointers would still name the original. Returning
it lets the call sit inside `AddCommand`, as `Command`'s does.

`Args` becomes `cobra.NoArgs` when nil because the options are fixed, so an argument the program made no rule for has
nowhere to go. On a subcommand, and on a root without any, cobra's default would drop it silently. A root with
subcommands already rejects a word that isn't one of them, and still does. A rule the program sets is kept.

### 3. A command that already runs something panics

`CommandFrom` panics when `cmd.Runnable()` is true, which is cobra's own test for a `Run` or `RunE`. The error matches a
new sentinel, `ErrRunSet` ("command already has a Run or RunE"), and names the command:
`kernel: CommandFrom: command already has a Run or RunE: serve`.

The realistic case is turning a hand-written command into a `CommandFrom` one and leaving its `RunE` in. Replacing it
would drop its work, and keeping it would drop the app. It's a mistake only a code change can fix, so it fails as the
program builds its commands, as `New` does for an invalid `Options.Format`. Returning an error was rejected for the
reason it was there: every program would have to handle a case that never happens once it's written correctly.

cobra's other hooks (`PreRunE`, `PostRunE` and the persistent ones) are left alone. They run outside the app, as they
do around a `RunE` that calls `Run`.

### 4. Options are fixed, and the godoc says when

The options are built with the command, before its flags are parsed, so `fx.Supply(req)` copies a request whose flags
aren't set yet. `CommandFrom`'s godoc and the README say so, and send a command whose options depend on its arguments
or flags to `Run`. A constructor that reads the flags or `cmd.Flags().Args()` when the app is built does see them, but
isn't documented as a pattern: with it, a command has two ways to pass its input, and only `Run` can also choose its
runners from a flag, as `vulncheck --dry-run` does.

### 5. Command is built on CommandFrom

`Command(use, short, opts...)` becomes `CommandFrom` with a `cobra.Command` holding `Use` and `Short`. Its existing
tests stay as they are and prove its behaviour didn't change.

### 6. The docs recommend App over hand-written commands (→ docs/kernel.md)

With `CommandFrom`, a program has a reason to write a `RunE` in one case only: its options depend on its arguments or
flags. So the docs give one rule, in the places a reader learns to build commands:

- Build the root with `App.RootCommand`, and each command that runs an app with `App.CommandFrom`, or `App.Command`
  when a use line and a short description are enough.
- Write the `cobra.Command` by hand only when its options depend on its arguments or flags, and call `App.Run` from its
  `RunE`, never `kernelrun.Run` or fx directly.

The reason goes with the rule: a command that calls `kernelrun.Run` itself gets none of the kernel's logging flags,
logger, config loading or failure reporting, and has to wire each one again.

- `kernel/README.md` and `pkg docs layout` state it.
- `cli/README.md` opens its With fx section with it. That section's example calls `kernelrun.Run` by hand and names
  `kernel` only in its last sentence. The example stays, as what a program without `kernel` writes.
- A command that runs no app, such as `cli.NewVersionCommand`'s, is outside the rule.

### 7. Testing

Tests go through `cli.Execute` and `App.RootCommand`, as the module's others do, with one per scenario in the spec and
these beside them:

- `CommandFrom` returns the pointer it was given.
- The panic, for `Run` and for `RunE`, matches `ErrRunSet` and names the command.

The spec's root scenario uses a root from `RootCommand`: a program with one job can give `CommandFrom` its root, and
needs no subcommand for it.

## Risks / Trade-offs

- [A program sets `Args` to accept arguments and nothing reads them] → It asked for them by name, so it's left alone;
  the godoc points to `Run`.
- [A root with subcommands loses cobra's "Did you mean this?" for a mistyped one when `CommandFrom` sets its `Args`] →
  Accepted: the word is still rejected by name, and a program that wants the hint can set `Args` to a rule of its own.
  Leaving `Args` nil for such a root was rejected, since subcommands can be added after `CommandFrom` returns.
- [`fx.Supply` of a value bound to flags silently passes the defaults] → The godoc and README warn about it (decision
  4). The same is true of `Command` today.
- [`pkg docs layout` names an export an older project's `kernel` lacks] → A new scaffold fetches the latest `kernel`,
  and an older project fails to compile until it upgrades.

## Migration Plan

One pull request, on a branch from `origin/main`: `kernel` 0.7.0, `cmd/pkg` 0.1.3 and `cli` 0.6.1, released together.
`cmd/pkg` doesn't import `kernel`, and `cli`'s change is its README, so none waits for another and no go.mod changes.
Nothing existing has to change. At archive, decisions 1 and 6 and the panic's reason go into `docs/kernel.md`.

## Outcome

Built as designed, in one pull request: `kernel` 0.7.0, `cmd/pkg` 0.1.3 and `cli` 0.6.1. The review of the
implementation changed nothing.

One addition to Decision 6, made after the review: both READMEs also say not to pair `App` with a root from
`cli.NewRootCommand` itself. `App.RootCommand` calls it and adds the kernel's flags, and without them every command that
runs an app fails with `ErrMissingFlag`.

The three reasons marked for `docs/kernel.md` are in its section on describing a command.

Open follow-up, not caused by this change: some of `http/httprestclient`'s tests give a real local HTTP call 100 ms to
answer, which a busy machine misses. `TestProviderTimeoutBoundsEachAttempt` and
`TestProviderDoesNotRetryATimeoutReadingTheBody` failed the first `make sweep` that way, and passed the next.
