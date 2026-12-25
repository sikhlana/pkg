# kernel Specification

## Purpose

Turns cobra commands into running apps: a root command with the logging flags, and commands that build each app from those flags, the program's shared modules and their own, with failures reported in the log's format and exit codes intact.

## Requirements

### Requirement: The root command carries the logging flags

The root command SHALL carry `cli`'s root flags and three persistent flags: `--debug`, `--quiet` (shorthand `-q`) and `--format`. Passing `--debug` and `--quiet` together SHALL fail before any app is built. `--format` SHALL accept `json` and `text`, reject any other value before any app is built, default to the format the program chose, and show a value placeholder in help.

#### Scenario: Inherited by a subcommand
- **WHEN** a subcommand runs with `-q`
- **THEN** its app logs from Warn up

#### Scenario: Debug and quiet together
- **WHEN** a command runs with `--debug --quiet`
- **THEN** it fails before building an app

#### Scenario: An unknown format
- **WHEN** a command runs with `--format yaml`
- **THEN** it fails before building an app

#### Scenario: The program's default
- **WHEN** the program chose text and a command runs without `--format`
- **THEN** its app logs text

#### Scenario: Help
- **WHEN** a command's help is printed
- **THEN** it shows `--format` with a value placeholder

### Requirement: An invalid default format fails as the program builds

A program choosing a default format other than `json` or `text` SHALL fail as it builds its commands, with an error matching the log module's unknown-format error, rather than at every run.

#### Scenario: An invalid default
- **WHEN** the program chooses a default format that's neither `json` nor `text`
- **THEN** building the program fails with an error matching the unknown-format error

### Requirement: Each command's app is built from the flags

Running a command SHALL build its app with the logger from the flags (level and format), rendering text with the text handler the program chose, or tint when it chose none. fx's own events SHALL be logged through that logger. The program's shared options SHALL be part of every command's app, followed by the command's own.

#### Scenario: The level
- **WHEN** a command runs with `--debug` and its runner logs at Debug
- **THEN** the record is written

#### Scenario: The text handler
- **WHEN** the program chose a text handler and a command runs with `--format text`
- **THEN** its records are rendered by that handler

#### Scenario: Tint by default
- **WHEN** the program chose no text handler and a command runs with `--format text`
- **THEN** its records are rendered by tint

#### Scenario: fx's events
- **WHEN** a command runs with `--debug`
- **THEN** records for fx's provides, invokes and lifecycle hooks are written through the app's logger

#### Scenario: Shared and own options
- **WHEN** the program shares a module and a command adds a runner that uses it
- **THEN** the runner gets the shared module's value

### Requirement: The program's config loading is part of every command's app

When the program loads config, its config loading SHALL be part of every command's app, given `--config`'s path, or an empty path when the operator passed none; when it doesn't, nothing of config loading SHALL be part of the app.

#### Scenario: The config file
- **WHEN** the program loads config and a command runs with `--config ./app.yaml`
- **THEN** the program's config loading is given `./app.yaml`, and the config is read from it

#### Scenario: No config file passed
- **WHEN** the program loads config and a command runs without `--config`
- **THEN** the program's config loading is given an empty path

#### Scenario: Config loading that adds nothing
- **WHEN** the program's config loading returns no option for a path
- **THEN** the command's app is built and runs without it

### Requirement: --config exists only when the program loads config

The root command SHALL carry a persistent string flag `--config`, without a shorthand and with a value placeholder in help, when the program loads config, and SHALL NOT carry it when the program doesn't. A program that doesn't load config SHALL run its commands without the flag being looked for.

#### Scenario: A program that loads config
- **WHEN** the program loads config and a command's help is printed
- **THEN** it shows `--config` with a value placeholder

#### Scenario: A program that doesn't
- **WHEN** the program loads no config and a command runs with `--config ./app.yaml`
- **THEN** it fails before building an app, naming `--config`

#### Scenario: No flag in help
- **WHEN** the program loads no config and a command's help is printed
- **THEN** it doesn't show `--config`

#### Scenario: Running without config
- **WHEN** the program loads no config and a command runs
- **THEN** its app runs, and fails over no missing flag

### Requirement: The program's timeouts bound each app's start and stop

The start and stop timeouts the program chose SHALL bound every command's app: its OnStart hooks and its OnStop hooks respectively.

#### Scenario: The start timeout
- **WHEN** the program chose a 50-millisecond start timeout and an OnStart hook waits on its context
- **THEN** the command fails once the timeout has passed

