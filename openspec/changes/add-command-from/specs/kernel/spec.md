# Spec Delta

## ADDED Requirements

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