#### Scenario: The stop timeout
- **WHEN** the program chose a 50-millisecond stop timeout and an OnStop hook waits on its context
- **THEN** the command fails once the timeout has passed, with the stop failure in the log at Error

### Requirement: A command without the kernel's flags fails

Running a command whose root wasn't built with the kernel's flags SHALL fail with the module's missing-flag error, naming the flag, before any app is built.

#### Scenario: A plain root
- **WHEN** a command under a root built without the kernel's flags is run through the kernel
- **THEN** it fails with an error matching the missing-flag error, naming `debug`

### Requirement: The command shortcut runs a fixed app

A command made with the shortcut SHALL take no arguments and SHALL run the app built from the flags, the shared options and the options it was made with.

#### Scenario: An argument
- **WHEN** a shortcut command is run with an argument
- **THEN** it fails before building an app

### Requirement: slog's default logger writes through the app while it runs

While a command's app is built and running, slog's default logger SHALL write through the app's logger, from before any module's invoked function runs. What the standard library's `log` package writes SHALL reach the app's logger at Warn, so it's kept under `--quiet`. When the command returns, for any reason, the default logger, the `log` package's output and that level SHALL be the ones in place before it ran.

#### Scenario: During the run
- **WHEN** a runner logs through slog's default logger
- **THEN** the record is written through the app's logger, in its format

#### Scenario: A module's invoke
- **WHEN** a module the program shares logs through slog's default logger from an invoked function
- **THEN** the record is written through the app's logger, in its format

#### Scenario: The log package under quiet
- **WHEN** a command runs with `-q` and its runner writes a line through the `log` package
- **THEN** the line is written through the app's logger at Warn

#### Scenario: Restored
- **WHEN** a command returns, after running cleanly or after failing at startup
- **THEN** slog's default logger is the one in place before it ran

### Requirement: Failures are reported once, in the log's format, with their exit code

When a command's app fails to start, crashes or fails to stop, the command SHALL NOT print the error itself. The failure SHALL reach the operator through the log, and the error SHALL still be returned, so the exit code is the one it carries. Failures before an app is built, such as flag errors, SHALL be printed as usual.

#### Scenario: A crash
- **WHEN** a command's runner returns an error
- **THEN** nothing is printed to the command's error output, the log holds the failure at Error, and the program exits 1

#### Scenario: A chosen exit code
- **WHEN** a command's runner returns an error carrying exit code 3
- **THEN** the program exits 3

#### Scenario: A startup failure
- **WHEN** a constructor in a command's app fails
- **THEN** nothing is printed to the command's error output, and the log holds the failure at Error

#### Scenario: No runners
- **WHEN** a command's app registers no runners
- **THEN** nothing is printed to the command's error output, the log holds the failure at Error, and the program exits 1

#### Scenario: A flag error
- **WHEN** a command runs with an unknown flag
- **THEN** the error is printed to the command's error output

### Requirement: A command the program describes runs a fixed app

A program SHALL be able to describe a command with everything cobra lets it describe, and have it run the app built from the flags, the shared options and the options it was given. What the program described SHALL be kept, flags and subcommands already added included. A command described without an argument rule SHALL take no arguments; one described with a rule SHALL follow it.

#### Scenario: The app
- **WHEN** a described command is run with `-q`, in a program that shares a module, and it was given a runner that uses it
- **THEN** its runner gets the shared module's value, and its app logs from Warn up

#### Scenario: The description
- **WHEN** a command described with a long description, an example and an alias has its help printed, and is run by its alias
- **THEN** the help shows all three, and its app runs

#### Scenario: A flag added beforehand
- **WHEN** a command had a flag of its own before it was given its options, and is run with that flag
- **THEN** the flag is parsed, and its app runs

#### Scenario: A root with a subcommand
- **WHEN** the program's root command, with a subcommand already added, is described as running an app, and the program is run without the subcommand, and again with it
- **THEN** the root's app runs the first time, and the subcommand the second

#### Scenario: No argument rule
- **WHEN** a command described without an argument rule is run with an argument
- **THEN** it fails before building an app

#### Scenario: An argument rule
- **WHEN** a command described as taking one argument is run with one, and again with two
- **THEN** its app runs the first time, and the second fails before building an app

### Requirement: Describing a command that already runs something fails as the program builds

A program describing a command that already has work of its own to run SHALL fail as it builds its commands, with an error matching the module's run-set error and naming the command, rather than lose that work.

#### Scenario: A command with work of its own
- **WHEN** a program describes a command that already has a function to run, whether or not that function returns an error
- **THEN** building the program fails with an error that matches the run-set error and names the command
